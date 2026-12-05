// Package ws is the live viewer hub: multi-viewer fan-out + controller-lock.
// A viewer connects, gets backfilled from Postgres, then tails Redis live.
// One viewer at a time may hold the controller lock and send interventions.
package ws

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"aapcp/internal/auth"

	"aapcp/internal/bus"
	"aapcp/internal/pb"
	"aapcp/internal/runtimesvc"

	"github.com/gorilla/websocket"
)

type StoreReader interface {
	ListEvents(ctx context.Context, sessionID string, afterSeq int64) ([]*pb.Event, error)
	RecordIntervention(ctx context.Context, sessionID, kind, payload string) error
	SessionWorkspace(ctx context.Context, id string) (string, error)
}

type Hub struct {
	store    StoreReader
	broker   *bus.Broker
	router   *runtimesvc.CommandRouter
	upgrader websocket.Upgrader
	locks    *lockMgr
	ctrl     *ctrlLock
	connSeq  atomic.Int64
}

func NewHub(store StoreReader, broker *bus.Broker, router *runtimesvc.CommandRouter) *Hub {
	return &Hub{
		store:    store,
		broker:   broker,
		router:   router,
		locks:    newLockMgr(),
		ctrl:     newCtrlLock(),
		upgrader: websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}, // demo: any origin
	}
}

// clientMsg is what a viewer sends up the socket.
type clientMsg struct {
	Action  string          `json:"action"`            // acquire | release | intervene
	Cmd     string          `json:"cmd,omitempty"`     // pause|resume|cancel|inject_message|approve_tool|reject_tool
	Payload json.RawMessage `json:"payload,omitempty"` // command payload
}

// Watch handles GET /sessions/{id}/watch?last_seq=N
func (h *Hub) Watch(w http.ResponseWriter, r *http.Request) {
	sessionID := r.PathValue("id")
	if ws, err := h.store.SessionWorkspace(r.Context(), sessionID); err != nil || ws != auth.Scope(r.Context()) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	lastSeq, _ := strconv.ParseInt(r.URL.Query().Get("last_seq"), 10, 64)

	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	connID := h.connSeq.Add(1)
	canControl := auth.Role(r.Context()) != "viewer" // viewers may watch, not acquire/intervene
	var writeMu sync.Mutex
	send := func(v any) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return conn.WriteJSON(v)
	}

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer conn.Close()
	defer h.locks.releaseIfOwner(sessionID, connID)

	// reader goroutine: control messages (lock + interventions)
	go func() {
		for {
			var m clientMsg
			if err := conn.ReadJSON(&m); err != nil {
				cancel()
				return
			}
			h.handleClientMsg(sessionID, connID, m, canControl, send)
		}
	}()

	send(map[string]any{"type": "control", "role": h.locks.role(sessionID, connID)})
	h.stream(ctx, sessionID, lastSeq, send)
}

func (h *Hub) handleClientMsg(sessionID string, connID int64, m clientMsg, canControl bool, send func(any) error) {
	// viewers are read-only: block every control-lock mutation uniformly (not just acquire).
	switch m.Action {
	case "acquire", "release", "intervene":
		if !canControl {
			send(map[string]any{"type": "control", "action": m.Action, "ok": false, "error": "read-only (viewer)"})
			return
		}
	}
	switch m.Action {
	case "acquire":
		ok := h.locks.acquire(sessionID, connID)
		send(map[string]any{"type": "control", "action": "acquire", "ok": ok, "role": h.locks.role(sessionID, connID)})
	case "release":
		h.locks.releaseIfOwner(sessionID, connID)
		send(map[string]any{"type": "control", "action": "release", "ok": true, "role": "viewer"})
	case "intervene":
		if !h.locks.isOwner(sessionID, connID) {
			send(map[string]any{"type": "control", "action": "intervene", "ok": false, "error": "not controller"})
			return
		}
		payload := string(m.Payload)
		if payload == "" {
			payload = "{}"
		}
		audit, err := checkAttachments(payload)
		if err != nil {
			send(map[string]any{"type": "control", "action": "intervene", "ok": false, "error": err.Error()})
			return
		}
		delivered := h.router.Send(sessionID, &pb.Command{Type: m.Cmd, Payload: payload})
		_ = h.store.RecordIntervention(context.Background(), sessionID, m.Cmd, audit)
		send(map[string]any{"type": "control", "action": "intervene", "ok": delivered, "cmd": m.Cmd})
	}
}

// stream backfills from Postgres (durable) then tails Redis (live), deduping by
// seq so the snapshot/tail boundary has no gap and no duplicate.
func (h *Hub) stream(ctx context.Context, sessionID string, lastSeq int64, send func(any) error) {
	cursor := lastSeq
	if events, err := h.store.ListEvents(ctx, sessionID, cursor); err == nil {
		for _, e := range events {
			var payload json.RawMessage = []byte(e.Payload)
			if len(payload) == 0 {
				payload = []byte("{}")
			}
			if send(bus.Frame{Seq: e.Seq, Type: e.Type, Payload: payload, Ts: e.Ts}) != nil {
				return
			}
			cursor = e.Seq
		}
	}

	fromID := "0" // whole retained window; older gaps already covered by backfill
	for {
		if ctx.Err() != nil {
			return
		}
		frames, newID, err := h.broker.Tail(ctx, sessionID, fromID, 5*time.Second)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Printf("tail %s: %v", sessionID, err)
			return
		}
		fromID = newID
		for _, f := range frames {
			if f.Seq <= cursor {
				continue // already sent during backfill or earlier
			}
			if send(f) != nil {
				return
			}
			cursor = f.Seq
		}
	}
}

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
		audit, err := checkAttachments(payload)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			writeJSON(map[string]any{"ok": false, "error": err.Error()})
			return
		}
		delivered := h.router.Send(sessionID, &pb.Command{Type: m.Cmd, Payload: payload})
		_ = h.store.RecordIntervention(context.Background(), sessionID, m.Cmd, audit)
		writeJSON(map[string]any{"ok": delivered, "cmd": m.Cmd})
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
	}
}

// userID pulls the caller's user id for the control lock (empty in weird cases -> shared seat).
func userID(r *http.Request) string {
	a, _ := auth.From(r.Context())
	return a.UserID
}
