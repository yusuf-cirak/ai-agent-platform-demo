package api

import (
	"context"
	"encoding/json"
	"net/http"

	"aapcp/internal/auth"
)

// orgSpend totals USD cost across the org's sessions (read-model over events).
func (a *API) orgSpend(ctx context.Context) float64 {
	// Use the SQL meter (same one mid-flight uses) — the old ListSessionsEnriched(…,1000)
	// path capped at 1000 sessions, so a very active org's spend was undercounted and the
	// create-time budget gate wouldn't fire when it should.
	spend, _ := a.store.OrgSpendUSD(ctx, auth.OrgID(ctx))
	return spend
}

func (a *API) getGovernance(w http.ResponseWriter, r *http.Request) {
	s, err := a.store.GetSettings(r.Context(), auth.OrgID(r.Context()))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	rules, _ := a.store.ListRules(r.Context(), auth.OrgID(r.Context()))
	writeJSON(w, http.StatusOK, map[string]any{
		"settings": s, "rules": rules, "spend_usd": a.orgSpend(r.Context()),
	})
}

func (a *API) setGovernance(w http.ResponseWriter, r *http.Request) {
	if !auth.AtLeast(auth.Role(r.Context()), "admin") {
		http.Error(w, "admin required", http.StatusForbidden)
		return
	}
	var b struct {
		BudgetUSD      float64 `json:"budget_usd"`
		GateAll        bool    `json:"gate_all"`
		PermissionMode string  `json:"permission_mode"`
		LoopPrompt     string  `json:"loop_prompt"`
		MaxWorkers     int     `json:"max_workers"`
		MaxLoops       int     `json:"max_loops"`
		OpsModel       string  `json:"ops_model"`
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	// never trust the client: re-enforce the UI's constraints server-side.
	if b.BudgetUSD < 0 { // a negative budget would silently disable the spend gate (>0 check)
		http.Error(w, "budget_usd must be >= 0", http.StatusBadRequest)
		return
	}
	if b.PermissionMode == "" {
		b.PermissionMode = "auto"
	}
	switch b.PermissionMode { // gate policy — reject unknown so the safety gate can't be bypassed
	case "auto", "ask", "readonly", "plan":
	default:
		http.Error(w, "permission_mode must be one of auto|ask|readonly|plan", http.StatusBadRequest)
		return
	}
	if b.MaxWorkers < 0 || b.MaxLoops < 0 {
		http.Error(w, "max_workers/max_loops must be >= 0", http.StatusBadRequest)
		return
	}
	if err := a.store.SetSettings(r.Context(), auth.OrgID(r.Context()), b.BudgetUSD, b.GateAll, b.PermissionMode, b.LoopPrompt, b.MaxWorkers, b.MaxLoops, b.OpsModel); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	a.autoResumeUnderBudget(r.Context(), auth.OrgID(r.Context())) // a credit top-up resumes this org's budget-suspended sessions
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) createRule(w http.ResponseWriter, r *http.Request) {
	if !auth.AtLeast(auth.Role(r.Context()), "admin") {
		http.Error(w, "admin required", http.StatusForbidden)
		return
	}
	var b struct{ Effect, Pattern string }
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b.Pattern == "" ||
		(b.Effect != "allow" && b.Effect != "deny" && b.Effect != "ask") {
		http.Error(w, "effect(allow|deny|ask) + pattern required", http.StatusBadRequest)
		return
	}
	id, err := a.store.CreateRule(r.Context(), auth.OrgID(r.Context()), b.Effect, b.Pattern)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

func (a *API) deleteRule(w http.ResponseWriter, r *http.Request) {
	if !auth.AtLeast(auth.Role(r.Context()), "admin") {
		http.Error(w, "admin required", http.StatusForbidden)
		return
	}
	ok, err := a.store.DeleteRule(r.Context(), r.PathValue("id"), auth.OrgID(r.Context()))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if !ok {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
