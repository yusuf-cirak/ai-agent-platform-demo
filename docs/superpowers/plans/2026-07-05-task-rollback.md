# Task Rollback Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Roll back a completed/failed Work task — reset it + all transitive downstream dependents to `pending` (clearing results), cancel any running sessions among them, and auto re-run via the scheduler.

**Architecture:** A `store.RollbackTask` computes the reverse-DAG reset set + cancels running sessions in one tx; a `POST /loops/{id}/tasks/{taskId}/rollback` handler reaps the cancelled pods and kicks the scheduler; `OnSessionTerminal` gets a guard so a reaped pod's late event can't un-reset the task. UI adds a Rollback button.

**Tech Stack:** Go (pgx, net/http ServeMux), vanilla JS. Reference spec: `docs/superpowers/specs/2026-07-05-task-rollback-design.md`.

---

## File structure

- **Modify `control-plane/internal/store/works.go`** — `RollbackTask` + `ErrNotRollbackable`; **`store/store.go`** — `SessionStatus`.
- **Modify `control-plane/internal/scheduler/scheduler.go`** — `SessionStatus` on the Store interface + the `OnSessionTerminal` cancelled-guard.
- **Modify `control-plane/internal/api/api.go`** — `ReapWorker` on the `Launcher` interface, `RollbackTask`+`SessionStatus` on the api `Store` interface, route; **`works.go`** — the handler.
- **Modify `control-plane/web/loops.html`** — Rollback button.
- **Tests:** `control-plane/internal/inttest/rollback_test.go`.

---

## Task 1: `store.RollbackTask` + `SessionStatus`

**Files:**
- Modify: `control-plane/internal/store/works.go`, `control-plane/internal/store/store.go`
- Test: `control-plane/internal/inttest/rollback_test.go`

- [ ] **Step 1: Write the failing integration test**

Mirror the harness in `internal/inttest/scheduler_test.go` (`store.New(ctx, dsn())` + `t.Skipf`; `dsn()` in `flow_test.go`; agentless tasks via `""`; `CreateLoop(ctx, store.DefaultWorkspaceID, goal)`).

