package api

import (
	"encoding/json"
	"net/http"

	"aapcp/internal/auth"
)

// getWorkspaceBudget returns the calling workspace's USD budget (0 = unlimited) and current spend.
func (a *API) getWorkspaceBudget(w http.ResponseWriter, r *http.Request) {
	ws := auth.Scope(r.Context())
	budget, _ := a.store.GetWorkspaceBudget(r.Context(), ws)
	spent, _ := a.store.WorkspaceSpendUSD(r.Context(), ws)
	writeJSON(w, http.StatusOK, map[string]any{"budget_usd": budget, "spent_usd": spent})
}

// setWorkspaceBudget sets the calling workspace's USD budget. Owner/admin only.
func (a *API) setWorkspaceBudget(w http.ResponseWriter, r *http.Request) {
	var b struct {
		BudgetUSD float64 `json:"budget_usd"`
	}
	_ = json.NewDecoder(r.Body).Decode(&b)
	// never trust the client: re-enforce the UI's constraints server-side.
	if b.BudgetUSD < 0 { // a negative budget would silently disable the spend gate (>0 check)
		http.Error(w, "budget_usd must be >= 0", http.StatusBadRequest)
		return
	}
	if !auth.AtLeast(auth.Role(r.Context()), "admin") {
		http.Error(w, "admin required", http.StatusForbidden)
		return
	}
	if err := a.store.SetWorkspaceBudget(r.Context(), auth.Scope(r.Context()), b.BudgetUSD); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"budget_usd": b.BudgetUSD})
}
