// Package provider resolves a model id to the credential the worker must present:
// the model, and (for BYOK free providers) the workspace's own provider key.
package provider

import (
	"context"
	"errors"
	"fmt"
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

// byokProvider maps a BYOK model id -> the provider whose key it needs (secret byok:<provider>).
var byokProvider = map[string]string{
	"groq-byok":   "groq",
	"gemini-byok": "gemini",
	"cerebras":    "cerebras",
	"mistral":     "mistral",
	"openrouter":  "openrouter",
}

// keylessBase maps a keyless model id -> its api_base override.
var keylessBase = map[string]string{
	"pollinations": "https://text.pollinations.ai/openai",
}

// Resolve builds the credential for a session's model. Platform-default models carry no
// key (LiteLLM uses the config key). Keyless models carry only an api_base. BYOK models
// require the workspace key or fail closed.
func Resolve(ctx context.Context, model, scope string, get SecretGetter) (ModelCredential, error) {
	cred := ModelCredential{Model: model}
	if base, ok := keylessBase[model]; ok {
		cred.APIBase = base
		return cred, nil
	}
	prov, isByok := byokProvider[model]
	if !isByok {
		return cred, nil // platform-default (or empty) -> no BYOK lookup
	}
	key, ok := get(ctx, scope, "byok:"+prov)
	if !ok || key == "" {
		return ModelCredential{}, fmt.Errorf("%w: %s", ErrMissingKey, prov)
	}
	cred.APIKey = key
	return cred, nil
}

// IsByok reports whether a model id requires a workspace BYOK key.
func IsByok(model string) bool { _, ok := byokProvider[model]; return ok }

// Catalog is the ordered list of BYOK providers surfaced on the AI Providers page.
var Catalog = []struct{ Name, Label, SignupURL, ModelID string }{
	{"groq", "Groq", "https://console.groq.com/keys", "groq-byok"},
	{"gemini", "Google AI Studio", "https://aistudio.google.com/apikey", "gemini-byok"},
	{"cerebras", "Cerebras", "https://cloud.cerebras.ai", "cerebras"},
	{"mistral", "Mistral", "https://console.mistral.ai/api-keys", "mistral"},
	{"openrouter", "OpenRouter", "https://openrouter.ai/keys", "openrouter"},
}
