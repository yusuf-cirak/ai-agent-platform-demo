package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"strings"

	"aapcp/internal/auth"
	"aapcp/internal/planner"
	"aapcp/internal/store"
)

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
			if wr, ok := a.launcher.(interface {
				ReapWorkspace(context.Context, string) error
			}); ok { // cancelled for good -> drop its persistent workspace too
				if err := wr.ReapWorkspace(ctx, sid); err != nil {
					log.Printf("rollback: reap workspace %s: %v", sid, err)
				}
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

func (a *API) createWork(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Goal string `json:"goal"`
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b.Goal == "" {
		http.Error(w, "goal required", http.StatusBadRequest)
		return
	}
	id, err := a.store.CreateLoop(r.Context(), auth.Scope(r.Context()), b.Goal)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

func (a *API) createTask(w http.ResponseWriter, r *http.Request) {
	workID := r.PathValue("id")
	loop, err := a.store.GetLoop(r.Context(), workID)
	if err != nil || loop.OrgID != auth.OrgID(r.Context()) {
		http.Error(w, "work not found", http.StatusNotFound)
		return
	}
	var b struct {
		Title     string   `json:"title"`
		AgentID   string   `json:"agent_id"`
		DependsOn []string `json:"depends_on"`
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b.Title == "" {
		http.Error(w, "title required", http.StatusBadRequest)
		return
	}
	if !a.agentExists(r.Context(), b.AgentID) {
		http.Error(w, "unknown agent_id", http.StatusBadRequest)
		return
	}
	if len(b.DependsOn) > 0 { // every dependency must be a task in THIS work
		existing, err := a.store.LoopTaskIDs(r.Context(), workID)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		set := idSet(existing, func(s string) string { return s })
		for _, dep := range b.DependsOn {
			if !set[dep] {
				http.Error(w, "depends_on references a task not in this work: "+dep, http.StatusBadRequest)
				return
			}
		}
	}
	id, err := a.store.CreateTask(r.Context(), workID, b.AgentID, b.Title, b.DependsOn)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

func (a *API) getWork(w http.ResponseWriter, r *http.Request) {
	work, err := a.store.GetLoop(r.Context(), r.PathValue("id"))
	if err != nil || work.OrgID != auth.OrgID(r.Context()) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, work)
}

func (a *API) workGraph(w http.ResponseWriter, r *http.Request) {
	// ownership: LoopGraph is org-unscoped, so gate on the loop's org first (else another
	// tenant reads this work's full DAG + sessions + events by id).
	if loop, err := a.store.GetLoop(r.Context(), r.PathValue("id")); err != nil || loop.OrgID != auth.OrgID(r.Context()) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	g, err := a.store.LoopGraph(r.Context(), r.PathValue("id"))
	if err != nil {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, g)
}

func (a *API) forkWork(w http.ResponseWriter, r *http.Request) {
	loop, err := a.store.GetLoop(r.Context(), r.PathValue("id"))
	if err != nil || loop.OrgID != auth.OrgID(r.Context()) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	id, err := a.store.ForkLoop(r.Context(), r.PathValue("id"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

// planWork decomposes a Work goal into a task DAG via the CP-side planner, then either
// returns the proposed DAG (default) or auto-runs it (auto_run). Fail-closed-soft: any
// planner failure sets the Work planning_failed and returns 422.
func (a *API) planWork(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	workID := r.PathValue("id")
	var b struct {
		Goal    string `json:"goal"`
		AutoRun bool   `json:"auto_run"`
	}
	_ = json.NewDecoder(r.Body).Decode(&b)

	// Resolve the planner LLM seam first; fail closed if unavailable (no silent empty run).
	// A missing LITELLM_URL is a SERVER misconfig, not this Work's fault, so we return 422
	// WITHOUT mutating the Work — and without touching the store, so the org-ownership
	// check below stays the only place we read/write it (no cross-org status write).
	chat := a.planChat
	if chat == nil {
		url := os.Getenv("LITELLM_URL")
		if url == "" {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]string{
				"error": "planner unavailable", "detail": "LITELLM_URL not configured"})
			return
		}
		model, opsCred := a.tenantOpsModel(ctx, auth.OrgID(ctx))
		key := os.Getenv("LITELLM_API_KEY")
		if key == "" {
			key = "sk-noauth"
		}
		chat = planner.NewLiteLLMChat(url, model, key, opsCred.APIKey)
	}

	loop, err := a.store.GetLoop(ctx, workID)
	if err != nil {
		http.Error(w, "work not found", http.StatusNotFound)
		return
	}
	if loop.OrgID != auth.OrgID(ctx) { // no cross-org planning
		http.Error(w, "work not found", http.StatusNotFound)
		return
	}
	goal := strings.TrimSpace(b.Goal)
	if goal == "" {
		goal = loop.Goal
	}
	if goal == "" {
		http.Error(w, "goal required", http.StatusBadRequest)
		return
	}
	if blocked, reason := promptJunk(goal); blocked {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "guardrail_blocked", "reason": reason})
		return
	}

	agentRows, err := a.store.ListAgents(ctx, auth.Scope(ctx)) // workspace-scoped
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	agents := make([]planner.AgentInfo, 0, len(agentRows))
	for _, ag := range agentRows {
		agents = append(agents, planner.AgentInfo{ID: ag.ID, Name: ag.Name, Soul: ag.Soul})
	}

	tasks, err := planner.Plan(ctx, goal, agents, chat)
	if err != nil {
		_ = a.store.SetLoopStatus(ctx, workID, "planning_failed")
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{
			"error": "planning failed", "detail": err.Error()})
		return
	}
	if err := a.store.ReplacePendingTasks(ctx, workID, buildPlannedTasks(tasks)); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	if b.AutoRun {
		if a.scheduler == nil {
			http.Error(w, "scheduler unavailable", http.StatusServiceUnavailable)
			return
		}
		if err := a.admitLoop(ctx, loop.OrgID); err != nil { // org-scoped limits (loop.OrgID, not workspace)
			writeLaunchErr(w, err)
			return
		}
		if err := a.scheduler.StartLoop(ctx, workID); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}

	fresh, _ := a.store.GetLoop(ctx, workID)
	writeJSON(w, http.StatusOK, map[string]any{"auto_run": b.AutoRun, "work": fresh})
}

// buildPlannedTasks maps planner output to the store's NewTask shape (fields are identical).
func buildPlannedTasks(in []planner.PlannedTask) []store.NewTask {
	out := make([]store.NewTask, 0, len(in))
	for _, t := range in {
		out = append(out, store.NewTask{Key: t.Key, AgentID: t.AgentID, Title: t.Title, DependsOn: t.DependsOn})
	}
	return out
}

func (a *API) startWork(w http.ResponseWriter, r *http.Request) {
	// ownership BEFORE availability: a cross-org caller must get 404, not a 503 that leaks
	// "scheduler is down" (and keeps the response consistent with getWork/workGraph).
	loop, err := a.store.GetLoop(r.Context(), r.PathValue("id"))
	if err != nil || loop.OrgID != auth.OrgID(r.Context()) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	if a.scheduler == nil {
		http.Error(w, "scheduler disabled (no k8s launcher)", http.StatusServiceUnavailable)
		return
	}
	if err := a.admitLoop(r.Context(), auth.OrgID(r.Context())); err != nil { // org-scoped limits, not workspace scope
		writeLaunchErr(w, err)
		return
	}
	if err := a.scheduler.StartLoop(r.Context(), r.PathValue("id")); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "started"})
}
