# Per-Workspace Budget Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Cap a workspace's LLM spend with a per-workspace budget, enforced alongside the existing org budget (nested; whichever cap is exceeded blocks/suspends).

**Architecture:** Extend the event-store spend meter with `WorkspaceSpendUSD` (the org query filtered by `workspace_id`); store per-workspace `budget_usd` in a new `workspace_settings` table; add a workspace check next to each of the three existing org-budget checks (session-create, mid-flight SUSPEND, resume); a `GET/POST /workspace/budget` API + settings UI.

**Tech Stack:** Go (pgx), gRPC (runtimesvc), vanilla JS. Reference spec: `docs/superpowers/specs/2026-07-05-per-workspace-budget-design.md`.

---

## File structure

- **`control-plane/internal/store/schema_aaop.sql`** — `workspace_settings` table.
- **`control-plane/internal/store/credit.go`** (or new `workspace_settings.go`) — `GetWorkspaceBudget`, `SetWorkspaceBudget`, `WorkspaceSpendUSD`.
- **`control-plane/internal/api/api.go`** — session-create workspace gate + Store-interface additions + route.
- **`control-plane/internal/api/resume.go`** — resume/auto-resume workspace gate.
- **`control-plane/internal/runtimesvc/server.go`** — mid-flight workspace SUSPEND + Store-interface additions.
- **`control-plane/internal/api/governance.go`** (or a new `workspace_budget.go`) — the two endpoints.
- **`control-plane/web/*`** — the settings-page control.
- **Tests:** `control-plane/internal/inttest/workspace_budget_test.go`.

---

## Task 1: schema + store (`WorkspaceSpendUSD`, Get/Set budget)

**Files:**
- Modify: `control-plane/internal/store/schema_aaop.sql`, `control-plane/internal/store/credit.go`
- Test: `control-plane/internal/inttest/workspace_budget_test.go`

- [ ] **Step 1: Add the table** to `schema_aaop.sql` (near the other governance/settings tables)

```sql
CREATE TABLE IF NOT EXISTS workspace_settings (
  workspace_id UUID PRIMARY KEY REFERENCES workspaces(id) ON DELETE CASCADE,
  budget_usd   DOUBLE PRECISION NOT NULL DEFAULT 0
);
```
> Confirm the schema is applied on startup (the store runs `schema_aaop.sql`). Confirm the
> `workspaces` table + `id` column name to make the FK valid; drop the FK if `workspaces`
> uses a different PK name and just keep `workspace_id UUID PRIMARY KEY`.

- [ ] **Step 2: Write the failing integration test**

Mirror the harness (`store.New(ctx, dsn())` + `t.Skipf`; `dsn()` in `flow_test.go`).

```go
// control-plane/internal/inttest/workspace_budget_test.go
package inttest

import (
	"context"
	"testing"

	"aapcp/internal/store"
)

func TestWorkspaceBudgetRoundTrip(t *testing.T) {
	ctx := context.Background()
	st, err := store.New(ctx, dsn())
	if err != nil {
		t.Skipf("no postgres: %v", err)
	}
	defer st.Close()

	ws := store.DefaultWorkspaceID
	if err := st.SetWorkspaceBudget(ctx, ws, 12.50); err != nil {
		t.Fatal(err)
	}
	got, err := st.GetWorkspaceBudget(ctx, ws)
	if err != nil || got != 12.50 {
		t.Fatalf("want 12.50, got %v err=%v", got, err)
	}
	// upsert overwrites
	if err := st.SetWorkspaceBudget(ctx, ws, 0); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.GetWorkspaceBudget(ctx, ws); got != 0 {
		t.Fatalf("want 0 after upsert, got %v", got)
	}
	// spend is a non-negative float for a real workspace (0 with no sessions)
	if _, err := st.WorkspaceSpendUSD(ctx, ws); err != nil {
		t.Fatalf("WorkspaceSpendUSD: %v", err)
	}
}
```

- [ ] **Step 3: Run to verify it fails**

Run: `cd control-plane && go test ./internal/inttest/ -run TestWorkspaceBudget` → FAIL (undefined methods).

