package api

import (
	"encoding/json"
	"net/http"

	"aapcp/internal/store"
)

func (a *API) listSkills(w http.ResponseWriter, r *http.Request) {
	sk, err := a.store.ListSkills(r.Context(), store.DefaultOrgID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, sk)
}

func (a *API) createSkill(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Name    string            `json:"name"`
		Prompt  string            `json:"prompt"`
		Scripts map[string]string `json:"scripts"`
		Env     map[string]string `json:"env"`
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b.Name == "" {
		http.Error(w, "name required", http.StatusBadRequest)
		return
	}
	id, err := a.store.CreateSkill(r.Context(), store.DefaultOrgID, b.Name, b.Prompt, b.Scripts, b.Env, false)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

func (a *API) deleteSkill(w http.ResponseWriter, r *http.Request) {
	if err := a.store.DeleteSkill(r.Context(), r.PathValue("id")); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
