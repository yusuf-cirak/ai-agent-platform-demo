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
		Name       string            `json:"name"`
		URL        string            `json:"url"`
		Transport  string            `json:"transport"`
		CatalogKey string            `json:"catalog_key"`
		Params     map[string]string `json:"params"`  // catalog param values (may be secret)
		Headers    map[string]string `json:"headers"` // custom raw headers
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	name, u2, transport := b.Name, b.URL, b.Transport
	headers := b.Headers
	if b.CatalogKey != "" { // resolve a catalog integration into url + headers
		e, ok := catalogEntry(b.CatalogKey)
		if !ok {
			http.Error(w, "unknown catalog_key", http.StatusBadRequest)
			return
		}
		if name == "" {
			name = e.Name
		}
		transport = e.Transport
		u2 = subst(e.URLTemplate, b.Params)
		headers = map[string]string{}
		for k, v := range e.Headers {
			headers[k] = subst(v, b.Params)
		}
	}
	if name == "" || u2 == "" {
		http.Error(w, "name and url required", http.StatusBadRequest)
		return
	}
	if transport == "" {
		transport = "http"
	}
	if transport != "http" && transport != "sse" {
		http.Error(w, "transport must be http or sse (stdio is a later phase)", http.StatusBadRequest)
		return
	}
	// only http(s) URLs; the worker additionally enforces the SSRF egress guard at connect time.
	if u, err := url.Parse(u2); err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		http.Error(w, "url must be http(s)", http.StatusBadRequest)
		return
	}
	id, err := a.store.CreateMCPServer(r.Context(), store.DefaultOrgID, name, u2, transport, headers)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}