- [ ] **Step 4: Implement in `store/credit.go`**

```go
// GetWorkspaceBudget returns a workspace's USD budget (0 = unlimited / no row).
func (s *Store) GetWorkspaceBudget(ctx context.Context, workspaceID string) (float64, error) {
	var b float64
	err := s.pool.QueryRow(ctx, `SELECT budget_usd FROM workspace_settings WHERE workspace_id=$1`, workspaceID).Scan(&b)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, nil
		}
		return 0, err
	}
	return b, nil
}

// SetWorkspaceBudget upserts a workspace's USD budget.
func (s *Store) SetWorkspaceBudget(ctx context.Context, workspaceID string, usd float64) error {
	_, err := s.pool.Exec(ctx,
		`INSERT INTO workspace_settings (workspace_id, budget_usd) VALUES ($1,$2)
		 ON CONFLICT (workspace_id) DO UPDATE SET budget_usd=$2`, workspaceID, usd)
	return err
}
```
And `WorkspaceSpendUSD` — copy the body of `OrgSpendUSD` in the same file and change the
single `WHERE s.org_id = $1` to `WHERE s.workspace_id = $1`:
```go
// WorkspaceSpendUSD totals this workspace's LLM cost from the event store (same math as
// OrgSpendUSD, filtered by workspace instead of org).
func (s *Store) WorkspaceSpendUSD(ctx context.Context, workspaceID string) (float64, error) {
	// <same query as OrgSpendUSD but: WHERE s.workspace_id = $1>
}
```
> Read `OrgSpendUSD` and reproduce it exactly with the one predicate swapped. Ensure `errors`,
> `github.com/jackc/pgx/v5` (for `pgx.ErrNoRows`) are imported (match how other store files
> import pgx; some use `pgx.ErrNoRows`, some `sql.ErrNoRows` — use whatever the file already uses).

- [ ] **Step 5: Run to verify it passes + build**

Run: `cd control-plane && go build ./... && go test ./internal/inttest/ -run TestWorkspaceBudget -v 2>&1 | tail`
Expected: PASS (or SKIP without a DB; then build is the gate).

- [ ] **Step 6: Commit**

```bash
git add control-plane/internal/store/schema_aaop.sql control-plane/internal/store/credit.go control-plane/internal/inttest/workspace_budget_test.go
git commit -m "feat(store): workspace_settings + WorkspaceSpendUSD/Get/SetWorkspaceBudget"
```

---

## Task 2: enforce at session-create + resume

**Files:**
- Modify: `control-plane/internal/api/api.go`, `control-plane/internal/api/resume.go`

**Context:** add a workspace-budget gate right after each existing org gate. The workspace
scope is `auth.Scope(ctx)` at create; for resume, the session's workspace (via its session
row / `GetSessionMeta`-style lookup — confirm how resume already gets session context).

- [ ] **Step 1: Add `GetWorkspaceBudget`/`WorkspaceSpendUSD` to the api `Store` interface**

In `api.go`'s `Store interface`, add:
```go
	GetWorkspaceBudget(ctx context.Context, workspaceID string) (float64, error)
	WorkspaceSpendUSD(ctx context.Context, workspaceID string) (float64, error)
	SetWorkspaceBudget(ctx context.Context, workspaceID string, usd float64) error
```

- [ ] **Step 2: Session-create gate** — in `api.go` right after the existing org check
(currently `if settings.BudgetUSD > 0 && a.orgSpend(r.Context()) >= settings.BudgetUSD { 402 }`):

```go
	if ws := auth.Scope(r.Context()); ws != "" {
		if wb, _ := a.store.GetWorkspaceBudget(r.Context(), ws); wb > 0 {
			if spend, _ := a.store.WorkspaceSpendUSD(r.Context(), ws); spend >= wb {
				http.Error(w, "workspace budget exceeded", http.StatusPaymentRequired)
				return
			}
		}
	}
```

