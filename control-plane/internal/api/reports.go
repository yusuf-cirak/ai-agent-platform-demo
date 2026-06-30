package api

import (
	"net/http"
	"strconv"

	"aapcp/internal/store"
)

func (a *API) reportAgents(w http.ResponseWriter, r *http.Request) {
	rs, err := a.store.AgentReports(r.Context(), store.DefaultOrgID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, rs)
}

func (a *API) reportLoops(w http.ResponseWriter, r *http.Request) {
	rs, err := a.store.LoopReports(r.Context(), store.DefaultOrgID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, rs)
}

func (a *API) reportLoopDetail(w http.ResponseWriter, r *http.Request) {
	rs, err := a.store.LoopDetail(r.Context(), r.PathValue("id"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, rs)
}

func (a *API) reportTimeseries(w http.ResponseWriter, r *http.Request) {
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	rs, err := a.store.TokenTimeseries(r.Context(), store.DefaultOrgID, days)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, rs)
}
