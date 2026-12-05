package api

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"

	"aapcp/internal/store"
)

// ErrBudget: the tenant is over its org or workspace budget.
var ErrBudget = errors.New("budget exceeded")

func envInt(k string, def int) int {
	if n, err := strconv.Atoi(os.Getenv(k)); err == nil && n >= 0 {
		return n
	}
	return def
}

// Delegate starts a subagent (child session) for a running parent session and returns its id.
// Everything the child may do is derived from the PARENT, never from the caller's request:
//   - tenant: org + workspace + agent are copied from the parent row (CreateChildSession),
//   - permissions: same agent (same tools/connectors/knowledge) and the same org permission
//     mode + rules + gate; the parent's "don't ask again" approvals are NOT inherited — so the
//     child can never hold more permission than the parent,
//   - budget: the org and workspace budgets and the worker caps gate the launch, and the
//     child's spend counts against the same budgets while it runs,
//   - depth / fan-out: DELEGATE_MAX_DEPTH (default 2) and DELEGATE_MAX_CHILDREN per parent
//     (default 8), enforced atomically in the insert.
//
// key is the parent's idempotency key for this call ("" = none). A parent that crashed and
// resumed re-runs its unfinished delegate call with the same key: it gets the child that call
// already started — no second child, no second launch, and no new budget/limit check.
func (a *API) Delegate(ctx context.Context, parentID, task, key string) (string, error) {
	if id, ok := a.store.ChildByDelegateKey(ctx, parentID, key); ok {
		return id, nil
	}
	workID, agentID, _, _, err := a.store.GetSessionMeta(ctx, parentID)
	if err != nil {
		return "", fmt.Errorf("parent session: %w", err)
	}
	orgID, _ := a.store.SessionOrg(ctx, parentID)
	if orgID == "" {
		orgID = store.DefaultOrgID
	}
	settings, _ := a.store.GetSettings(ctx, orgID)
	if settings.BudgetUSD > 0 {
		if spend, _ := a.store.OrgSpendUSD(ctx, orgID); spend >= settings.BudgetUSD {
			return "", fmt.Errorf("%w: org", ErrBudget)
		}
	}
	if ws, _ := a.store.SessionWorkspace(ctx, parentID); ws != "" {
		if wb, _ := a.store.GetWorkspaceBudget(ctx, ws); wb > 0 {
			if spend, _ := a.store.WorkspaceSpendUSD(ctx, ws); spend >= wb {
				return "", fmt.Errorf("%w: workspace", ErrBudget)
			}
		}
	}
	model := ""
	if agentID != "" {
		ag, err := a.store.GetAgent(ctx, agentID)
		if err != nil || ag == nil { // fail closed, like launchSession
			return "", fmt.Errorf("resolve agent %s for model credential: %w", agentID, err)
		}
		model = ag.Model
	}
	cred, err := a.resolveModelCred(ctx, model, orgID)
	if err != nil {
		return "", err
	}
	if err := a.admitWorker(ctx, orgID); err != nil {
		return "", err
	}
	id, err := a.store.CreateChildSession(ctx, parentID, task, key,
		envInt("DELEGATE_MAX_DEPTH", 2), envInt("DELEGATE_MAX_CHILDREN", 8))
	if err != nil {
		if existing, ok := a.store.ChildByDelegateKey(ctx, parentID, key); ok {
			return existing, nil // lost a race with the same call: its child is ours
		}
		return "", err
	}
	if err := a.startWorker(ctx, id, workID, task, agentID, false, settings, "", 0, cred, false); err != nil {
		_ = a.store.SetStatus(ctx, id, "failed") // don't leave a pending child holding a worker slot
		return "", err
	}
	return id, nil
}
