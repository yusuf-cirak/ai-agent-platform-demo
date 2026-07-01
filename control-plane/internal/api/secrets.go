package api

import (
	"encoding/json"
	"net/http"

	"aapcp/internal/store"
)

func (a *API) listSecrets(w http.ResponseWriter, r *http.Request) {
	ss, err := a.store.ListSecrets(r.Context(), store.DefaultOrgID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, ss) // metadata only — never the value
}

func (a *API) createSecret(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Name  string `json:"name"`
		Kind  string `json:"kind"`
		Value string `json:"value"`
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b.Name == "" || b.Value == "" {
		http.Error(w, "name and value required", http.StatusBadRequest)
		return
	}
	id, err := a.store.CreateSecret(r.Context(), store.DefaultOrgID, b.Name, b.Kind, b.Value)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

// GET /secrets/access?name= — per-use audit trail (optionally filtered by secret name).
func (a *API) secretAccessLog(w http.ResponseWriter, r *http.Request) {
	log, err := a.store.SecretAccessLog(r.Context(), store.DefaultOrgID, r.URL.Query().Get("name"), 100)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, log)
}

func (a *API) deleteSecret(w http.ResponseWriter, r *http.Request) {
	if err := a.store.DeleteSecret(r.Context(), r.PathValue("id")); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
