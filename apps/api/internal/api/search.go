package api

import (
	"net/http"
	"strings"

	"aapcp/internal/auth"
)

// search is workspace-scoped global search across agents, loops, sessions and KBs.
// Empty query -> {"results":[]} (no store round-trip).
func (a *API) search(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	if strings.TrimSpace(q) == "" {
		writeJSON(w, http.StatusOK, map[string]any{"results": []any{}})
		return
	}
	hits, err := a.store.Search(r.Context(), auth.Scope(r.Context()), q)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": hits})
}
