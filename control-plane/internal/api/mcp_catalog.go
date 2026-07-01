package api

import (
	"net/http"
	"strings"
)

// CatalogParam is a field the user fills when adding a catalog integration.
type CatalogParam struct {
	Key         string `json:"key"`
	Label       string `json:"label"`
	Placeholder string `json:"placeholder"`
	Secret      bool   `json:"secret"`
}

// CatalogEntry is a ready-to-add remote MCP integration. URLTemplate + Headers values may
// contain {param} placeholders filled from the user's params.
type CatalogEntry struct {
	Key         string            `json:"key"`
	Name        string            `json:"name"`
	Icon        string            `json:"icon"`
	Transport   string            `json:"transport"`
	URLTemplate string            `json:"url"`
	Params      []CatalogParam    `json:"params"`
	Headers     map[string]string `json:"-"` // template; never sent to the client
}

// mcpCatalog: curated REMOTE (http) MCP integrations. stdio/local ones come in a later phase.
var mcpCatalog = []CatalogEntry{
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
	for _, e := range mcpCatalog {
		if e.Key == key {
			return e, true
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

// GET /mcp/catalog — the ready-to-add integrations (no secrets).
func (a *API) mcpCatalogHandler(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, mcpCatalog)
}
