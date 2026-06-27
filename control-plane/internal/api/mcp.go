package api

import (
	"encoding/json"
	"net/http"

	"aapcp/internal/store"
)

func (a *API) listMCP(w http.ResponseWriter, r *http.Request) {
	servers, err := a.store.ListMCPServers(r.Context(), store.DefaultOrgID)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, servers)
}

func (a *API) createMCP(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Name      string `json:"name"`
		URL       string `json:"url"`
		Transport string `json:"transport"`
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil || b.Name == "" || b.URL == "" {
		http.Error(w, "name and url required", http.StatusBadRequest)
		return
	}
	id, err := a.store.CreateMCPServer(r.Context(), store.DefaultOrgID, b.Name, b.URL, b.Transport)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}
