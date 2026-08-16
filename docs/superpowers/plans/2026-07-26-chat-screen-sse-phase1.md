# Chat Screen (SSE) — Phase 1 Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Turn the Sessions screen into a ChatGPT/Gemini-style chat where a session's whole life streams into one conversation surface over SSE, with ask_user as a questionnaire and take-control / approve-reject inline, losing no frames.

**Architecture:** Add an SSE stream endpoint (`GET /api/sessions/{id}/stream`) and a single POST control endpoint (`POST /api/sessions/{id}/control`) on the existing `ws.Hub` (it already holds store + broker + router + locks). SSE emits `id: <seq>` so EventSource's native `Last-Event-ID` reconnect resumes with no gap. The browser gets a new `features/chat/` screen that reuses the existing `transcript.ts` frame reducer.

**Tech Stack:** Go (net/http SSE + gorilla is not needed for SSE), React 19 + TS + TanStack Query + shadcn, EventSource.

**Spec:** `docs/superpowers/specs/2026-07-26-chat-screen-sse-design.md`

**Reference signatures (already in the codebase):**
- `h.store.ListEvents(ctx, sessionID string, afterSeq int64) ([]*pb.Event, error)` — backfill.
- `h.broker.Tail(ctx, sessionID, fromID string, block time.Duration) ([]bus.Frame, string, error)` — live tail.
- `bus.Frame{Seq int64; Type string; Payload json.RawMessage; Ts ...}` (JSON-marshaled to the client).
- `h.router.Send(sessionID string, *pb.Command{Type, Payload string}) bool` — deliver a command to the worker.
- `h.store.RecordIntervention(ctx, sessionID, kind, payload string) error`.
- `h.store.SessionWorkspace(ctx, id) (string, error)`; guard with `== auth.Scope(ctx)`.
- `auth.Scope(ctx)` = workspace id, `auth.Role(ctx)` = role, `auth.From(ctx)` → `Ctx{UserID,...}`.
- Worker answer contract: `pb.Command{Type:"answer", Payload:{request_id, selected:[...], comment}}`.

---

## Task 1: User-keyed lease lock for POST control

The WS lock keys on the connection id. POST is stateless, so control needs a lock keyed on the acquiring user with a short lease that any control POST renews.

**Files:**
- Create: `apps/api/internal/ws/ctrllock.go`
- Test: `apps/api/internal/ws/ctrllock_test.go`

- [ ] **Step 1: Write the failing test**

```go
package ws

import "testing"

func TestCtrlLock(t *testing.T) {
	l := newCtrlLock()
	// free -> first user acquires
	if !l.acquire("s1", "userA") {
		t.Fatal("userA should acquire a free lock")
	}
	// same user re-acquires (renew)
	if !l.acquire("s1", "userA") {
		t.Fatal("owner should re-acquire")
	}
	// different user is refused while held
	if l.acquire("s1", "userB") {
		t.Fatal("userB should be refused while userA holds it")
	}
	if l.role("s1", "userA") != "controller" || l.role("s1", "userB") != "viewer" {
		t.Fatal("role mismatch")
	}
	// release frees it
	l.release("s1", "userA")
	if !l.acquire("s1", "userB") {
		t.Fatal("userB should acquire after release")
	}
	// expiry frees it: userB's lease is force-expired, userA takes over
	l.expire("s1")
	if !l.acquire("s1", "userA") {
		t.Fatal("userA should acquire after the lease expired")
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd apps/api && go test ./internal/ws/ -run TestCtrlLock`
Expected: FAIL (undefined: newCtrlLock)

- [ ] **Step 3: Write the implementation**

```go
package ws

import (
	"sync"
	"time"
)

// ctrlLock is the "one controller per session" lock for the stateless POST control
// path (the WS lockMgr keys on a live connection; POST has none). Keyed on the
// acquiring user with a lease any control POST renews; a stale lease frees the seat.
// ponytail: userID-keyed lease; move to per-connection if multi-operator contention appears.
type ctrlLock struct {
	mu      sync.Mutex
	owners  map[string]ctrlEntry // sessionID -> owner
	lease   time.Duration
	nowFn   func() time.Time
}

type ctrlEntry struct {
	user    string
	expires time.Time
}

func newCtrlLock() *ctrlLock {
	return &ctrlLock{owners: map[string]ctrlEntry{}, lease: 90 * time.Second, nowFn: time.Now}
}

// acquire grabs (or renews) the controller seat for user; false if another live owner holds it.
func (l *ctrlLock) acquire(sessionID, user string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, held := l.owners[sessionID]
	if held && e.user != user && e.expires.After(l.nowFn()) {
		return false
	}
	l.owners[sessionID] = ctrlEntry{user: user, expires: l.nowFn().Add(l.lease)}
	return true
}

func (l *ctrlLock) release(sessionID, user string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e, held := l.owners[sessionID]; held && e.user == user {
		delete(l.owners, sessionID)
	}
}

// isOwner reports whether user currently holds a live lease.
func (l *ctrlLock) isOwner(sessionID, user string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, held := l.owners[sessionID]
	return held && e.user == user && e.expires.After(l.nowFn())
}

func (l *ctrlLock) role(sessionID, user string) string {
	if l.isOwner(sessionID, user) {
		return "controller"
	}
	return "viewer"
}

// expire force-expires a session's lease (test hook / manual override).
func (l *ctrlLock) expire(sessionID string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e, held := l.owners[sessionID]; held {
		e.expires = l.nowFn().Add(-time.Second)
		l.owners[sessionID] = e
	}
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `cd apps/api && go test ./internal/ws/ -run TestCtrlLock`
Expected: PASS

- [ ] **Step 5: Wire the lock into the Hub struct**

Modify `apps/api/internal/ws/hub.go` — add the field and init it:

In the `Hub` struct (after `locks *lockMgr`):
```go
	ctrl     *ctrlLock
