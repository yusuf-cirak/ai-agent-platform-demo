package api

import (
	"context"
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
	if err := a.admitWorker(ctx, store.DefaultOrgID); err != nil {
		return "", err // a resumed session still occupies a worker slot
	}
	settings, _ := a.store.GetSettings(ctx, store.DefaultOrgID)
	carrier := propagation.MapCarrier{}
	otel.GetTextMapPropagator().Inject(ctx, carrier)
	token, _ := a.store.IssueWorkerToken(ctx, workID, id, id)
	_ = a.store.SetStatus(ctx, id, "running")
	if a.launcher == nil {
		return "", nil // host-only dev: nothing to launch
	}
	return a.launcher.LaunchWorker(ctx, k8s.LaunchSpec{
		SessionID: id, WorkID: workID, Task: task, AgentID: agentID,
		LoopPrompt: settings.EffectiveLoopPrompt(), Token: token, Traceparent: carrier["traceparent"]})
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
	settings, _ := a.store.GetSettings(r.Context(), store.DefaultOrgID)
	if settings.BudgetUSD > 0 {
		if spend, _ := a.store.OrgSpendUSD(r.Context(), store.DefaultOrgID); spend >= settings.BudgetUSD {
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
func (a *API) autoResumeUnderBudget(ctx context.Context) {
	settings, _ := a.store.GetSettings(ctx, store.DefaultOrgID)
	spend, _ := a.store.OrgSpendUSD(ctx, store.DefaultOrgID)
	if settings.BudgetUSD > 0 && spend >= settings.BudgetUSD {
		return // still over budget
	}
	ids, err := a.store.SuspendedSessions(ctx, store.DefaultOrgID)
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
