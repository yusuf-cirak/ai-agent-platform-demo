package api

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"aapcp/internal/auth"
	"aapcp/internal/provider"
)

func envOr(k, d string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return d
}

type modelEntry struct {
	ID   string `json:"id"`   // full "provider/model" (sent to LiteLLM)
	Name string `json:"name"` // short display name
}
type modelGroup struct {
	Provider string       `json:"provider"`
	Label    string       `json:"label"`
	Icon     string       `json:"icon"`
	Models   []modelEntry `json:"models"`
}

// curatedModels seeds the dropdown per provider. LiteLLM's /v1/models does not expand the
// provider/* wildcards in the current build, so this gives a useful grouped list; routing still
// accepts ANY provider/model the tenant types/selects. Live /v1/models ids (when present) are
// merged on top. Keep reasonably current; a missing model can still be routed directly.
var curatedModels = map[string][]string{
	"openai":     {"gpt-4o-mini", "gpt-4o", "o3-mini"},
	"anthropic":  {"claude-haiku-4-5-20251001", "claude-sonnet-4-5", "claude-opus-4-1"},
	"gemini":     {"gemini-2.5-flash", "gemini-2.5-pro", "gemini-2.0-flash"},
	"groq":       {"llama-3.3-70b-versatile", "llama-3.1-8b-instant", "openai/gpt-oss-120b"},
	"openrouter": {"meta-llama/llama-3.3-70b-instruct:free", "deepseek/deepseek-chat"},
	"mistral":    {"mistral-small-latest", "mistral-large-latest"},
	"cerebras":   {"llama-3.3-70b", "llama3.1-8b"},
	"deepseek":   {"deepseek-chat", "deepseek-reasoner"},
}

// curatedIDs returns curated ids as full "provider/model" strings.
func curatedIDs() []string {
	var out []string
	for prov, models := range curatedModels {
		for _, m := range models {
			out = append(out, prov+"/"+m)
		}
	}
	return out
}

// providerMeta gives each provider a display label + icon; unknown providers fall back to the raw name.
var providerMeta = map[string]struct{ Label, Icon string }{
	"openai":     {"OpenAI", "🤖"},
	"anthropic":  {"Anthropic", "🧠"},
	"gemini":     {"Google Gemini", "✦"},
	"groq":       {"Groq", "⚡"},
	"openrouter": {"OpenRouter", "🛰"},
	"mistral":    {"Mistral", "🌬"},
	"cerebras":   {"Cerebras", "🧩"},
	"deepseek":   {"DeepSeek", "🐋"},
}

// groupModels groups full model ids by provider prefix, keeping only providers hasKey allows.
func groupModels(ids []string, hasKey func(prov string) bool) []modelGroup {
	byProv := map[string][]modelEntry{}
	for _, id := range ids {
		prov := provider.ProviderOf(id)
		if prov == "" || !hasKey(prov) {
			continue
		}
		name := id[strings.IndexByte(id, '/')+1:]
		byProv[prov] = append(byProv[prov], modelEntry{ID: id, Name: name})
	}
	out := make([]modelGroup, 0, len(byProv))
	for prov, models := range byProv {
		sort.Slice(models, func(i, j int) bool { return models[i].Name < models[j].Name })
		meta := providerMeta[prov]
		label := meta.Label
		if label == "" {
			label = prov
		}
		out = append(out, modelGroup{Provider: prov, Label: label, Icon: meta.Icon, Models: models})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Label < out[j].Label })
	return out
}

// --- LiteLLM /v1/models fetch + cache ---
var (
	catMu     sync.Mutex
	catIDs    []string
	catExpiry time.Time
)

func (a *API) litellmModelIDs(ctx context.Context) []string {
	catMu.Lock()
	defer catMu.Unlock()
	if time.Now().Before(catExpiry) && catIDs != nil {
		return catIDs
	}
	url := envOr("LITELLM_URL", "http://localhost:4000") + "/v1/models"
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	req.Header.Set("Authorization", "Bearer "+envOr("LITELLM_API_KEY", "sk-noauth"))
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return catIDs // serve stale on error
	}
	defer resp.Body.Close()
	var body struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if json.NewDecoder(resp.Body).Decode(&body) == nil {
		ids := make([]string, 0, len(body.Data))
		for _, m := range body.Data {
			ids = append(ids, m.ID)
		}
		catIDs = ids
		catExpiry = time.Now().Add(time.Hour)
	}
	return catIDs
}

// listModels serves GET /models: the LiteLLM catalog grouped by provider, filtered to the
// providers the tenant has a key for. Never carries a key value.
func (a *API) listModels(w http.ResponseWriter, r *http.Request) {
	org := auth.OrgID(r.Context())
	hasKey := func(prov string) bool {
		_, ok := a.store.OrgSecretValue(r.Context(), org, "byok:"+prov)
		return ok
	}
	// merge curated per-provider models with any live provider/model ids from LiteLLM, deduped
	seen := map[string]bool{}
	var ids []string
	for _, id := range append(curatedIDs(), a.litellmModelIDs(r.Context())...) {
		if !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	groups := groupModels(ids, hasKey)
	writeJSON(w, http.StatusOK, groups)
}
