package api

import (
	"encoding/json"
	"net/http"

	"aapcp/internal/auth"
)

// addFeedback: POST /sessions/{id}/feedback {rating:+1|-1, comment}
func (a *API) addFeedback(w http.ResponseWriter, r *http.Request) {
	if ws, err := a.store.SessionWorkspace(r.Context(), r.PathValue("id")); err != nil || ws != auth.Scope(r.Context()) {
		http.Error(w, "session not found", http.StatusNotFound)
		return
	}
	var b struct {
		Rating  int    `json:"rating"`
		Comment string `json:"comment"`
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b.Rating == 0 {
		http.Error(w, "rating required (+1/-1)", http.StatusBadRequest)
		return
	}
	rating := 1
	if b.Rating < 0 {
		rating = -1
	}
	if err := a.store.AddFeedback(r.Context(), r.PathValue("id"), rating, b.Comment); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
