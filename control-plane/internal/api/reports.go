package api

import (
	"net/http"
	"strconv"

	"aapcp/internal/auth"
)

func (a *API) reportAgents(w http.ResponseWriter, r *http.Request) {
	rs, err := a.store.AgentReports(r.Context(), auth.OrgID(r.Context()))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, rs)
}

func (a *API) reportLoops(w http.ResponseWriter, r *http.Request) {
	rs, err := a.store.LoopReports(r.Context(), auth.OrgID(r.Context()))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, rs)
}

func (a *API) reportLoopDetail(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	loop, err := a.store.GetLoop(r.Context(), id)
	if err != nil || loop.OrgID != auth.OrgID(r.Context()) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	rs, err := a.store.LoopDetail(r.Context(), id)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, rs)
}

func (a *API) reportTimeseries(w http.ResponseWriter, r *http.Request) {
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	rs, err := a.store.TokenTimeseries(r.Context(), auth.OrgID(r.Context()), days)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, rs)
}
