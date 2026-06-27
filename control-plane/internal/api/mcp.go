package api

import (
	"encoding/json"
	"net/http"
	"net/url"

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
	// SSRF guard: only http(s) URLs. ponytail: not blocking private/loopback here —
	// demo MCP servers run on localhost/host.docker.internal. For multi-tenant prod,
	// add an allowlist + block metadata IPs (169.254/16) here; redirects are already
	// disabled worker-side so a stored-safe URL can't 302 into the internal network.
	if u, err := url.Parse(b.URL); err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		http.Error(w, "url must be http(s)", http.StatusBadRequest)
		return
	}
	id, err := a.store.CreateMCPServer(r.Context(), store.DefaultOrgID, b.Name, b.URL, b.Transport)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}
