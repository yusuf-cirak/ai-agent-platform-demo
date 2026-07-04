# Work Planner — LLM auto-decompose a Work goal into a task DAG

**Date:** 2026-07-04
**Status:** approved (brainstorming) → next: writing-plans
**Epic:** B (multi-agent Work). Completes the "planner splits a Work into tasks" promise.

## Problem

The DAG scheduler is complete: a `Loop`/Work holds `Task{AgentID, Title, DependsOn,
Status}`; the scheduler launches one ephemeral worker per ready task, orders by the
`depends_on` DAG, hands upstream task summaries down, and finalizes the Work when the DAG
drains. But tasks are created **manually** (createTask API). There is no component that
takes a Work *goal* and produces the task DAG. This spec adds that: an LLM **planner**.

## Decisions (confirmed in brainstorming)

1. **Output mode:** both propose and auto-run, via a flag. Default = propose (return the
   DAG for UI review/edit, user clicks Start). `auto_run: true` = decompose then
   immediately `StartLoop`.
2. **Where it runs:** CP-side LLM call — Go POSTs LiteLLM `/chat/completions` and parses
   structured JSON. Exactly the `GradeOutcome` pattern (no worker pod, no agentic loop).
3. **Agent assignment:** the planner assigns each task to an agent chosen from **this
   org/workspace's** agents (their name + soul/role are given in the prompt). Unknown
   name → safe fallback (the Work's default agent / empty = default toolset).
4. **Failure:** **fail-closed-soft** (planning ≠ grading: a missing grade is safe, a
   missing plan is not). On any failure the Work becomes `planning_failed` and the API
   returns 422 with a message; it never silently starts an empty DAG.
5. **Re-plan:** supported on both empty and non-empty Works. Empty → plan all tasks.
   Non-empty → delete `pending` tasks only, preserve `running`/`completed`/`failed`; the
   new plan's `depends_on` resolves only within the new plan (does not reference preserved
   tasks — keep it simple, no accidental edges). Safe even while the Work is `running`
   (in-flight pods untouched; only the pending queue is refreshed).

## Architecture

### Flow

```
POST /works/{id}/plan   body: { goal?: string, auto_run?: bool }
```

1. Load the Work (org/workspace scope enforced) + its goal (body `goal` overrides/sets it).
2. Load this org/workspace's agents → `[{name, soul}]` for the prompt, and a
   `name → agentID` map for resolution.
3. CP → LiteLLM `/chat/completions` with a strict **planner system prompt** demanding JSON:
   `{ "tasks": [ { "key": "t1", "title": "...", "agent": "<agent name>",
   "depends_on": ["t2", ...] } ] }`.
4. Parse: `stripJSONFence` (reused from runtimesvc grade helpers) → `json.Unmarshal`.
5. Validate (all backend — never trust the model output):
   - **Task cap:** ≤ 20 tasks, else `planning_failed`.
   - **Agent org-scope:** resolve `agent` name only within the loaded org/workspace map;
     unknown → fallback to the Work's default agent (or empty = default toolset). A raw
     agent **ID** in the field is NOT honored — resolution is by name against the scoped
     map only, so cross-org/workspace IDs can't be injected.
   - **Dangling dep:** a `depends_on` key not present among the plan's task keys →
     **reject** (fail-closed): the plan is malformed.
   - **Cycle check:** the `depends_on` graph must be topologically sortable; a cycle →
     `planning_failed` (else the scheduler waits forever).
6. Map task `key`s → generated task IDs; rewrite `depends_on` keys → IDs.
7. Persist: (re-)insert tasks as `pending` in one tx (see Re-plan). Emit a `WorkPlanned`
   event (the task list) to the event store.
8. If `auto_run` → `scheduler.StartLoop`. Else leave the Work idle for review; return the
   proposed DAG.

### Fail-closed-soft

Any of: `LITELLM_URL` unset, LiteLLM error/timeout/rate-limit, non-JSON / unparseable
output, empty `tasks`, over the cap, cycle, dangling dep → set Work status
`planning_failed`, return HTTP 422 `{error, detail}`. No tasks inserted, no run started.
The UI shows the message + a "retry / add tasks manually" affordance.

### Re-plan semantics

- **Empty Work (A):** insert all planned tasks (`pending`).
- **Non-empty Work (B):** `ReplacePendingTasks` — in one tx, delete rows where
  `status = 'pending'`, then insert the new plan's tasks (`pending`). `running`,
  `completed`, `failed` rows are untouched. New `depends_on` edges reference only new-plan
  keys.

## Components / units

- **`internal/planner/planner.go`** (new) — pure-ish planner: takes `(goal, []AgentInfo)`,
  calls LiteLLM, parses, validates (cap / cycle / dangling / resolve), returns
  `([]PlannedTask, error)`. Shares `stripJSONFence` with the grade helper (extract to a
  shared spot or duplicate the tiny fn — decide in the plan). Testable without a DB: the
  LiteLLM call is behind a small `chat(prompt) (string, error)` seam so tests inject the
  raw model output.
- **`internal/api/works.go`** — `POST /works/{id}/plan` handler: scope, orchestrate
  planner → store → optional StartLoop, map errors → 422/409/200.
- **`internal/store/works.go`** — `AgentsForPlanner(orgID, workspaceID) []AgentInfo`,
  `ReplacePendingTasks(ctx, workID, []NewTask) error` (tx: delete pending + batch insert),
  `SetLoopStatus(..., "planning_failed")` reuse.
- **`internal/store/schema_aaop.sql`** — allow `planning_failed` loop status (if a CHECK
  constraint enumerates statuses, extend it).
- **`web/loops.html`** — "✨ Auto-plan" button → goal input + `auto_run` checkbox → POST →
  render proposed DAG (reuse the task render) → "Start" (when not auto-run) /
  `planning_failed` message + retry.
- **proto / worker:** untouched (CP-side, like GradeOutcome).

## Testing

`internal/planner/planner_test.go` (model output injected via the `chat` seam):
- Happy path: fenced-JSON output → parsed; `key → depends_on` mapped correctly.
- Agent resolve: known name → ID; unknown name → fallback.
- Task cap exceeded (21 tasks) → error.
- Cycle (t1→t2→t1) → error.
- Dangling dep (depends_on an absent key) → error.
- Empty tasks → error.

`internal/api/works_plan_test.go` (or store-level):
- Fail-closed: LiteLLM unavailable → Work `planning_failed`, 422, no tasks inserted, no run.
- Re-plan: seed 1 running + 1 completed + 1 pending; re-plan → pending gone, running &
  completed preserved, new pending tasks present.

## Security / invariants

- All validation is backend; the model's output and the client body are both untrusted.
- Agent resolution is name-against-scoped-map only → no cross-org/workspace agent injection
  (consistent with the closed worker/secret IDOR seams).
- Task cap bounds pod/cost blast radius.
- Cycle + dangling checks keep the scheduler live.
- Fail-closed-soft: never launch an empty/garbage DAG.
- Workspace scope on the Work lookup (session workspace binding) — a Work in another
  workspace 404s.

## Out of scope (later)

- Planner-*agent* (a worker pod that plans agentically via `create_task`) — B option.
- Re-plan `depends_on` referencing preserved (running/done) tasks.
- Cost-aware planning (pick cheaper agents/models per task) — routing already handles model
  cost; agent choice stays capability-driven here.
