package api

import (
	"context"
	"encoding/json"
	"net/http"

	"aapcp/internal/store"
)

// orgSpend totals USD cost across the org's sessions (read-model over events).
func (a *API) orgSpend(ctx context.Context) float64 {
	rows, err := a.store.ListSessionsEnriched(ctx, store.DefaultOrgID, 1000)
	if err != nil {
		return 0
	}
	var total float64
	for _, r := range rows {
		total += costUSD(r.Model, r.PromptTokens, r.CompletionTokens)
	}
	return total
}

func (a *API) getGovernance(w http.ResponseWriter, r *http.Request) {
	s, err := a.store.GetSettings(r.Context(), store.DefaultOrgID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": s, "spend_usd": a.orgSpend(r.Context())})
}

func (a *API) setGovernance(w http.ResponseWriter, r *http.Request) {
	var b struct {
		BudgetUSD float64 `json:"budget_usd"`
		GateAll   bool    `json:"gate_all"`
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	if err := a.store.SetSettings(r.Context(), store.DefaultOrgID, b.BudgetUSD, b.GateAll); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
