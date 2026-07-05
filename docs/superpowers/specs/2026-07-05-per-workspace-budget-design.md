# Per-Workspace Budget — design

**Date:** 2026-07-05
**Status:** approved (brainstorming) → next: writing-plans
**Related:** tenancy-auth memory (governance kept budget org-level — this adds the workspace
tier), [[scope-inconsistency-loops]] (org vs workspace scoping discipline).

## Problem / scope

Governance budget is **org-level** today (`Settings.BudgetUSD`, enforced from the event-store
spend meter at session-create, mid-flight, and resume). Teams share a workspace within an
org; there's no way to cap a single workspace's LLM spend. Add a **per-workspace budget**
enforced **alongside** the org budget (nested caps: a session runs only if under BOTH).

**Mechanism decision (from brainstorming):** extend the existing event-store spend meter with
a workspace dimension — NOT LiteLLM virtual keys. We already compute real per-session cost
from events; `sessions` already carry `workspace_id`, so a workspace spend total is the same
query with a `workspace_id` filter. Virtual keys (LiteLLM DB + master key + per-workspace key
lifecycle + per-session handoff) are far heavier and would collide with the BYOK per-request
key flow. Rejected.

## Decisions (confirmed)

1. **Extend our meter** (`WorkspaceSpendUSD`), not virtual keys.
2. **Nested enforcement, most-restrictive wins:** org budget (unchanged) AND workspace budget
   both apply; whichever is exceeded blocks/suspends. `0` workspace budget = unlimited (only
   the org cap applies).
3. **Storage:** a new `workspace_settings` table (extensible — room for `max_workers`/
   `max_loops` later), only `budget_usd` this round.

## Architecture

### 1. Schema + store

```sql
CREATE TABLE IF NOT EXISTS workspace_settings (
  workspace_id UUID PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
  budget_usd   DOUBLE PRECISION NOT NULL DEFAULT 0
);
```
Store methods (in `store/credit.go` / a small `workspace_settings.go`):
- `GetWorkspaceBudget(ctx, workspaceID) (float64, error)` — 0 when no row (unlimited).
- `SetWorkspaceBudget(ctx, workspaceID string, usd float64) error` — upsert on `workspace_id`.
- `WorkspaceSpendUSD(ctx, workspaceID) (float64, error)` — the existing `OrgSpendUSD` cost
  computation with `WHERE s.workspace_id = $1` instead of `s.org_id = $1` (identical
  token→cost math; same event/session join).

### 2. Enforcement — three sites, nested with the existing org checks

At each site, add a workspace check right after the org check; the workspace check is skipped
when `budget_usd == 0` (unlimited).

- **Session create** (`api.go`, where `orgSpend`/org-budget currently gates a new session):
  after the org 402, compute `WorkspaceSpendUSD(auth.Scope(ctx))`; if a workspace budget is
  set and spend ≥ it → **402** `{error:"workspace_budget_exceeded", spent, budget}`.
- **Mid-flight** (`runtimesvc/server.go`, the worker's budget poll that yields SUSPEND):
  the worker token already resolves a workspace via `WorkspaceForWorkerToken(token)`. After
  the org-budget SUSPEND check, if a workspace budget is set and `WorkspaceSpendUSD(ws)` ≥ it
  → **SUSPEND** (same signal/flow as the org path).
- **Resume** (`api.go` `autoResumeUnderBudget` / the resume gate): a suspended session may
  resume only when under BOTH the org and the workspace budget.

### 3. API + UI

- `GET /workspace/budget` → `{budget_usd, spent_usd}` for `auth.Scope(ctx)` (spent from
  `WorkspaceSpendUSD`). Read for any workspace member.
- `POST /workspace/budget` body `{budget_usd}` → set; **RBAC: owner/admin only** (mirror how
  `governance.go` gates the org settings write). Reject negative values.
- **UI:** a "Workspace budget" control on the governance/settings page (near the org budget):
  a `budget_usd` input + a "spent / limit" readout. Reuse the existing settings page shell +
  fetch/POST helpers.

## Testing

- **store (inttest, DB):** `SetWorkspaceBudget` upserts and `GetWorkspaceBudget` reads it back
  (0 when unset). `WorkspaceSpendUSD` for a workspace with seeded sessions/events returns the
  workspace's cost and **excludes** another workspace's sessions in the same org.
- **enforcement (Go):** with a workspace budget set below current spend, session-create
  returns 402 `workspace_budget_exceeded`; with budget 0, create is unaffected (org-only). A
  mid-flight check returns SUSPEND when the workspace (not org) cap is the one exceeded.
- **API (Go):** `POST /workspace/budget` as a non-admin → 403; negative value → 400; happy
  path stores under `auth.Scope`.

## Security / invariants

- Budget writes are RBAC-gated (owner/admin) and workspace-scoped (`auth.Scope`) — no
  cross-workspace budget change.
- Spend is computed server-side from the event store — never from client input.
- Org enforcement is unchanged; the workspace check is purely additive (can only make a
  session MORE restricted, never less), so it can't weaken the existing org cap.
- `0` budget = unlimited is explicit; a workspace with no `workspace_settings` row is
  unlimited at the workspace tier (still bounded by the org).

## Out of scope (later)

- Per-workspace `max_workers`/`max_loops` (the `workspace_settings` table is ready for them;
  not enforced this round — the task is budget).
- LiteLLM virtual keys / provider-side hard-stop (rejected; our mid-flight SUSPEND already
  stops spend).
- Budget alerts/notifications, spend history charts (reporting already has spend timeseries
  at the org level; a workspace breakdown can layer on later).
