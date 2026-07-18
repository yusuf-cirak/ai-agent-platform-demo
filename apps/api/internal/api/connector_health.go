package api

import (
	"net/http"

	"aapcp/internal/auth"
	"aapcp/internal/connectors"
)

// testConnector health-checks a connector: for an app connector it resolves the stored credential
// and (if the manifest declares a `probe`) makes a real no-param auth-verify call; otherwise it
// reports whether a credential is present. Remote connectors report configured-only (their own
// handshake happens in the worker). Never returns the credential value.
// POST /connectors/{id}/test  ->  {ok, detail}
func (a *API) testConnector(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	scope := auth.Scope(r.Context())
	org := auth.OrgID(r.Context())

	// ownership + get name(slug)/transport
	var name, transport string
	found := false
	if servers, err := a.store.ListConnectors(r.Context(), scope); err == nil {
		for _, s := range servers {
			if s.ID == id {
				name, transport, found = s.Name, s.Transport, true
				break
			}
		}
	}
	if !found {
		http.Error(w, "connector not found", http.StatusNotFound)
		return
	}
	if transport != "app" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "detail": "remote connector — verified at agent launch"})
		return
	}

	m := appManifestBySlug(name)
	if m == nil {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "detail": "unknown manifest"})
		return
	}

	// resolve the credential (audited) from the connector's auth mapping headers
	cred := map[string]any{}
	if headers, _, err := a.store.ConnectorAuth(r.Context(), id); err == nil {
		for k, tmpl := range headers {
			cred[k] = a.store.ResolveSecretsAudited(r.Context(), org, "", "", tmpl)
		}
	}
	tok, _ := cred["access_token"].(string)

	if m.Probe != nil {
		if tok == "" {
			writeJSON(w, http.StatusOK, map[string]any{"ok": false, "detail": "no credential — connect first"})
			return
		}
		ok, detail := connectors.Probe(m.BaseURL, *m.Probe, cred)
		writeJSON(w, http.StatusOK, map[string]any{"ok": ok, "detail": detail})
		return
	}
	// no probe recipe -> presence-only
	if tok != "" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "detail": "credential present (no probe to verify)"})
		return
	}
	if m.Auth.Kind == "none" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "detail": "no auth required"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": false, "detail": "no credential — connect first"})
}
