# Task Rollback (DAG reset & re-run) — design

**Date:** 2026-07-05
**Status:** approved (brainstorming) → next: writing-plans
**Epic:** B (multi-agent Work). Delivers the "rollback a task" item; scoped to DAG-state
reset (NOT saga per-tool compensation).

## Problem / scope

A Work is a DAG of tasks; each task is an agent session that produced a `result` fed to its
downstream dependents. When a task's output is wrong, the user needs to redo from that point.

**Scope decision (from brainstorming):** rollback = **DAG reset & re-run** of the target
task + all its transitive downstream dependents. We do NOT attempt saga per-tool
compensation (undoing emails/HTTP calls is impossible and pod file writes are already
ephemeral). We reset only the durable DB state we own (task status + result) and re-run.

## Decisions (confirmed)

1. Rollback a `completed`/`failed` task → reset **it + all transitive downstream** to
   `pending`, clear their `result`. (Not just the task — its stale result feeds dependents.)
2. **Auto re-run** after reset (kick the scheduler). Running tasks in the reset set are
   cancelled + reaped first.
3. **No extra audit event** — the state change is the record (events are session-scoped;
   rollback is a Work-level action, consistent with the planner). Guard: only
   `completed`/`failed` tasks are rollbackable; workspace/org-scoped.

## Architecture

### 1. Store — `RollbackTask`

```
RollbackTask(ctx, workID, taskID string) (resetIDs, cancelledSessionIDs []string, err error)
```
- **Guard:** load the task; if its status ∉ {`completed`,`failed`} → return `ErrNotRollbackable`.
- Load all of the work's tasks with `depends_on`. Compute the reset set
  **S = {taskID} ∪ transitive downstream**: BFS over the reverse DAG — a task X is in S iff
  `X.depends_on ∩ S ≠ ∅` (repeat to fixpoint).
- In one tx (with `SELECT ... FOR UPDATE` on the loop row, matching `ReplacePendingTasks`):
  - Find running sessions for the set: `SELECT id FROM sessions WHERE work_task_id = ANY(S)
    AND status='running'` → `cancelledSessionIDs`; `UPDATE sessions SET status='cancelled',
    ended_at=now() WHERE id = ANY(cancelledSessionIDs)`.
  - `UPDATE loop_tasks SET status='pending', result=NULL WHERE id = ANY(S)`.
- Return `S` (resetIDs) + `cancelledSessionIDs`.

### 2. API — `POST /loops/{id}/tasks/{taskId}/rollback`

- Load the loop; enforce `loop.OrgID == auth.OrgID(ctx)` (mirrors `planWork`; 404 otherwise).
- `resetIDs, cancelledSessionIDs, err := store.RollbackTask(ctx, workID, taskID)`.
  - `ErrNotRollbackable` → 409 `{error:"not_rollbackable", detail}`.
- For each `sid` in `cancelledSessionIDs`: `a.launcher.ReapWorker(ctx, sid)` best-effort
  (delete the Job/pod/secret); log failures, don't abort the rollback.
- Kick the scheduler: `a.scheduler.StartLoop(ctx, workID)` (re-launches the now-`pending`
  target — its upstream deps are still `completed` — then downstream as the DAG advances).
  Guard: if `a.scheduler == nil` return 503 (mirrors `startWork`).
- Return 200 `{reset: resetIDs, work: <fresh GetLoop>}`.

### 3. Race guard — `OnSessionTerminal`

A reaped pod may emit a late terminal event whose `OnSessionTerminal(sessionID, ...)` would
flip the just-reset task back to `failed`/`completed`. Guard: at the top of
`OnSessionTerminal`, if the session's current status is already `cancelled`, no-op and
return (the rollback owns that task's state now). One small check reusing the session status.

### 4. UI — loops.html

On each `completed`/`failed` task row, add a "↩ Rollback" button →
`POST /loops/{id}/tasks/{taskId}/rollback` → on 200 `refresh()`. Reset tasks then render
`pending` (and, since the scheduler was kicked, transition to `running`). Reuse the existing
task render + `$`/`refresh` helpers. Show the 409 detail inline on failure.

## Testing

- **store (inttest, DB):** seed A→B→C (C depends on B, B depends on A), all `completed`.
  `RollbackTask(work, B)` → B and C are `pending` with `result` cleared; **A untouched**
  (`completed`). A `running` C → its session is `cancelled` and returned in
  `cancelledSessionIDs`. Rolling back a `pending` task → `ErrNotRollbackable`.
- **store (unit-ish):** transitive-downstream computation on a diamond DAG
  (A→B, A→C, B→D, C→D): rollback B resets {B,D}, leaves {A,C}. (Can be covered by the inttest
  or a pure helper test if the BFS is extracted.)
- **API (Go):** unknown/cross-org loop → 404; rollback a pending task → 409; happy path
  returns the reset id set (scheduler/launcher mocked or nil-guarded).

## Security / invariants

- Workspace/org-scoped: the loop-ownership check gates the action (no cross-org rollback).
- All validation backend; the client supplies only the path ids.
- `FOR UPDATE` on the loop row serializes rollback against a concurrent re-plan
  (`ReplacePendingTasks`) / another rollback — no interleaved half-reset.
- Best-effort reap never leaves the DAG inconsistent: the DB reset is committed first
  (source of truth); a failed pod delete just lingers until the normal reaper collects it,
  and the cancelled-session status makes its late terminal a no-op.

## Out of scope (later)

- Saga per-tool compensation / undoing external side effects (emails, HTTP) — deliberately
  rejected as partly impossible; not attempted.
- Reporting the irreversible side effects a rolled-back task performed (was brainstorming
  option C — dropped; can layer on later from the event log).
- Loop-level audit trail of who rolled back what (option B — deferred to a `loop_events`
  facility if governance needs it).
- Checkpoints / full state snapshots (the vision's B4 "replay") — separate, larger feature.
