package api

import (
	"net/http"

	"aapcp/internal/auth"
)

// listApprovals: GET /api/approvals — gated tool calls awaiting a human decision across the
// workspace's live sessions. Powers the TopBar notification bell + inbox.
func (a *API) listApprovals(w http.ResponseWriter, r *http.Request) {
	rows, err := a.store.PendingApprovals(r.Context(), auth.Scope(r.Context()))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, rows)
}