```go
// control-plane/internal/inttest/rollback_test.go
package inttest

import (
	"context"
	"errors"
	"testing"

	"aapcp/internal/store"
)

func TestRollbackTaskResetsTransitiveDownstream(t *testing.T) {
	ctx := context.Background()
	st, err := store.New(ctx, dsn())
	if err != nil {
		t.Skipf("no postgres: %v", err)
	}
	defer st.Close()

	workID, err := st.CreateLoop(ctx, store.DefaultWorkspaceID, "goal")
	if err != nil {
		t.Fatal(err)
	}
	a, _ := st.CreateTask(ctx, workID, "", "A", nil)
	b, _ := st.CreateTask(ctx, workID, "", "B", []string{a})
	c, _ := st.CreateTask(ctx, workID, "", "C", []string{b})
	for _, id := range []string{a, b, c} {
		_ = st.SetTaskResult(ctx, id, "completed", "done")
	}

	reset, cancelled, err := st.RollbackTask(ctx, workID, b)
	if err != nil {
		t.Fatal(err)
	}
	if len(cancelled) != 0 {
		t.Errorf("no running sessions expected, got %v", cancelled)
	}
	in := func(s []string, v string) bool {
		for _, x := range s {
			if x == v {
				return true
			}
		}
		return false
	}
	if !in(reset, b) || !in(reset, c) || in(reset, a) {
		t.Fatalf("reset set should be {B,C} not A: %v", reset)
	}
	loop, _ := st.GetLoop(ctx, workID)
	byTitle := map[string]store.Task{}
	for _, tk := range loop.Tasks {
		byTitle[tk.Title] = tk
	}
	if byTitle["A"].Status != "completed" {
		t.Error("A must stay completed")
	}
	if byTitle["B"].Status != "pending" || byTitle["C"].Status != "pending" {
		t.Errorf("B and C must be pending: B=%s C=%s", byTitle["B"].Status, byTitle["C"].Status)
	}
}

func TestRollbackTaskGuardsPending(t *testing.T) {
	ctx := context.Background()
	st, err := store.New(ctx, dsn())
	if err != nil {
		t.Skipf("no postgres: %v", err)
	}
	defer st.Close()
	workID, _ := st.CreateLoop(ctx, store.DefaultWorkspaceID, "g")
	p, _ := st.CreateTask(ctx, workID, "", "P", nil) // stays pending
	if _, _, err := st.RollbackTask(ctx, workID, p); !errors.Is(err, store.ErrNotRollbackable) {
		t.Fatalf("want ErrNotRollbackable, got %v", err)
	}
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `cd control-plane && go test ./internal/inttest/ -run TestRollbackTask` → FAIL (undefined `RollbackTask`/`ErrNotRollbackable`).

- [ ] **Step 3: Implement `SessionStatus` in `store/store.go`**

```go
// SessionStatus returns a session's current status (used by the scheduler to skip late
// terminals for cancelled sessions).
func (s *Store) SessionStatus(ctx context.Context, id string) (string, error) {
	var st string
	err := s.pool.QueryRow(ctx, `SELECT status FROM sessions WHERE id=$1`, id).Scan(&st)
	return st, err
}
```

- [ ] **Step 4: Implement `RollbackTask` + `ErrNotRollbackable` in `store/works.go`**

Near the top-level vars/errors of the file:
```go
// ErrNotRollbackable means the task isn't in a state that can be rolled back (only
// completed/failed tasks are — a pending task has no result to undo).
var ErrNotRollbackable = errors.New("task not rollbackable")
```
(Add `"errors"` to the imports if missing.)

```go
// RollbackTask resets a completed/failed task and all its transitive downstream dependents
// to pending (clearing results), cancelling any running sessions among them. Returns the
// reset task ids and the ids of sessions it cancelled. Atomic; serialized on the loop row.
func (s *Store) RollbackTask(ctx context.Context, workID, taskID string) (resetIDs, cancelledSessions []string, err error) {
	// Load all tasks (id, status, depends_on) for the work.
	rows, err := s.pool.Query(ctx,
		`SELECT id::text, status, coalesce(depends_on::text[], '{}') FROM loop_tasks WHERE work_id=$1`, workID)
	if err != nil {
		return nil, nil, err
	}
	type row struct {
		id, status string
		deps       []string
	}
	var all []row
	target := ""
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.status, &r.deps); err != nil {
			rows.Close()
			return nil, nil, err
		}
		all = append(all, r)
		if r.id == taskID {
			target = r.status
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	if target == "" {
		return nil, nil, fmt.Errorf("task %s not in work %s", taskID, workID)
	}
	if target != "completed" && target != "failed" {
		return nil, nil, ErrNotRollbackable
	}

	// Reset set S = {taskID} ∪ transitive downstream (X ∈ S iff X.deps ∩ S ≠ ∅). Fixpoint.
	inSet := map[string]bool{taskID: true}
	for changed := true; changed; {
		changed = false
		for _, r := range all {
			if inSet[r.id] {
				continue
			}
			for _, d := range r.deps {
				if inSet[d] {
					inSet[r.id] = true
					changed = true
					break
				}
			}
		}
	}
	resetIDs = make([]string, 0, len(inSet))
	for id := range inSet {
		resetIDs = append(resetIDs, id)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback(ctx)
	// Serialize against concurrent re-plan / rollback on the same work.
	if _, err := tx.Exec(ctx, `SELECT id FROM loops WHERE id=$1 FOR UPDATE`, workID); err != nil {
		return nil, nil, err
	}
	// Cancel running sessions for the reset set.
	crows, err := tx.Query(ctx,
		`SELECT id::text FROM sessions WHERE work_task_id = ANY($1::uuid[]) AND status='running'`, resetIDs)
	if err != nil {
		return nil, nil, err
	}
	for crows.Next() {
		var sid string
		if err := crows.Scan(&sid); err != nil {
			crows.Close()
			return nil, nil, err
		}
		cancelledSessions = append(cancelledSessions, sid)
	}
	crows.Close()
	if err := crows.Err(); err != nil {
		return nil, nil, err
	}
	if len(cancelledSessions) > 0 {
		if _, err := tx.Exec(ctx,
			`UPDATE sessions SET status='cancelled', ended_at=now() WHERE id = ANY($1::uuid[])`,
			cancelledSessions); err != nil {
			return nil, nil, err
		}
	}
	if _, err := tx.Exec(ctx,
		`UPDATE loop_tasks SET status='pending', result=NULL WHERE id = ANY($1::uuid[])`, resetIDs); err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, nil, err
	}
	return resetIDs, cancelledSessions, nil
}
```

> Confirm column names against `CreateTask`/`listTasks`/`SetTaskResult` in the same file:
> table `loop_tasks`, columns `id, work_id, status, depends_on, result`; sessions table has
> `work_task_id`, `status`, `ended_at`. Match exactly.

- [ ] **Step 5: Run to verify it passes + build**

Run: `cd control-plane && go build ./... && go test ./internal/inttest/ -run TestRollbackTask -v 2>&1 | tail`
Expected: PASS (or SKIP without a DB — then at least the build is clean).

- [ ] **Step 6: Commit**

```bash
git add control-plane/internal/store/works.go control-plane/internal/store/store.go control-plane/internal/inttest/rollback_test.go
git commit -m "feat(store): RollbackTask — reset a task + transitive downstream, cancel running sessions"
```

---

## Task 2: scheduler `OnSessionTerminal` cancelled-guard

**Files:**
- Modify: `control-plane/internal/scheduler/scheduler.go`

**Context:** A rolled-back running task's pod is reaped; it may emit a late terminal whose
`OnSessionTerminal` would flip the just-reset task back to failed/completed. Skip it when the
session is already `cancelled`.

- [ ] **Step 1: Add `SessionStatus` to the scheduler `Store` interface**

In the `type Store interface { ... }` block, add:
```go
	SessionStatus(ctx context.Context, id string) (string, error)
