package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"
)

// CatalogParam is a field the user fills when adding a catalog integration.
type CatalogParam struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Placeholder string `json:"placeholder"`
	Secret      bool   `json:"secret"`
}

// CatalogEntry is a ready-to-add MCP integration (remote http/sse or local stdio).
// URLTemplate / Headers / Args / Env values may contain {param} placeholders filled from
// the user's params.
type CatalogEntry struct {
	Key         string            `json:"key"`
	Name        string            `json:"name"`
	Icon        string            `json:"icon"`
	Transport   string            `json:"transport"`
	URLTemplate string            `json:"url"`
	Params      []CatalogParam    `json:"params"`
	Headers     map[string]string `json:"-"`                 // template; never sent to the client
	Command     string            `json:"command,omitempty"` // stdio: executable spawned in the worker pod
	Args        []string          `json:"-"`                 // stdio: argv template
	Env         map[string]string `json:"-"`                 // stdio: env template; never sent to the client
	Description string            `json:"description,omitempty"`
}

// connectorCatalog: curated MCP integrations — remote (http) + local stdio (uvx-runnable Python
// servers; the worker image ships uv).
var connectorCatalog = []CatalogEntry{
	{Key: "fetch", Name: "Fetch (web)", Icon: "🌐", Transport: "stdio",
		Description: "Official web-fetch MCP server (runs in the worker via uvx)",
		Command:     "uvx", Args: []string{"mcp-server-fetch"}},
	{Key: "git", Name: "Git (workspace)", Icon: "🌿", Transport: "stdio",
		Description: "Official git MCP server over the session workspace",
		Command:     "uvx", Args: []string{"mcp-server-git", "--repository", "/workspace"}},
	{Key: "time", Name: "Time", Icon: "🕐", Transport: "stdio",
		Description: "Official time/timezone MCP server",
		Command:     "uvx", Args: []string{"mcp-server-time"}},
	{Key: "github", Name: "GitHub", Icon: "🐙", Transport: "http",
		URLTemplate: "https://api.githubcopilot.com/mcp/",
		Params:      []CatalogParam{{Key: "token", Label: "GitHub token (PAT)", Placeholder: "ghp_…", Secret: true}},
		Headers:     map[string]string{"Authorization": "Bearer {token}"}},
	{Key: "gitlab", Name: "GitLab", Icon: "🦊", Transport: "http",
		URLTemplate: "{base}/api/v4/mcp",
		Params: []CatalogParam{
			{Key: "base", Label: "Instance URL", Placeholder: "https://gitlab.com"},
			{Key: "token", Label: "Access token", Placeholder: "glpat-…", Secret: true}},
		Headers: map[string]string{"Authorization": "Bearer {token}"}},
	{Key: "slack", Name: "Slack", Icon: "💬", Transport: "http",
		URLTemplate: "{url}",
		Params: []CatalogParam{
			{Key: "url", Label: "MCP endpoint", Placeholder: "https://…/mcp"},
			{Key: "token", Label: "Bot token", Placeholder: "xoxb-…", Secret: true}},
		Headers: map[string]string{"Authorization": "Bearer {token}"}},
	{Key: "notion", Name: "Notion", Icon: "📝", Transport: "http",
		URLTemplate: "https://mcp.notion.com/mcp",
		Params:      []CatalogParam{{Key: "token", Label: "Integration token", Placeholder: "secret_…", Secret: true}},
		Headers:     map[string]string{"Authorization": "Bearer {token}"}},
	{Key: "sentry", Name: "Sentry", Icon: "🛡️", Transport: "http",
		URLTemplate: "https://mcp.sentry.dev/mcp",
		Params:      []CatalogParam{{Key: "token", Label: "Auth token", Placeholder: "sntrys_…", Secret: true}},
		Headers:     map[string]string{"Authorization": "Bearer {token}"}},
}

func catalogEntry(key string) (CatalogEntry, bool) {
	for _, e := range connectorCatalog {
		if e.Key == key {
			return e, true
		}
	}
	if strings.HasPrefix(key, "reg:") { // a registry entry the client saw via ?source=registry
		registryMu.Lock()
		defer registryMu.Unlock()
		for _, e := range registryCache {
			if e.Key == key {
				return e, true
			}
		}
	}
	return CatalogEntry{}, false
}

func subst(tmpl string, params map[string]string) string {
	out := tmpl
	for k, v := range params {
		out = strings.ReplaceAll(out, "{"+k+"}", v)
	}
	return out
}

// GET /mcp/catalog[?source=registry] — the ready-to-add integrations (no secrets). The
// curated slice is always the "featured" head; ?source=registry appends hundreds of servers
// from the official MCP registry (fetched + cached), falling back to just the curated list
// when the registry is unreachable.
func (a *API) connectorCatalogHandler(w http.ResponseWriter, r *http.Request) {
	src := r.URL.Query().Get("source")
	var out []CatalogEntry
	if src == "" || src == "app" {
		out = append(out, appCatalogEntries()...) // first-party declarative app connectors
	}
	if src == "" || src == "remote" {
		out = append(out, connectorCatalog...)
	}
	if src == "registry" {
		out = append(out, registryCatalog(r.Context())...)
	}
	writeJSON(w, http.StatusOK, out)
}

var (
	registryMu     sync.Mutex
	registryCache  []CatalogEntry
	registryExpiry time.Time
)

// registryCatalog fetches the official MCP registry (cached 1h). Best-effort: any error
// returns an empty slice so the curated catalog still renders.
func registryCatalog(ctx context.Context) []CatalogEntry {
	registryMu.Lock()
	defer registryMu.Unlock()
	if time.Now().Before(registryExpiry) {
		return registryCache
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", "https://registry.modelcontextprotocol.io/v0/servers?limit=100", nil)
	resp, err := (&http.Client{Timeout: 8 * time.Second}).Do(req)
	if err != nil {
		return registryCache // stale-or-empty on failure
	}
	defer resp.Body.Close()
	type regServer struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Remotes     []struct {
			URL       string `json:"url"`
			Transport string `json:"transport_type"`
		} `json:"remotes"`
		Packages []struct {
			RuntimeHint string `json:"runtime_hint"`
			Identifier  string `json:"identifier"`
		} `json:"packages"`
	}
	var body struct {
		Servers []struct {
			Server regServer `json:"server"` // each item wraps the server under "server"
		} `json:"servers"`
	}
	if json.NewDecoder(resp.Body).Decode(&body) != nil {
		return registryCache
	}
	out := make([]CatalogEntry, 0, len(body.Servers))
	for _, item := range body.Servers {
		s := item.Server
		short := s.Name
		if i := strings.LastIndex(short, "/"); i >= 0 {
			short = short[i+1:]
		}
		e := CatalogEntry{Key: "reg:" + s.Name, Name: short, Icon: "🧩", Description: s.Description}
		switch {
		case len(s.Remotes) > 0: // remote server — ready to add, no local runtime
			e.Transport, e.URLTemplate = "http", s.Remotes[0].URL
			if s.Remotes[0].Transport == "sse" {
				e.Transport = "sse"
			}
		case len(s.Packages) > 0 && (s.Packages[0].RuntimeHint == "uvx" || strings.Contains(s.Packages[0].RuntimeHint, "uv")):
			e.Transport, e.Command, e.Args = "stdio", "uvx", []string{s.Packages[0].Identifier}
		default:
			continue // npx/node or unknown runtime — not runnable in our uv-only image
		}
		out = append(out, e)
	}
	registryCache, registryExpiry = out, time.Now().Add(time.Hour)
	return out
}
