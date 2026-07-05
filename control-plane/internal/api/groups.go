package api

import (
	"encoding/json"
	"net/http"

	"aapcp/internal/auth"
)

func (a *API) listGroups(w http.ResponseWriter, r *http.Request) {
	gs, err := a.store.ListGroups(r.Context(), auth.Scope(r.Context()))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, gs)
}

func (a *API) createGroup(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Name, Color string
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b.Name == "" {
		http.Error(w, "name required", http.StatusBadRequest)
		return
	}
	id, err := a.store.CreateGroup(r.Context(), auth.Scope(r.Context()), b.Name, sanitizeColor(b.Color))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

func (a *API) deleteGroup(w http.ResponseWriter, r *http.Request) {
	ok, err := a.store.DeleteGroup(r.Context(), r.PathValue("id"), auth.Scope(r.Context()))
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
