package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"aapcp/internal/auth"
)

// connectorSlugRe restricts an app connector's name: it is used worker-side to load a manifest
// file by path, so it must not allow traversal. Matches the loader's allowlist.
var connectorSlugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func (a *API) listConnectors(w http.ResponseWriter, r *http.Request) {
	servers, err := a.store.ListConnectors(r.Context(), auth.Scope(r.Context()))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, servers)
}

func (a *API) createConnector(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Name       string            `json:"name"`
		URL        string            `json:"url"`
		Transport  string            `json:"transport"`
		CatalogKey string            `json:"catalog_key"`
		Params     map[string]string `json:"params"`  // catalog param values (may be secret)
		Headers    map[string]string `json:"headers"` // custom raw headers (http/sse)
		Command    string            `json:"command"` // stdio: executable spawned in the worker pod
		Args       []string          `json:"args"`    // stdio: argv
		Env        map[string]string `json:"env"`     // stdio: env (values may be {{secret:...}})
	}
	if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	name, u2, transport := b.Name, b.URL, b.Transport
	headers, command, args, env := b.Headers, b.Command, b.Args, b.Env
	if strings.HasPrefix(b.CatalogKey, "app:") { // declarative app connector from the manifest catalog
		slug := strings.TrimPrefix(b.CatalogKey, "app:")
		m := appManifestBySlug(slug)
		if m == nil {
			http.Error(w, "unknown app connector", http.StatusBadRequest)
			return
		}
		name, transport = slug, "app"
		args = b.Args // enabled action names ([] = all)
		headers = map[string]string{}
		switch m.Auth.Kind { // build the auth mapping — resolved+audited at GetAgent like any header
		case "oauth2":
			headers["access_token"] = "{{oauth:" + m.Auth.Provider + "}}"
		case "secret":
			headers["access_token"] = "{{secret:byok:" + slug + "}}"
			// one-flow connect: if the user pasted the key, store it as the tenant secret the
			// header references (admin-gated below); else they can add it later on the Secrets page.
			if key := b.Params["api_key"]; key != "" {
				if !auth.AtLeast(auth.Role(r.Context()), "admin") {
					http.Error(w, "admin required to store a connector key", http.StatusForbidden)
					return
				}
				if _, err := a.store.CreateOrgSecret(r.Context(), auth.OrgID(r.Context()), "byok:"+slug, "byok", key); err != nil {
					http.Error(w, "store key: "+err.Error(), http.StatusInternalServerError)
					return
				}
			}
		}
	} else if b.CatalogKey != "" { // resolve a catalog integration into url/command + headers/env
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
		command = e.Command
		args = make([]string, len(e.Args))
		for i, v := range e.Args {
			args[i] = subst(v, b.Params)
		}
		env = map[string]string{}
		for k, v := range e.Env {
			env[k] = subst(v, b.Params)
		}
	}
	if transport == "" {
		transport = "http"
	}
	switch transport {
	case "http", "sse":
		if name == "" || u2 == "" {
			http.Error(w, "name and url required", http.StatusBadRequest)
			return
		}
		// only http(s) URLs; the worker additionally enforces the SSRF egress guard at connect time.
		if u, err := url.Parse(u2); err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			http.Error(w, "url must be http(s)", http.StatusBadRequest)
			return
		}
	case "stdio":
		if name == "" || command == "" {
			http.Error(w, "name and command required for stdio", http.StatusBadRequest)
			return
		}
		for k := range env { // block loader/interpreter-hijack env names (same rule as skills)
			if !safeEnvName(k) {
				http.Error(w, "unsafe env var name: "+k, http.StatusBadRequest)
				return
			}
		}
	case "app":
		// declarative app connector: name = manifest slug; `headers` carries the auth mapping
		// (e.g. {"access_token":"{{oauth:slack}}"}) resolved+audited at GetAgent like any header;
		// `args` = enabled action names ([] = all). The manifest lives in connectors/manifests,
		// bundled into the worker — nothing to run here, just persist the binding.
		// name is used by the worker to load a manifest file by path, so it MUST be a strict slug
		// (no path traversal) — mirrors the loader's allowlist.
		if !connectorSlugRe.MatchString(name) {
			http.Error(w, "app connector name must be a slug [a-z0-9_-]", http.StatusBadRequest)
			return
		}
	default:
		http.Error(w, "transport must be http, sse, stdio or app", http.StatusBadRequest)
		return
	}
	id, err := a.store.CreateConnector(r.Context(), auth.Scope(r.Context()), name, u2, transport, headers, env, command, args)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}