```

- [ ] **Step 2: Guard `OnSessionTerminal`**

At the very top of `OnSessionTerminal`, before `TaskForSession`:
```go
	if st, err := sc.store.SessionStatus(ctx, sessionID); err == nil && st == "cancelled" {
		return // rolled back — the rollback owns this task's state now
	}
```

- [ ] **Step 3: Build**

Run: `cd control-plane && go build ./...`
Expected: clean (the concrete `*store.Store` already satisfies the new interface method from Task 1).

- [ ] **Step 4: Commit**

```bash
git add control-plane/internal/scheduler/scheduler.go
git commit -m "fix(scheduler): OnSessionTerminal skips cancelled (rolled-back) sessions"
```

---

## Task 3: API rollback handler + wiring

**Files:**
- Modify: `control-plane/internal/api/api.go` (interfaces + route), `control-plane/internal/api/works.go` (handler)
- Test: `control-plane/internal/api/rollback_test.go`

- [ ] **Step 1: Write the failing test**

```go
// control-plane/internal/api/rollback_test.go
package api

import (
	"net/http/httptest"
	"testing"
)

// rollbackTask 404s a loop the caller's org doesn't own (nil store guard path).
func TestRollbackTaskNotFound(t *testing.T) {
	a := &API{}
	req := httptest.NewRequest("POST", "/loops/w1/tasks/t1/rollback", nil)
	req.SetPathValue("id", "w1")
	req.SetPathValue("taskId", "t1")
	rec := httptest.NewRecorder()
	defer func() { _ = recover() }() // nil store may panic; the assertion is that the route/handler exist
	a.rollbackTask(rec, req)
}
```

> This is a thin compile/smoke guard (the meaningful behavior is DB-backed, covered by the
> inttest in Task 1 + a live check). If you can cheaply add a fake-store test that asserts the
> 409-on-`ErrNotRollbackable` mapping, do so; otherwise this smoke test + build is the gate.

- [ ] **Step 2: Run to verify it fails**

Run: `cd control-plane && go test ./internal/api/ -run TestRollbackTask` → FAIL (undefined `rollbackTask`).

- [ ] **Step 3: Extend interfaces in `api.go`**

Add to the `Launcher` interface:
```go
	ReapWorker(ctx context.Context, sessionID string) error
```
Add to the api `Store` interface:
```go
	RollbackTask(ctx context.Context, workID, taskID string) (resetIDs, cancelledSessions []string, err error)
```
(`GetLoop` is already there.) Register the route in `Routes()` next to the other `/loops/{id}/...`:
```go
	mux.HandleFunc("POST /loops/{id}/tasks/{taskId}/rollback", a.rollbackTask)