```
In `NewHub`, in the returned `&Hub{...}` literal (after `locks: newLockMgr(),`):
```go
		ctrl:     newCtrlLock(),
```

- [ ] **Step 6: Commit**

```bash
git add apps/api/internal/ws/ctrllock.go apps/api/internal/ws/ctrllock_test.go apps/api/internal/ws/hub.go
git commit -m "feat(ws): user-keyed lease lock for stateless POST control"
```

---

## Task 2: SSE frame formatter

SSE writes `id: <seq>\nevent: <type?>\ndata: <json>\n\n`. Extract a tiny pure formatter so it's testable without a live server.

**Files:**
- Create: `apps/api/internal/ws/sse.go`
- Test: `apps/api/internal/ws/sse_test.go`

- [ ] **Step 1: Write the failing test**

```go
package ws

import (
	"strings"
	"testing"
)

func TestFormatSSE(t *testing.T) {
	// a data frame with an id
	got := formatSSE(7, "", []byte(`{"a":1}`))
	want := "id: 7\ndata: {\"a\":1}\n\n"
	if got != want {
		t.Fatalf("data frame:\n got %q\nwant %q", got, want)
	}
	// a named event (control) has no id line (id must not advance Last-Event-ID for control)
	got = formatSSE(0, "control", []byte(`{"role":"viewer"}`))
	if !strings.HasPrefix(got, "event: control\n") || !strings.Contains(got, "data: {\"role\":\"viewer\"}\n\n") {
		t.Fatalf("control frame: %q", got)
	}
	if strings.Contains(got, "id:") {
		t.Fatalf("control frame must not carry an id: %q", got)
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd apps/api && go test ./internal/ws/ -run TestFormatSSE`
Expected: FAIL (undefined: formatSSE)

- [ ] **Step 3: Write the implementation**

```go
package ws

import "strconv"

// formatSSE builds one SSE message. A data frame carries id:<seq> so EventSource's
// Last-Event-ID reconnect resumes at the next unseen seq. A named event (e.g.
// "control") carries no id, so control chatter never moves the resume cursor.
func formatSSE(seq int64, event string, data []byte) string {
	b := make([]byte, 0, len(data)+32)
	if event != "" {
		b = append(b, "event: "...)
		b = append(b, event...)
		b = append(b, '\n')
	} else {
		b = append(b, "id: "...)
		b = append(b, strconv.FormatInt(seq, 10)...)
		b = append(b, '\n')
	}
	b = append(b, "data: "...)
	b = append(b, data...)
	b = append(b, '\n', '\n')
	return string(b)
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `cd apps/api && go test ./internal/ws/ -run TestFormatSSE`
Expected: PASS

- [ ] **Step 5: Commit**

```bash
git add apps/api/internal/ws/sse.go apps/api/internal/ws/sse_test.go
git commit -m "feat(ws): SSE frame formatter"
```

---

## Task 3: SSE stream endpoint

`GET /api/sessions/{id}/stream` — backfill after the resume seq, then live-tail, writing SSE. Resume via `Last-Event-ID` header (EventSource sets it automatically) falling back to `?last_seq=`.

**Files:**
- Modify: `apps/api/internal/ws/hub.go` (add `Stream` method)
- Modify: `apps/api/cmd/server/main.go:194` (register the route)

- [ ] **Step 1: Add the Stream method**

Append to `apps/api/internal/ws/hub.go`:

```go
// Stream handles GET /sessions/{id}/stream (Server-Sent Events). Same data as Watch,
// but one-way: EventSource resumes with Last-Event-ID so no frame is missed. Control
// goes over POST /sessions/{id}/control instead of an upstream socket.
func (h *Hub) Stream(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("id")
	if ws, err := h.store.SessionWorkspace(r.Context(), sessionID); err != nil || ws != auth.Scope(r.Context()) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	// Resume point: Last-Event-ID (native EventSource reconnect) beats ?last_seq (first load).
	lastSeq, _ := strconv.ParseInt(r.URL.Query().Get("last_seq"), 10, 64)
	if lid := r.Header.Get("Last-Event-ID"); lid != "" {
		if v, err := strconv.ParseInt(lid, 10, 64); err == nil {
			lastSeq = v
		}
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no") // disable proxy buffering
	w.WriteHeader(http.StatusOK)

	writeRaw := func(s string) bool {
		if _, err := io.WriteString(w, s); err != nil {
			return false
		}
		flusher.Flush()
		return true
	}

	// initial control frame: viewer/controller per the POST-control lock
	role := h.ctrl.role(sessionID, userID(r))
	roleJSON, _ := json.Marshal(map[string]string{"role": role})
	if !writeRaw(formatSSE(0, "control", roleJSON)) {
		return
	}

	ctx := r.Context()
	cursor := lastSeq
	if events, err := h.store.ListEvents(ctx, sessionID, cursor); err == nil {
		for _, e := range events {
			payload := e.Payload
			if payload == "" {
				payload = "{}"
			}
			data, _ := json.Marshal(bus.Frame{Seq: e.Seq, Type: e.Type, Payload: json.RawMessage(payload), Ts: e.Ts})
			if !writeRaw(formatSSE(e.Seq, "", data)) {
				return
			}
			cursor = e.Seq
		}
	}

	fromID := "0"
	keepalive := time.NewTicker(15 * time.Second)
	defer keepalive.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		frames, newID, err := h.broker.Tail(ctx, sessionID, fromID, 5*time.Second)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Printf("sse tail %s: %v", sessionID, err)
			return
		}
		fromID = newID
		if len(frames) == 0 {
			if !writeRaw(": keep-alive\n\n") { // comment line; keeps intermediaries from closing idle
				return
			}
			continue
		}
		for _, f := range frames {
			if f.Seq <= cursor {
				continue
			}
			data, _ := json.Marshal(f)
			if !writeRaw(formatSSE(f.Seq, "", data)) {
				return
			}
			cursor = f.Seq
		}
	}
}

// userID pulls the caller's user id for the control lock (empty in weird cases -> shared seat).
func userID(r *http.Request) string {
	a, _ := auth.From(r.Context())
	return a.UserID
}
```

- [ ] **Step 2: Add the `io` import**

In `apps/api/internal/ws/hub.go` imports, add `"io"` (keep the block sorted; it goes after `"encoding/json"`).

- [ ] **Step 3: Register the route**

In `apps/api/cmd/server/main.go`, right after line 194 (`mux.HandleFunc("GET /api/sessions/{id}/watch", hub.Watch)`), add:

```go
	mux.HandleFunc("GET /api/sessions/{id}/stream", hub.Stream)   // SSE live view (replaces /watch on the web)
```

- [ ] **Step 4: Build**

Run: `cd apps/api && go build ./...`
Expected: builds clean.

- [ ] **Step 5: Commit**

```bash
git add apps/api/internal/ws/hub.go apps/api/cmd/server/main.go
git commit -m "feat(ws): SSE stream endpoint with Last-Event-ID resume"
```

---

## Task 4: POST control endpoint

`POST /api/sessions/{id}/control` with `{action, cmd, payload}` — the WS `intervene` shape, reusing the router. Acquire/release use the user-keyed lock; intervene requires the caller to hold it.

**Files:**
- Modify: `apps/api/internal/ws/hub.go` (add `Control` method)
- Modify: `apps/api/cmd/server/main.go` (register the route)
- Test: `apps/api/internal/ws/control_test.go`

- [ ] **Step 1: Write the failing test**

The Control handler routes an `intervene` command through `h.router.Send`. Test it with a real Hub whose store is a tiny fake (SessionWorkspace ok, RecordIntervention no-op) and a real `runtimesvc.CommandRouter`, asserting a registered session receives the command.

```go
package ws

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"aapcp/internal/auth"
	"aapcp/internal/pb"
	"aapcp/internal/runtimesvc"
)

type fakeStore struct{ ws string }

func (f fakeStore) ListEvents(context.Context, string, int64) ([]*pb.Event, error) { return nil, nil }
func (f fakeStore) RecordIntervention(context.Context, string, string, string) error { return nil }
func (f fakeStore) SessionWorkspace(context.Context, string) (string, error) { return f.ws, nil }

func TestControlIntervene(t *testing.T) {
	router := runtimesvc.NewCommandRouter()
	ch := router.Register("s1") // controller stream for the session
	defer router.Unregister("s1")

	h := NewHub(fakeStore{ws: "wsA"}, nil, router)
	h.ctrl.acquire("s1", "userA") // caller already holds control

	body := `{"action":"intervene","cmd":"inject_message","payload":{"message":"hi"}}`
	req := httptest.NewRequest("POST", "/api/sessions/s1/control", strings.NewReader(body))
	req.SetPathValue("id", "s1")
	req = req.WithContext(auth.WithCtx(req.Context(), auth.Ctx{UserID: "userA", WorkspaceID: "wsA", Role: "admin"}))
	rec := httptest.NewRecorder()

	h.Control(rec, req)

	if rec.Code != 200 {
		t.Fatalf("want 200, got %d: %s", rec.Code, rec.Body.String())
	}
	select {
	case cmd := <-ch:
		if cmd.Type != "inject_message" {
			t.Fatalf("wrong cmd type %q", cmd.Type)
		}
	default:
		t.Fatal("command was not delivered to the session")
	}
}
```

> NOTE: verify the real helper names before running — `runtimesvc.NewCommandRouter()`, `Register`/`Unregister`, and `auth.WithCtx`/`auth.Ctx`. If a name differs (e.g. `router.Send` vs a channel), adjust the test to the real API; the assertion (an intervene POST reaches the router) stays the same.

- [ ] **Step 2: Run test to verify it fails**

Run: `cd apps/api && go test ./internal/ws/ -run TestControlIntervene`
Expected: FAIL (undefined: h.Control)

- [ ] **Step 3: Write the implementation**

Append to `apps/api/internal/ws/hub.go`:

```go
// Control handles POST /sessions/{id}/control with the WS intervene shape
// {action, cmd, payload}: acquire | release | intervene. It is the SSE screen's
// upstream channel (SSE itself is one-way). Reuses the command router + intervention
// audit; the controller seat is the user-keyed ctrlLock.
func (h *Hub) Control(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("id")
	if ws, err := h.store.SessionWorkspace(r.Context(), sessionID); err != nil || ws != auth.Scope(r.Context()) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	var m clientMsg
	if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	uid := userID(r)
	writeJSON := func(v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	// viewers may watch, never control
	if auth.Role(r.Context()) == "viewer" {
		w.WriteHeader(http.StatusForbidden)
		writeJSON(map[string]any{"ok": false, "error": "read-only (viewer)"})
		return
	}
	switch m.Action {
	case "acquire":
		ok := h.ctrl.acquire(sessionID, uid)
		writeJSON(map[string]any{"ok": ok, "role": h.ctrl.role(sessionID, uid)})
	case "release":
		h.ctrl.release(sessionID, uid)
		writeJSON(map[string]any{"ok": true, "role": "viewer"})
	case "intervene":
		if !h.ctrl.acquire(sessionID, uid) { // acquire == renew; refused only if another live owner holds it
			w.WriteHeader(http.StatusConflict)
			writeJSON(map[string]any{"ok": false, "error": "not controller"})
			return
		}
		payload := string(m.Payload)
		if payload == "" {
			payload = "{}"
		}
		delivered := h.router.Send(sessionID, &pb.Command{Type: m.Cmd, Payload: payload})
		_ = h.store.RecordIntervention(context.Background(), sessionID, m.Cmd, payload)
		writeJSON(map[string]any{"ok": delivered, "cmd": m.Cmd})
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
	}
}
```

- [ ] **Step 4: Run test to verify it passes**

Run: `cd apps/api && go test ./internal/ws/ -run TestControlIntervene`
Expected: PASS. (If helper names differ, fix per the Step-1 note, then pass.)

- [ ] **Step 5: Register the route**

In `apps/api/cmd/server/main.go`, after the `/stream` line from Task 3:

```go
	mux.HandleFunc("POST /api/sessions/{id}/control", hub.Control) // SSE screen's control channel
```

- [ ] **Step 6: Build + full ws tests**

Run: `cd apps/api && go build ./... && go test ./internal/ws/`
Expected: builds; ws tests PASS.

- [ ] **Step 7: Commit**

```bash
git add apps/api/internal/ws/hub.go apps/api/internal/ws/control_test.go apps/api/cmd/server/main.go
git commit -m "feat(ws): POST control endpoint (acquire/release/intervene) for the SSE screen"
```

---

## Task 5: `useSessionStream` EventSource hook + control mutations

**Files:**
- Create: `apps/web/src/lib/sse.ts`
- Create: `apps/web/src/features/chat/queries.ts`

- [ ] **Step 1: Write the EventSource hook**

Create `apps/web/src/lib/sse.ts`:

```ts
import { useEffect, useRef, useState } from "react";
import type { Frame } from "@/lib/ws";

export type StreamStatus = "connecting" | "open" | "closed";
export type StreamRole = "controller" | "viewer";

export interface SessionStream {
  frames: Frame[];
  status: StreamStatus;
  role: StreamRole;
}

/**
 * Live session stream over SSE: GET /api/sessions/{id}/stream. EventSource reconnects
 * natively with Last-Event-ID, so no frame is missed; we still dedupe by seq because the
 * resume boundary can re-deliver one event. Control is separate POSTs (see queries.ts).
 */
export function useSessionStream(sessionId: string | null): SessionStream {
  const [frames, setFrames] = useState<Frame[]>([]);
  const [status, setStatus] = useState<StreamStatus>("connecting");
  const [role, setRole] = useState<StreamRole>("viewer");
  const seenSeq = useRef<Set<number>>(new Set());

  useEffect(() => {
    if (!sessionId) {
      setFrames([]);
      setStatus("closed");
      return;
    }
    setFrames([]);
    seenSeq.current = new Set();
    setStatus("connecting");

    let url = `/api/sessions/${sessionId}/stream?last_seq=0`;
    // Clerk mode: EventSource can't set headers, so pass the token in the query (backend
    // accepts ?token= like the WS path). Best-effort sync read; AUTH_DISABLED needs nothing.
    const token = (window as any).Clerk?.session?.lastToken;
    if (token) url += "&token=" + encodeURIComponent(token);

    const es = new EventSource(url, { withCredentials: true });
    es.onopen = () => setStatus("open");
    es.addEventListener("control", (e) => {
      try {
        const r = JSON.parse((e as MessageEvent).data)?.role;
        if (r) setRole(r as StreamRole);
      } catch { /* ignore */ }
    });
    es.onmessage = (e) => {
      try {
        const f = JSON.parse(e.data) as Frame;
        if (seenSeq.current.has(f.seq)) return; // resume-boundary dup
        seenSeq.current.add(f.seq);
        setFrames((prev) => [...prev, f]);
      } catch { /* ignore malformed */ }
    };
    es.onerror = () => setStatus("connecting"); // EventSource auto-reconnects; just reflect it

    return () => es.close();
  }, [sessionId]);

  return { frames, status, role };
}
```

- [ ] **Step 2: Write the control mutations**

Create `apps/web/src/features/chat/queries.ts`:

```ts
// Control channel for the SSE chat screen: acquire/release/intervene over POST
// /api/sessions/{id}/control (SSE itself is one-way). Mirrors the old WS `send`.
import { useMutation } from "@tanstack/react-query";
import { toast } from "sonner";
import { api } from "@/lib/api";

interface ControlBody {
  action: "acquire" | "release" | "intervene";
  cmd?: string;
  payload?: unknown;
}
interface ControlResult {
  ok: boolean;
  role?: "controller" | "viewer";
  error?: string;
}

export function useControl(sessionId: string) {
  return useMutation({
    mutationFn: (body: ControlBody) =>
      api.post<ControlResult>(`/sessions/${sessionId}/control`, body),
    onError: (e: Error) => toast.error(e.message || "Control failed"),
  });
}

// Convenience wrappers built on one control mutation.
export function useSessionControls(sessionId: string) {
  const ctrl = useControl(sessionId);
  return {
    acquire: () => ctrl.mutate({ action: "acquire" }),
    release: () => ctrl.mutate({ action: "release" }),
    cmd: (cmd: "pause" | "resume" | "cancel") => ctrl.mutate({ action: "intervene", cmd }),
    inject: (message: string) =>
      ctrl.mutate({ action: "intervene", cmd: "inject_message", payload: { message } }),
    approve: (request_id: number) =>
      ctrl.mutate({ action: "intervene", cmd: "approve_tool", payload: { request_id } }),
    reject: (request_id: number) =>
      ctrl.mutate({
        action: "intervene",
        cmd: "reject_tool",
        payload: { request_id, mode: "feedback", feedback: "Rejected by operator." },
      }),
    answer: (request_id: number, selected: string[], comment: string) =>
      ctrl.mutate({ action: "intervene", cmd: "answer", payload: { request_id, selected, comment } }),
    pending: ctrl.isPending,
  };
}
```

- [ ] **Step 3: Build**

Run: `cd apps/web && pnpm build`
Expected: builds (types resolve).

- [ ] **Step 4: Commit**

```bash
git add apps/web/src/lib/sse.ts apps/web/src/features/chat/queries.ts
git commit -m "feat(chat): SSE stream hook + POST control mutations"
```

---

## Task 6: Questionnaire component (ask_user)

Renders an awaiting `ask_user` transcript item as a form and submits the answer. `ToolItem` (from `transcript.ts`) already carries `askUser`, `args`, `requestId`.

**Files:**
- Create: `apps/web/src/features/chat/Questionnaire.tsx`
- Test: `apps/web/src/features/chat/Questionnaire.answer.test.ts`

- [ ] **Step 1: Write the failing test (payload builder)**

The submit payload logic is the risky bit; extract + test it. Create `apps/web/src/features/chat/Questionnaire.answer.test.ts`:

```ts
import { describe, expect, it } from "vitest";
import { buildAnswer } from "./Questionnaire";

describe("buildAnswer", () => {
  it("single-select returns the one choice", () => {
    expect(buildAnswer(false, { "Option A": true, "Option B": false }, "")).toEqual({
      selected: ["Option A"],
      comment: "",
    });
  });
  it("multi-select returns all checked", () => {
    expect(buildAnswer(true, { A: true, B: false, C: true }, "note")).toEqual({
      selected: ["A", "C"],
      comment: "note",
    });
  });
});
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd apps/web && pnpm vitest run src/features/chat/Questionnaire.answer.test.ts`
Expected: FAIL (Cannot find module / buildAnswer not exported). If vitest isn't set up, skip to Step 3 and verify by `pnpm build`; delete this test file.

- [ ] **Step 3: Write the component**

Create `apps/web/src/features/chat/Questionnaire.tsx`:

```tsx
import { useState } from "react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import type { ToolItem } from "@/features/sessions/transcript";

// Pure: turn the checkbox map into the {selected, comment} answer payload.
export function buildAnswer(
  _multi: boolean,
  checked: Record<string, boolean>,
  comment: string,
): { selected: string[]; comment: string } {
  return { selected: Object.keys(checked).filter((k) => checked[k]), comment };
}

interface AskArgs {
  question?: string;
  options?: string[];
  multi?: boolean;
  allow_comment?: boolean;
}

export function Questionnaire({
  item,
  disabled,
  onAnswer,
}: {
  item: ToolItem;
  disabled: boolean;
  onAnswer: (selected: string[], comment: string) => void;
}) {
  const a = (item.args ?? {}) as AskArgs;
  const options = a.options ?? [];
  const multi = !!a.multi;
  const [checked, setChecked] = useState<Record<string, boolean>>({});
  const [comment, setComment] = useState("");

  const toggle = (opt: string) =>
    setChecked((prev) =>
      multi ? { ...prev, [opt]: !prev[opt] } : { [opt]: true }, // single-select: replace
    );

  const submit = () => {
    const { selected, comment: c } = buildAnswer(multi, checked, comment);
    if (!selected.length) return;
    onAnswer(selected, c);
  };

  return (
    <div className="max-w-2xl rounded-xl border border-[var(--warn)]/40 bg-[var(--warn)]/5 p-3">
      <div className="text-sm font-medium">{a.question || "The agent is asking:"}</div>
      <div className="mt-2 space-y-1.5">
        {options.map((opt) => (
          <label key={opt} className="flex cursor-pointer items-center gap-2 text-sm">
            <input
              type={multi ? "checkbox" : "radio"}
              name={`ask-${item.requestId}`}
              checked={!!checked[opt]}
              onChange={() => toggle(opt)}
              disabled={disabled}
            />
            {opt}
          </label>
        ))}
      </div>
      {a.allow_comment && (
        <Input
          className="mt-2 h-9"
          placeholder="Add a note (optional)…"
          value={comment}
          onChange={(e) => setComment(e.target.value)}
          disabled={disabled}
        />
      )}
      <div className="mt-2">
        <Button size="sm" onClick={submit} disabled={disabled}>
          Submit answer
        </Button>
        {disabled && (
          <span className="ml-2 text-xs text-muted-foreground">Acquire control to answer.</span>
        )}
      </div>
    </div>
  );
}
```

- [ ] **Step 4: Run test / build**

Run: `cd apps/web && pnpm vitest run src/features/chat/Questionnaire.answer.test.ts` (or `pnpm build` if no vitest)
Expected: PASS / clean build.

- [ ] **Step 5: Commit**

```bash
git add apps/web/src/features/chat/Questionnaire.tsx apps/web/src/features/chat/Questionnaire.answer.test.ts
git commit -m "feat(chat): ask_user questionnaire component"
```

---

## Task 7: ChatThread + inline ToolCard (chat bubbles)

Render `buildTranscript(frames)` as a chat: assistant left, injected-user right, tool/step/system as inline rows, ask_user as the Questionnaire, gated tools with inline Approve/Reject.

**Files:**
- Create: `apps/web/src/features/chat/ChatThread.tsx`

- [ ] **Step 1: Write the component**

Create `apps/web/src/features/chat/ChatThread.tsx`:

```tsx
import { useEffect, useMemo, useRef } from "react";
import {
  buildTranscript,
  isAwaitingApproval,
  type ToolItem,
  type TranscriptItem,
} from "@/features/sessions/transcript";
import type { Frame } from "@/lib/ws";
import { Button } from "@/components/ui/button";
import { Questionnaire } from "./Questionnaire";

interface Controls {
  isController: boolean;
  approve: (rid: number) => void;
  reject: (rid: number) => void;
  answer: (rid: number, selected: string[], comment: string) => void;
}

export function ChatThread({ frames, controls }: { frames: Frame[]; controls: Controls }) {
  const items = useMemo(() => buildTranscript(frames), [frames]);
  const bottomRef = useRef<HTMLDivElement>(null);
  useEffect(() => {
    bottomRef.current?.scrollIntoView({ behavior: "smooth", block: "end" });
  }, [items.length, frames.length]);

  return (
    <div className="min-h-0 flex-1 space-y-3 overflow-y-auto px-4 py-4">
      {items.length === 0 ? (
        <div className="grid h-full place-items-center text-sm text-muted-foreground">
          No messages yet — say something below.
        </div>
      ) : (
        items.map((it) => <Row key={it.id} it={it} c={controls} />)
      )}
      <div ref={bottomRef} />
    </div>
  );
}

function Row({ it, c }: { it: TranscriptItem; c: Controls }) {
  if (it.kind === "assistant") {
    return (
      <div className="max-w-2xl rounded-2xl bg-muted/50 px-4 py-3 text-sm">
        <div className="whitespace-pre-wrap break-words">
          {it.text}
          {it.streaming && (
            <span className="ml-0.5 inline-block h-4 w-[2px] animate-pulse bg-foreground align-middle" />
          )}
        </div>
      </div>
    );
  }
  if (it.kind === "tool") return <ToolRow t={it} c={c} />;
  return (
    <div className="flex items-center gap-2 py-0.5 text-xs text-muted-foreground">
      <span className="inline-block size-1.5 shrink-0 rounded-full bg-current opacity-50" />
      <span className="font-medium">{it.label}</span>
      {it.detail && <span className="truncate opacity-80">· {it.detail}</span>}
    </div>
  );
}

function ToolRow({ t, c }: { t: ToolItem; c: Controls }) {
  // ask_user -> questionnaire
  if (t.askUser && t.status === "requested" && !t.intervention) {
    return (
      <Questionnaire
        item={t}
        disabled={!c.isController}
        onAnswer={(sel, comment) => t.requestId != null && c.answer(t.requestId, sel, comment)}
      />
    );
  }
  // executed tool -> compact gray line
  if (t.status === "executed") {
    const summary = t.error ? `error: ${t.error}` : "done";
    return (
      <div className="flex items-center gap-2 py-0.5 font-mono text-xs text-muted-foreground">
        <span className="inline-block size-1.5 rounded-full bg-current opacity-50" />
        <span className="text-foreground/80">{t.tool}</span>
        <span className="truncate opacity-80">→ {summary}</span>
      </div>
    );
  }
  // gated tool awaiting approval
  const awaiting = isAwaitingApproval(t);
  return (
    <div className="max-w-2xl rounded-xl border border-dashed p-3 text-sm">
      <div className="flex items-center gap-2">
        <span className="font-medium">Tool requested</span>
        <code className="rounded bg-muted px-1.5 py-0.5 font-mono text-xs">{t.tool}</code>
        {awaiting && <span className="text-xs text-[var(--warn)]">awaiting approval</span>}
      </div>
      {awaiting && c.isController && (
        <div className="mt-2 flex gap-2">
          <Button size="sm" onClick={() => t.requestId != null && c.approve(t.requestId)}>
            Approve
          </Button>
          <Button size="sm" variant="outline" onClick={() => t.requestId != null && c.reject(t.requestId)}>
            Reject
          </Button>
        </div>
      )}
      {awaiting && !c.isController && (
        <div className="mt-2 text-xs text-muted-foreground">Acquire control to approve or reject.</div>
      )}
    </div>
  );
}
```

- [ ] **Step 2: Build**

Run: `cd apps/web && pnpm build`
Expected: clean.

- [ ] **Step 3: Commit**

```bash
git add apps/web/src/features/chat/ChatThread.tsx
git commit -m "feat(chat): chat thread with inline ask_user + approve/reject"
```

---

## Task 8: SessionRail + Composer + ChatScreen

The 3-zone screen: left rail (sessions + New chat), center thread + control header, bottom composer.

**Files:**
- Create: `apps/web/src/features/chat/ChatScreen.tsx`

- [ ] **Step 1: Write the screen**

Create `apps/web/src/features/chat/ChatScreen.tsx`:

```tsx
import { useState } from "react";
import { useNavigate, useParams } from "react-router-dom";
import { Hand, Pause, Play, Plus, Send, Square } from "lucide-react";
import { AgentAvatar } from "@/components/primitives/AgentAvatar";
import { StatusBadge } from "@/components/primitives/StatusBadge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/utils";
import { isRunning } from "@/types/api";
import { useSessionStream } from "@/lib/sse";
import { useSessions, useCreateSession, useSession } from "@/features/sessions/queries";
import { useSessionControls } from "./queries";
import { ChatThread } from "./ChatThread";

export function ChatScreen() {
  const { id } = useParams<{ id: string }>();
  const { data: sessions } = useSessions();
  const navigate = useNavigate();
  const create = useCreateSession();

  const startNew = (task: string) =>
    create.mutate(
      { task, chat: true },
      { onSuccess: (r) => navigate(`/chat/${r.session_id}`) },
    );

  return (
    <div className="flex h-[calc(100vh-6rem)] overflow-hidden rounded-xl border">
      {/* left rail */}
      <aside className="flex w-64 shrink-0 flex-col border-r bg-card/40">
        <div className="p-2">
          <Button className="w-full justify-start" variant="outline" onClick={() => navigate("/chat")}>
            <Plus className="size-4" /> New chat
          </Button>
        </div>
        <div className="min-h-0 flex-1 overflow-y-auto">
          {(sessions ?? []).map((s) => (
            <button
              key={s.id}
              onClick={() => navigate(`/chat/${s.id}`)}
              className={cn(
                "flex w-full items-center gap-2 px-3 py-2 text-left text-sm hover:bg-muted/50",
                s.id === id && "bg-muted",
              )}
            >
              <AgentAvatar name={s.agent_name ?? "chat"} color={s.agent_color} icon={s.agent_icon} size="sm" live={isRunning(s.status)} />
              <span className="min-w-0 flex-1 truncate">{s.task || s.agent_name || s.id}</span>
            </button>
          ))}
        </div>
      </aside>

      {/* center */}
      {id ? (
        <ChatPane key={id} id={id} />
      ) : (
        <NewChatPane onStart={startNew} pending={create.isPending} />
      )}
    </div>
  );
}

function ChatPane({ id }: { id: string }) {
  const session = useSession(id);
  const { frames, status, role } = useSessionStream(id);
  const isController = role === "controller";
  const controls = useSessionControls(id);
  const [msg, setMsg] = useState("");

  const send = () => {
    const m = msg.trim();
    if (!m) return;
    controls.inject(m);
    setMsg("");
  };

  return (
    <div className="flex min-w-0 flex-1 flex-col">
      {/* control header */}
      <div className="flex items-center gap-2 border-b px-4 py-2 text-sm">
        <AgentAvatar name={session?.agent_name ?? "chat"} color={session?.agent_color} icon={session?.agent_icon} size="sm" live={isRunning(session?.status ?? "")} />
        <span className="truncate font-medium">{session?.agent_name ?? "Chat"}</span>
        <StatusBadge status={session?.status ?? (status === "open" ? "running" : "unknown")} />
        <span className="ml-auto flex items-center gap-1.5">
          {isController ? (
            <>
              <Button size="sm" variant="outline" onClick={() => controls.cmd("pause")}><Pause className="size-4" /></Button>
              <Button size="sm" variant="outline" onClick={() => controls.cmd("resume")}><Play className="size-4" /></Button>
              <Button size="sm" variant="outline" onClick={() => controls.cmd("cancel")}><Square className="size-4" /></Button>
              <Button size="sm" variant="ghost" onClick={controls.release}>Release</Button>
            </>
          ) : (
            <Button size="sm" onClick={controls.acquire}><Hand className="size-4" /> Take control</Button>
          )}
        </span>
      </div>

      <ChatThread frames={frames} controls={{ isController, approve: controls.approve, reject: controls.reject, answer: controls.answer }} />

      {/* composer */}
      <div className="flex items-center gap-2 border-t p-3">
        <Input
          value={msg}
          onChange={(e) => setMsg(e.target.value)}
          onKeyDown={(e) => e.key === "Enter" && send()}
          placeholder={isController ? "Message…" : "Take control to send"}
          disabled={!isController}
          className="h-10"
        />
        <Button onClick={send} disabled={!isController || !msg.trim()}><Send className="size-4" /></Button>
      </div>
    </div>
  );
}

function NewChatPane({ onStart, pending }: { onStart: (task: string) => void; pending: boolean }) {
  const [msg, setMsg] = useState("");
  const go = () => {
    const m = msg.trim();
    if (m) onStart(m);
  };
  return (
    <div className="flex min-w-0 flex-1 flex-col items-center justify-center gap-4 p-8">
      <div className="text-lg font-medium text-muted-foreground">Start a new chat</div>
      <div className="flex w-full max-w-xl items-center gap-2">
        <Input
          autoFocus
          value={msg}
          onChange={(e) => setMsg(e.target.value)}
          onKeyDown={(e) => e.key === "Enter" && go()}
          placeholder="What should the agent do?"
          className="h-11"
        />
        <Button onClick={go} disabled={pending || !msg.trim()}><Send className="size-4" /></Button>
      </div>
      <p className="text-xs text-muted-foreground">Runs a default agent. Attach skills, knowledge, or a specific agent later.</p>
    </div>
  );
}
```

- [ ] **Step 2: Build**

Run: `cd apps/web && pnpm build`
Expected: clean. (If `Session` lacks `task`/`agent_color`/`agent_icon`, they already exist on the dashboard row type; verify in `types/api.ts` and use what's present.)

- [ ] **Step 3: Commit**

```bash
git add apps/web/src/features/chat/ChatScreen.tsx
git commit -m "feat(chat): ChatScreen (rail + thread + composer + control header)"
```

---

## Task 9: Route Sessions → chat; retire SessionWatch route

Point the Sessions nav + routes at the chat screen. Keep `transcript.ts` (reused). Remove the SessionsList/SessionWatch routes (files can stay for now; just stop routing to them).

**Files:**
- Modify: `apps/web/src/routes.tsx` (or wherever routes are declared)
- Modify: the sidebar/nav config if the label/path changes

- [ ] **Step 1: Find the routes**

Run: `cd apps/web && grep -rn "SessionsList\|SessionWatch\|/sessions" src/routes.tsx src/App.tsx src/components/shell/*.ts* 2>/dev/null`
Expected: shows where `/sessions` and `/sessions/:id` map to `SessionsList` / `SessionWatch`.

- [ ] **Step 2: Swap the routes**

In the route table, replace the sessions routes with:

```tsx
{ path: "chat", element: <ChatScreen /> },
{ path: "chat/:id", element: <ChatScreen /> },
```

Add the import: `import { ChatScreen } from "@/features/chat/ChatScreen";`

Keep `/sessions` and `/sessions/:id` as redirects so old links work:

```tsx
{ path: "sessions", element: <Navigate to="/chat" replace /> },
{ path: "sessions/:id", element: <SessionRedirect /> },
```

Where `SessionRedirect` reads the id param and `<Navigate to={`/chat/${id}`} replace />`. Add `Navigate` to the react-router-dom import. If simpler, just point both `/sessions*` at `<ChatScreen/>` and update the nav label — the internal navigate() calls use `/chat`.

- [ ] **Step 3: Update the sidebar nav**

In the nav config, change the Sessions entry's `to` to `/chat` (label can stay "Sessions" or become "Chat"). Anything that `navigate`s to `/sessions/${id}` (e.g. dashboard session rows, the approvals inbox from the earlier commit) should now target `/chat/${id}` — grep and update:

Run: `cd apps/web && grep -rn "/sessions/" src/ | grep -v "features/sessions"`
Update each `` `/sessions/${...}` `` link to `` `/chat/${...}` ``.

- [ ] **Step 4: Build**

Run: `cd apps/web && pnpm build`
Expected: clean.

- [ ] **Step 5: Commit**

```bash
git add apps/web/src
git commit -m "feat(chat): route Sessions to the chat screen; redirect old links"
```

---

## Task 10: End-to-end verification

- [ ] **Step 1: Backend green**

Run: `cd apps/api && go build ./... && go test ./internal/ws/ ./internal/store/`
Expected: builds; tests PASS.

- [ ] **Step 2: Frontend green**

Run: `cd apps/web && pnpm build`
Expected: clean.

- [ ] **Step 3: Manual smoke (Tilt up)**

1. Open the app → Chat. Left rail lists sessions.
2. New chat → type a task → session opens, steps stream live (SSE).
3. If the agent calls ask_user → the Questionnaire renders; Take control → answer → the run continues.
4. A gated tool (e.g. kb_write / send_email) → inline Approve → it proceeds.
5. Close the browser tab mid-run, reopen `/chat/{id}` → the transcript backfills and continues with **no missing steps** (Last-Event-ID resume + seq dedupe).
6. Pause / Resume / Cancel from the control header work.

- [ ] **Step 4: Final commit (if any fixups)**

```bash
git add -A && git commit -m "test(chat): phase-1 verification fixups"
```

---

## Notes / deferred (Phase 2, separate plan)

- Attach skills / knowledge / a specific agent / model to a chat (ephemeral `kind='chat'` agent). The Composer's attach chips are placeholders until then.
- Remove the WS `/watch` endpoint + `useSessionWatch` once the SSE screen is proven and nothing else consumes them.
- Per-column faceting / richer session-rail metadata.
