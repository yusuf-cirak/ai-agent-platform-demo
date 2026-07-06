// Package provider resolves a model id to the credential the worker must present:
// the model, and (for BYOK free providers) the workspace's own provider key.
package provider

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// ErrMissingKey means a BYOK model was selected but the workspace has no key for it.
// Callers fail closed (never fall back to a platform key — that would pool the free tier).
var ErrMissingKey = errors.New("missing provider key")

// ModelCredential travels CP -> worker as one unit (see proto ModelCredential).
type ModelCredential struct {
	Model   string `json:"model"`
	APIKey  string `json:"api_key"`
	APIBase string `json:"api_base"`
}

// SecretGetter reads a workspace secret value; ok=false when absent. Matches
// store.GetSecretValue(ctx, scope, name) so the API can pass it directly.
type SecretGetter func(ctx context.Context, scope, name string) (string, bool)

// platformProviders route with LiteLLM's own env key (no tenant BYOK required). Empty by
// default: every prefixed provider is BYOK. Add a provider here to share the platform env key.
var platformProviders = map[string]bool{}

// keylessBase maps a keyless model id -> its api_base override.
var keylessBase = map[string]string{
	"pollinations": "https://text.pollinations.ai/openai",
}

// providerOf returns the provider prefix of a model id ("gemini/gemini-2.5-flash" -> "gemini"),
// or "" for a bare alias with no slash ("auto", "cheap", "guardrail-judge").
func providerOf(model string) string {
	if i := strings.IndexByte(model, '/'); i > 0 {
		return model[:i]
	}
	return ""
}

// ProviderOf is the exported prefix helper (used by the catalog + agent validation).
func ProviderOf(model string) string { return providerOf(model) }

// Resolve builds the credential for a model. Rules:
//   - keyless model (pollinations) -> api_base only.
//   - bare alias (no "/") or a platformProviders prefix -> no key (LiteLLM env key is used).
//   - any other "provider/model" -> require the tenant's secret byok:<provider>, else fail closed.
func Resolve(ctx context.Context, model, orgID string, get SecretGetter) (ModelCredential, error) {
	cred := ModelCredential{Model: model}
	if base, ok := keylessBase[model]; ok {
		cred.APIBase = base
		return cred, nil
	}
	prov := providerOf(model)
	if prov == "" || platformProviders[prov] {
		return cred, nil // platform-routed, no BYOK lookup
	}
	key, ok := get(ctx, orgID, "byok:"+prov)
	if !ok || key == "" {
		return ModelCredential{}, fmt.Errorf("%w: %s", ErrMissingKey, prov)
	}
	cred.APIKey = key
	return cred, nil
}

// IsByok reports whether a model needs a tenant key (a provider prefix that isn't platform/keyless).
func IsByok(model string) bool {
	if _, ok := keylessBase[model]; ok {
		return false
	}
	p := providerOf(model)
	return p != "" && !platformProviders[p]
}

// Catalog is the ordered list of providers surfaced on the AI Providers page. Each stores its
// key as the encrypted secret byok:<Name>. Ping is a cheap known model used only to verify a
// freshly-entered key actually works (testProvider).
var Catalog = []struct{ Name, Label, SignupURL, Ping string }{
	{"openai", "OpenAI", "https://platform.openai.com/api-keys", "openai/gpt-4o-mini"},
	{"anthropic", "Anthropic", "https://console.anthropic.com/settings/keys", "anthropic/claude-haiku-4-5-20251001"},
	{"gemini", "Google AI Studio", "https://aistudio.google.com/apikey", "gemini/gemini-2.5-flash"},
	{"groq", "Groq", "https://console.groq.com/keys", "groq/llama-3.1-8b-instant"},
	{"openrouter", "OpenRouter", "https://openrouter.ai/keys", "openrouter/meta-llama/llama-3.3-70b-instruct:free"},
	{"mistral", "Mistral", "https://console.mistral.ai/api-keys", "mistral/mistral-small-latest"},
	{"cerebras", "Cerebras", "https://cloud.cerebras.ai", "cerebras/llama-3.3-70b"},
	{"deepseek", "DeepSeek", "https://platform.deepseek.com/api_keys", "deepseek/deepseek-chat"},
}