- [ ] **Step 3: Resume gates** — in `resume.go`, mirror the org checks at both the manual
`resumeSession` (~line 50) and `autoResumeUnderBudget` (~line 68). For the session's workspace,
use the session's workspace id (confirm the seam — the resume path has the session id; get its
workspace via the session row, e.g. a `SessionWorkspace(id)` reader or an existing meta call).
Manual resume:
```go
	if ws := /* session's workspace */; ws != "" {
		if wb, _ := a.store.GetWorkspaceBudget(r.Context(), ws); wb > 0 {
			if spend, _ := a.store.WorkspaceSpendUSD(r.Context(), ws); spend >= wb {
				http.Error(w, "still over workspace budget — raise the workspace limit first", http.StatusPaymentRequired)
				return
			}
		}
	}
```
> If there's no cheap session→workspace reader, add a tiny `SessionWorkspace(ctx, id) (string, error)`
> to the store (`SELECT workspace_id FROM sessions WHERE id=$1`) + the interface. For
> `autoResumeUnderBudget` (which sweeps the org's suspended sessions), skip resuming a session
> whose workspace is still over its workspace budget (per-session workspace lookup).

- [ ] **Step 4: Build + tests**

Run: `cd control-plane && go build ./... && go test ./... 2>&1 | tail -12`
Expected: clean; no regressions.

- [ ] **Step 5: Commit**

```bash
git add control-plane/internal/api/api.go control-plane/internal/api/resume.go
git commit -m "feat(api): enforce workspace budget at session-create + resume (nested with org)"
```

---

## Task 3: enforce mid-flight (runtimesvc SUSPEND)

**Files:**
- Modify: `control-plane/internal/runtimesvc/server.go`

**Context:** the mid-flight budget poll (~line 460-462) suspends a session when
`OrgSpendUSD(DefaultOrgID) >= settings.BudgetUSD`. Add a workspace SUSPEND right after, using
`WorkspaceForWorkerToken` (already resolved for other purposes at ~line 222) to get the
workspace, and the new store methods.

- [ ] **Step 1: Add methods to the runtimesvc `Store` interface**

```go
	GetWorkspaceBudget(ctx context.Context, workspaceID string) (float64, error)
	WorkspaceSpendUSD(ctx context.Context, workspaceID string) (float64, error)
```
(`WorkspaceForWorkerToken` is already there.)

- [ ] **Step 2: Add the workspace SUSPEND** right after the org SUSPEND check (mirror it):

```go
	// workspace budget: suspend when the workspace cap (not just the org cap) is exceeded
	if ws, ok := s.store.WorkspaceForWorkerToken(ctx, <the token var used at line 222>); ok && ws != "" {
		if wb, _ := s.store.GetWorkspaceBudget(ctx, ws); wb > 0 {
			if spend, _ := s.store.WorkspaceSpendUSD(ctx, ws); spend >= wb {
				// <emit the same SUSPEND signal the org path emits here>
			}
		}
	}
```
> Read the org SUSPEND block fully and replicate its exact suspend action (the same
> HumanIntervention/SUSPEND command the org path sends). Use the token variable already in
> scope in that handler (the one passed to `WorkspaceForWorkerToken` at ~line 222).

- [ ] **Step 3: Build + tests**

Run: `cd control-plane && go build ./... && go test ./internal/runtimesvc/ ./... 2>&1 | tail -12`
Expected: clean; no regressions.

- [ ] **Step 4: Commit**

```bash
git add control-plane/internal/runtimesvc/server.go
git commit -m "feat(worker): mid-flight SUSPEND on workspace budget (nested with org)"
```

---

## Task 4: API endpoints + settings UI

**Files:**
- Modify/create: `control-plane/internal/api/governance.go` (or `workspace_budget.go`), `control-plane/internal/api/api.go` (routes)
- Modify: the settings/governance web page
- Test: `control-plane/internal/api/workspace_budget_test.go`

- [ ] **Step 1: Write the failing test** (RBAC + validation, mirroring governance.go's pattern)

```go
// control-plane/internal/api/workspace_budget_test.go
package api

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSetWorkspaceBudgetRejectsNegative(t *testing.T) {
	a := &API{}
	req := httptest.NewRequest("POST", "/workspace/budget", strings.NewReader(`{"budget_usd":-5}`))
	rec := httptest.NewRecorder()
	a.setWorkspaceBudget(rec, req)
	if rec.Code != 400 {
		t.Fatalf("want 400 for negative budget, got %d", rec.Code)
	}
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `cd control-plane && go test ./internal/api/ -run TestSetWorkspaceBudget` → FAIL (undefined `setWorkspaceBudget`).

- [ ] **Step 3: Implement the handlers** (mirror `governance.go`'s get/set + RBAC)

```go
func (a *API) getWorkspaceBudget(w http.ResponseWriter, r *http.Request) {
	ws := auth.Scope(r.Context())
	budget, _ := a.store.GetWorkspaceBudget(r.Context(), ws)
	spent, _ := a.store.WorkspaceSpendUSD(r.Context(), ws)
	writeJSON(w, http.StatusOK, map[string]any{"budget_usd": budget, "spent_usd": spent})
}

func (a *API) setWorkspaceBudget(w http.ResponseWriter, r *http.Request) {
	// RBAC: owner/admin only — mirror how governance.go gates the org settings write.
	var b struct{ BudgetUSD float64 `json:"budget_usd"` }
	_ = json.NewDecoder(r.Body).Decode(&b)
	if b.BudgetUSD < 0 {
		http.Error(w, "budget must be >= 0", http.StatusBadRequest)
		return
	}
	if err := a.store.SetWorkspaceBudget(r.Context(), auth.Scope(r.Context()), b.BudgetUSD); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"budget_usd": b.BudgetUSD})
}
```
> Copy the exact RBAC guard `governance.go`'s setter uses (e.g. an `auth.AtLeast(role,"admin")`
> check) and place it at the top of `setWorkspaceBudget`. The negative-budget test must pass
> with a nil store, so validate the body BEFORE touching `a.store` (as written).

Register routes in `api.go Routes()`:
```go
	mux.HandleFunc("GET /workspace/budget", a.getWorkspaceBudget)
	mux.HandleFunc("POST /workspace/budget", a.setWorkspaceBudget)
