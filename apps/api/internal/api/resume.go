package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"aapcp/internal/auth"
	"aapcp/internal/k8s"
	"aapcp/internal/store"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
)

// launchResume relaunches a worker for an existing session; the worker replays the event
// log and continues (durable resume). Shared by the manual button + credit-top-up auto-resume.
func (a *API) launchResume(ctx context.Context, id string) (string, error) {
	workID, agentID, task, _, err := a.store.GetSessionMeta(ctx, id)
	if err != nil {
		return "", err
	}
	orgID, _ := a.store.SessionOrg(ctx, id) // this session's real org, not DefaultOrgID
	if orgID == "" {
		orgID = store.DefaultOrgID
	}
	// Same credential a first launch carries (startWorker): without it a resumed BYOK session
	// would run on the platform key — or not at all. Fails closed like launchSession.
	model := ""
	if agentID != "" {
		ag, err := a.store.GetAgent(ctx, agentID)
		if err != nil || ag == nil {
			return "", fmt.Errorf("resolve agent %s for model credential: %w", agentID, err)
		}
		model = ag.Model
	}
	cred, err := a.resolveModelCred(ctx, model, orgID)
	if err != nil {
		return "", err
	}
	if err := a.admitWorker(ctx, orgID); err != nil {
		return "", err // a resumed session still occupies a worker slot
	}
	settings, _ := a.store.GetSettings(ctx, orgID)
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)
	token, _ := a.store.IssueWorkerToken(ctx, workID, id, id)
	_ = a.store.SetStatus(ctx, id, "running")
	if a.launcher == nil {
		return "", nil // host-only dev: nothing to launch
	}
	credJSON, _ := json.Marshal(cred)
	return a.launcher.LaunchWorker(ctx, k8s.LaunchSpec{
		SessionID: id, WorkID: workID, Task: task, AgentID: agentID, Gate: settings.GateAll,
		LoopPrompt: settings.EffectiveLoopPrompt(), Token: token, Traceparent: carrier["traceparent"],
		SecretEnv: map[string]string{"MODEL_CRED": string(credJSON)}})
}

// resumeSession: POST /sessions/{id}/resume — resume a suspended session (if not over budget).
func (a *API) resumeSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if ws, err := a.store.SessionWorkspace(r.Context(), id); err != nil || ws != auth.Scope(r.Context()) {
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	_, _, _, status, err := a.store.GetSessionMeta(r.Context(), id)
	if err != nil {
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	if status != "suspended" {
		http.Error(w, "session is not suspended", http.StatusConflict)
		return
	}
	orgID, _ := a.store.SessionOrg(r.Context(), id) // gate on THIS session's org, not DefaultOrgID
	if orgID == "" {
		orgID = store.DefaultOrgID
	}
	settings, _ := a.store.GetSettings(r.Context(), orgID)
	if settings.BudgetUSD > 0 {
		if spend, _ := a.store.OrgSpendUSD(r.Context(), orgID); spend >= settings.BudgetUSD {
			http.Error(w, "still over budget — raise the credit limit first", http.StatusPaymentRequired)
			return
		}
	}
	if ws, _ := a.store.SessionWorkspace(r.Context(), id); ws != "" {
		if wb, _ := a.store.GetWorkspaceBudget(r.Context(), ws); wb > 0 {
			if spend, _ := a.store.WorkspaceSpendUSD(r.Context(), ws); spend >= wb {
				http.Error(w, "still over workspace budget", http.StatusPaymentRequired)
				return
			}
		}
	}
	job, err := a.launchResume(r.Context(), id)
	if err != nil {
		writeLaunchErr(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"resumed": id, "job": job})
}

// autoResumeUnderBudget resumes the org's suspended sessions when the budget now covers
// current spend (called after a credit top-up). Best-effort.
func (a *API) autoResumeUnderBudget(ctx context.Context, orgID string) {
	if orgID == "" {
		orgID = store.DefaultOrgID
	}
	settings, _ := a.store.GetSettings(ctx, orgID)
	spend, _ := a.store.OrgSpendUSD(ctx, orgID)
	if settings.BudgetUSD > 0 && spend >= settings.BudgetUSD {
		return // still over budget
	}
	ids, err := a.store.SuspendedSessions(ctx, orgID)
	if err != nil {
		return
	}
	for _, id := range ids {
		if ws, _ := a.store.SessionWorkspace(ctx, id); ws != "" {
			if wb, _ := a.store.GetWorkspaceBudget(ctx, ws); wb > 0 {
				if wspend, _ := a.store.WorkspaceSpendUSD(ctx, ws); wspend >= wb {
					continue // still over this session's workspace budget
				}
			}
		}
		_, _ = a.launchResume(ctx, id)
	}
}
