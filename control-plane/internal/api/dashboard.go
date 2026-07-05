package api

import (
	"net/http"

	"aapcp/internal/auth"
	"aapcp/internal/store"
)

// costUSD (display) delegates to the SINGLE pricing source used by the budget meter, so
// shown spend always matches enforced spend. See store.TokenCostUSD.
func costUSD(model string, prompt, completion int) float64 {
	return store.TokenCostUSD(model, prompt, completion)
}

type sessionView struct {
	store.SessionRow
	TotalTokens int     `json:"total_tokens"`
	CostUSD     float64 `json:"cost_usd"`
}

type agentHealth struct {
	Agent    string  `json:"agent"`
	Sessions int     `json:"sessions"`
	Tokens   int     `json:"tokens"`
	CostUSD  float64 `json:"cost_usd"`
}

// dashboard is the observability read-model: live + recent sessions with token/
// cost/tool metrics, org totals, and per-agent health. All derived from events.
func (a *API) dashboard(w http.ResponseWriter, r *http.Request) {
	rows, err := a.store.ListSessionsEnriched(r.Context(), auth.OrgID(r.Context()), 100)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	sessions := make([]sessionView, 0, len(rows))
	agents := map[string]*agentHealth{}
	var totalTokens, running int
	var totalCost float64
	for _, rw := range rows {
		tok := rw.PromptTokens + rw.CompletionTokens
		cost := costUSD(rw.Model, rw.PromptTokens, rw.CompletionTokens)
		sessions = append(sessions, sessionView{SessionRow: rw, TotalTokens: tok, CostUSD: cost})
		totalTokens += tok
		totalCost += cost
		if rw.Status == "running" {
			running++
		}
		name := rw.AgentName
		if name == "" {
			name = "(agentless)"
		}
		h := agents[name]
		if h == nil {
			h = &agentHealth{Agent: name}
			agents[name] = h
		}
		h.Sessions++
		h.Tokens += tok
		h.CostUSD += cost
	}
	agentList := make([]agentHealth, 0, len(agents))
	for _, h := range agents {
		agentList = append(agentList, *h)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sessions": sessions,
		"agents":   agentList,
		"totals": map[string]any{
			"sessions": len(rows), "running": running,
			"tokens": totalTokens, "cost_usd": totalCost,
		},
	})
}