```

- [ ] **Step 4: UI** — add a "Workspace budget" control to the governance/settings page (find
  it: `grep -rln "budget\|governance\|/governance" control-plane/web/`). A `budget_usd` number
  input + a "spent / limit" readout from `GET /workspace/budget`; POST on save. Reuse the
  page's existing fetch/`$` helpers + style. Show it near the org budget control.

- [ ] **Step 5: Build + tests**

Run: `cd control-plane && go build ./... && go test ./internal/api/ -run TestSetWorkspaceBudget -v && go test ./... 2>&1 | tail`
Expected: PASS / no regressions.

- [ ] **Step 6: Commit**

```bash
git add control-plane/internal/api/ control-plane/web/
git commit -m "feat(api,web): AI budget — GET/POST /workspace/budget + settings UI"
```

---

## Task 5: Full verification

- [ ] **Step 1: Build + all tests**

Run: `cd control-plane && go build ./... && go test ./... 2>&1 | tail -20`
Expected: workspace-budget inttest PASS or SKIP; api tests PASS; nothing else broken.

- [ ] **Step 2: Live (needs a running stack)**

1. Set a workspace budget of $0.01 on the settings page. Run an agent that spends > $0.01.
2. A new session in that workspace is refused with 402 `workspace budget exceeded`; a running
   session hits SUSPEND mid-flight; both the org budget (unchanged) and workspace budget show
   in the UI.
3. Set the workspace budget back to 0 (unlimited) → sessions run again (org cap still applies).
4. Confirm a DIFFERENT workspace in the same org is unaffected (its own spend/cap).

- [ ] **Step 3: Final review + note**

Mark the per-workspace budget item done. Per-workspace `max_workers`/`max_loops` remain
deferred (the `workspace_settings` table is ready for them).

---

## Notes / deviations from spec

- Reuses the event-store meter (not LiteLLM virtual keys) — `WorkspaceSpendUSD` is `OrgSpendUSD`
  with the workspace predicate.
- Nested/additive: every workspace check sits AFTER the org check and only adds restriction,
  so the existing org enforcement is untouched.
- `0` budget = unlimited (the `wb > 0` guard); a workspace with no row is unlimited at the
  workspace tier.