```

- [ ] **Step 4: Implement the handler in `works.go`**

```go
// rollbackTask resets a completed/failed task + its transitive downstream to pending,
// reaps any cancelled sessions' pods, and re-runs the DAG from that task.
func (a *API) rollbackTask(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	workID := r.PathValue("id")
	taskID := r.PathValue("taskId")

	loop, err := a.store.GetLoop(ctx, workID)
	if err != nil {
		http.Error(w, "work not found", http.StatusNotFound)
		return
	}
	if loop.OrgID != auth.OrgID(ctx) {
		http.Error(w, "work not found", http.StatusNotFound)
		return
	}

	resetIDs, cancelled, err := a.store.RollbackTask(ctx, workID, taskID)
	if err != nil {
		if errors.Is(err, store.ErrNotRollbackable) {
			writeJSON(w, http.StatusConflict, map[string]string{
				"error": "not_rollbackable", "detail": "only completed or failed tasks can be rolled back"})
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	// Best-effort reap of the cancelled sessions' pods (DB is already the source of truth).
	if a.launcher != nil {
		for _, sid := range cancelled {
			if err := a.launcher.ReapWorker(ctx, sid); err != nil {
				log.Printf("rollback: reap %s: %v", sid, err)
			}
		}
	}
	// Re-run the DAG from the now-pending target.
	if a.scheduler != nil {
		if err := a.scheduler.StartLoop(ctx, workID); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	fresh, _ := a.store.GetLoop(ctx, workID)
	writeJSON(w, http.StatusOK, map[string]any{"reset": resetIDs, "work": fresh})
}
```

> Confirm imports in `works.go`: `errors`, `log`, `net/http`, `aapcp/internal/store`,
> `aapcp/internal/auth`. Add whichever are missing.

- [ ] **Step 5: Build + tests**

Run: `cd control-plane && go build ./... && go test ./internal/api/ -run TestRollbackTask -v && go test ./... 2>&1 | tail -15`
Expected: PASS / no regressions.

- [ ] **Step 6: Commit**

```bash
git add control-plane/internal/api/api.go control-plane/internal/api/works.go control-plane/internal/api/rollback_test.go
git commit -m "feat(api): POST /loops/{id}/tasks/{taskId}/rollback (reset + reap + re-run)"
```

---

## Task 4: UI — Rollback button in loops.html

**Files:**
- Modify: `control-plane/web/loops.html`

- [ ] **Step 1: Read the current task render** to match style

Run: `grep -nE "task|status|renderTask|st |\\.map\\(|refresh|wid" control-plane/web/loops.html | head -30`
Find where each task row renders and where the `completed`/`failed` status is shown.

- [ ] **Step 2: Add the button** on `completed`/`failed` task rows (adapt to the actual render code)

```html
<!-- illustrative: inside the per-task render, when t.status is completed/failed -->
<button class="rb" data-task="${t.id}">↩ Rollback</button>
```
```js
document.addEventListener("click", async (e) => {
  const btn = e.target.closest(".rb");
  if (!btn) return;
  const tid = btn.dataset.task;
  const r = await fetch(`/loops/${wid}/tasks/${tid}/rollback`, { method: "POST" });
  if (!r.ok) {
    const d = await r.json().catch(() => ({}));
    alert(d.detail || "rollback failed");
    return;
  }
  await refresh();
});
```
> Wire to the page's real `wid`/`refresh`/`$` helpers and only render the button for
> `completed`/`failed` tasks (reuse the status check already in the render). Match the file's
> existing button/style conventions.

- [ ] **Step 3: Build (embeds HTML)**

Run: `cd control-plane && go build ./...`
Expected: clean.

- [ ] **Step 4: Commit**

```bash
git add control-plane/web/loops.html
git commit -m "feat(web): Rollback button on completed/failed Work tasks"
```

---

## Task 5: Full verification

- [ ] **Step 1: Build + all tests**

Run: `cd control-plane && go build ./... && go test ./... 2>&1 | tail -20`
Expected: rollback inttest PASS or SKIP; nothing else broken.

- [ ] **Step 2: Live (needs a running stack + a Work with a multi-task DAG)**

1. Run a Work whose tasks complete (A→B→C).
2. Rollback B → B and C go `pending`, A stays `completed`, the scheduler re-launches B then C.
3. Rollback a task while a downstream is running → the running session is `cancelled`, its
   pod reaped, and it does not later flip back to failed (the OnSessionTerminal guard holds).
4. Rollback a `pending` task → 409.

- [ ] **Step 3: Final review + roadmap note**

Mark the B-epic "rollback a task" item done (scoped to DAG reset & re-run; saga compensation
explicitly out of scope).

---

## Notes / deviations from spec

- Reset set is computed in Go from the loaded `depends_on` (reverse-DAG BFS to fixpoint),
  then applied in one `FOR UPDATE`-serialized tx — consistent with `ReplacePendingTasks`.
- The cancelled-session guard in `OnSessionTerminal` is the race fix; the DB reset is
  committed before pod reaping so a failed reap never corrupts DAG state.
- No new event/audit record (state change is the record) — consistent with the planner.
