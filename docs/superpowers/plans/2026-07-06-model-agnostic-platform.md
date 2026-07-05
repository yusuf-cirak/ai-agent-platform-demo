# Model-Agnostic Platform Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let any model available through LiteLLM drive any platform operation, chosen by `(tenant API key + model name)`, with no per-model config edits.

**Architecture:** LiteLLM gets `provider/*` wildcard entries + `configurable_clientside_auth_params` so a per-request tenant key routes any model. The control-plane moves BYOK keys to org(tenant) scope, resolves the provider from the `provider/model` prefix, serves a cached `/v1/models` catalog for a grouped UI dropdown, drops the hardcoded `allowedModels` whitelist, adds a tenant `ops_model` for planner/grader/eval, and reads real `response_cost`. Keys stay encrypted secrets, never returned or logged.

**Tech Stack:** Go (control-plane, module `aapcp`), LiteLLM proxy (config.yaml), Python worker, Postgres, vanilla JS UI. Spec: `docs/superpowers/specs/2026-07-06-model-agnostic-platform-design.md`.

---

## File structure

- `litellm/config.yaml` — provider wildcards, `check_provider_endpoint`, clientside auth.
- `control-plane/internal/provider/provider.go` — `Resolve` parses the `provider/model` prefix, org-scoped, generic provider. (+ test)
- `control-plane/internal/api/providers.go` — org-scope secrets; `provider.Catalog` covers all providers.
- `control-plane/internal/api/catalog.go` (NEW) — fetch/cache/group LiteLLM `/v1/models`; `GET /models`. (+ test)
- `control-plane/internal/api/agents.go` — drop `allowedModels`; validate via provider-has-key.
- `control-plane/internal/store/governance.go` + `schema_aaop.sql` — `ops_model` column + Settings field.
- `control-plane/internal/api/opsmodel.go` (NEW) — `tenantOpsModel(orgID)` helper. (+ test)
- `control-plane/internal/api/works.go`, `internal/runtimesvc/server.go`, `internal/api/evals.go`, `internal/api/report.go` — use `tenantOpsModel`.
- `control-plane/internal/store/credit.go` — sum `response_cost` from usage, fall back to `TokenCostUSD`. (+ test)
- `worker/worker/llm.py`, `worker/worker/loop.py` — capture LiteLLM `response_cost` into the emitted usage.
- `control-plane/web/agents.html` — grouped/iconned model dropdown from `GET /models`.

---

## Task 1: LiteLLM config — provider wildcards + clientside auth

**Files:** Modify `litellm/config.yaml`

- [ ] **Step 1: Add provider wildcard entries** to `model_list` (keep the existing named entries + `guardrail-judge` + embeddings for now — the wildcards are additive; the explicit named ones still resolve). Add near the top of `model_list`:

```yaml
  # --- provider wildcards: any `provider/model-id` routes here; a per-request api_key
  #     (extra_body) overrides the env enumeration key. Adding a MODEL needs no config edit;
  #     a brand-new PROVIDER needs one line here.
  - model_name: "openai/*"
    litellm_params: { model: "openai/*", api_key: os.environ/OPENAI_API_KEY, configurable_clientside_auth_params: ["api_key", "api_base"] }
  - model_name: "anthropic/*"
    litellm_params: { model: "anthropic/*", api_key: os.environ/ANTHROPIC_API_KEY, configurable_clientside_auth_params: ["api_key", "api_base"] }
  - model_name: "gemini/*"
    litellm_params: { model: "gemini/*", api_key: os.environ/GEMINI_API_KEY, configurable_clientside_auth_params: ["api_key", "api_base"] }
  - model_name: "groq/*"
    litellm_params: { model: "groq/*", api_key: os.environ/GROQ_API_KEY, configurable_clientside_auth_params: ["api_key", "api_base"] }
  - model_name: "openrouter/*"
    litellm_params: { model: "openrouter/*", api_key: os.environ/OPENROUTER_API_KEY, configurable_clientside_auth_params: ["api_key", "api_base"] }
  - model_name: "mistral/*"
    litellm_params: { model: "mistral/*", api_key: os.environ/MISTRAL_API_KEY, configurable_clientside_auth_params: ["api_key", "api_base"] }
  - model_name: "cerebras/*"
    litellm_params: { model: "cerebras/*", api_key: os.environ/CEREBRAS_API_KEY, configurable_clientside_auth_params: ["api_key", "api_base"] }
  - model_name: "deepseek/*"
    litellm_params: { model: "deepseek/*", api_key: os.environ/DEEPSEEK_API_KEY, configurable_clientside_auth_params: ["api_key", "api_base"] }
```

- [ ] **Step 2: Enable provider-endpoint model discovery** — in `litellm_settings` (exists near the bottom):

```yaml
litellm_settings:
  drop_params: true
  request_timeout: 60
  num_retries: 2
  check_provider_endpoint: true   # so GET /v1/models enumerates each keyed provider's live catalog
```

- [ ] **Step 3: Add the new provider keys to docker-compose passthrough** — `litellm/docker-compose.yml` `environment:` (mirror the existing `OPENROUTER_API_KEY` line):

```yaml
      OPENAI_API_KEY: ${OPENAI_API_KEY:-}
      ANTHROPIC_API_KEY: ${ANTHROPIC_API_KEY:-}
      MISTRAL_API_KEY: ${MISTRAL_API_KEY:-}
      CEREBRAS_API_KEY: ${CEREBRAS_API_KEY:-}
      DEEPSEEK_API_KEY: ${DEEPSEEK_API_KEY:-}
```

- [ ] **Step 4: Validate YAML + restart + confirm enumeration**

Run: `cd litellm && docker compose up -d --force-recreate && sleep 14 && curl -s http://localhost:4000/v1/models -H "Authorization: Bearer sk-noauth" | py -c "import sys,json; d=json.load(sys.stdin); print('models:', len(d.get('data',[])))"`
Expected: `models:` a number > 0 (the live catalog for keyed providers). If 0, `check_provider_endpoint` didn't take — verify the flag + that at least GEMINI_API_KEY is set in litellm/.env.

- [ ] **Step 5: Commit**

```bash
git add litellm/config.yaml litellm/docker-compose.yml
git commit -m "feat(litellm): provider/* wildcards + clientside api_key + check_provider_endpoint"
```

---

## Task 2: `provider.Resolve` — prefix-parse, generic provider, org-scoped

**Files:** Modify `control-plane/internal/provider/provider.go`; Test `control-plane/internal/provider/provider_test.go`

**Context:** models are now full ids `provider/model` (e.g. `gemini/gemini-2.5-flash`). The provider is the prefix before the first `/`. Look up the tenant key as secret `byok:<provider>`. Keyless providers (pollinations) keep their api_base. A model with NO `/` (a bare alias like `auto`/`cheap`/`guardrail-judge`) is a platform model → no key. The `scope` param is now the ORG id (caller passes `auth.OrgID`).

- [ ] **Step 1: Write the failing test**

```go
// control-plane/internal/provider/provider_test.go
package provider

import (
	"context"
	"errors"
	"testing"
)

func getter(keys map[string]string) SecretGetter {
	return func(_ context.Context, scope, name string) (string, bool) {
		v, ok := keys[scope+"|"+name]
		return v, ok
	}
}

func TestResolve(t *testing.T) {
	ctx := context.Background()
	keys := map[string]string{"org1|byok:gemini": "gkey", "org1|byok:deepseek": "dkey"}
	g := getter(keys)

	// BYOK provider with a tenant key
	c, err := Resolve(ctx, "gemini/gemini-2.5-flash", "org1", g)
	if err != nil || c.APIKey != "gkey" || c.Model != "gemini/gemini-2.5-flash" {
		t.Fatalf("gemini resolve: %+v err=%v", c, err)
	}
	// a brand-new provider not in any hardcoded map — works purely from the prefix
	c, err = Resolve(ctx, "deepseek/deepseek-chat", "org1", g)
	if err != nil || c.APIKey != "dkey" {
		t.Fatalf("deepseek resolve: %+v err=%v", c, err)
	}
	// provider with no tenant key -> fail closed
	if _, err := Resolve(ctx, "mistral/mistral-small", "org1", g); !errors.Is(err, ErrMissingKey) {
		t.Fatalf("missing key should fail closed, got %v", err)
	}
	// keyless provider keeps api_base, no key
	c, _ = Resolve(ctx, "pollinations", "org1", g)
	if c.APIBase == "" || c.APIKey != "" {
		t.Fatalf("keyless: %+v", c)
	}
	// bare platform alias (no slash) -> no key, no error
	c, err = Resolve(ctx, "auto", "org1", g)
	if err != nil || c.APIKey != "" {
		t.Fatalf("alias: %+v err=%v", c, err)
	}
	// cross-tenant: org2 has no gemini key -> fail closed (never borrows org1's)
	if _, err := Resolve(ctx, "gemini/x", "org2", g); !errors.Is(err, ErrMissingKey) {
		t.Fatalf("cross-tenant should fail closed, got %v", err)
	}
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `cd control-plane && go test ./internal/provider/`
Expected: FAIL (current `Resolve` keys off the whole model id via `byokProvider`, so `gemini/gemini-2.5-flash` isn't recognized).

- [ ] **Step 3: Rewrite the resolution core**

Replace the `byokProvider` map + `Resolve` + `IsByok` in `provider.go` with prefix parsing (keep `keylessBase`, `ModelCredential`, `SecretGetter`, `ErrMissingKey`, `Catalog`):

```go
import "strings"   // add to imports

// platformProviders route with LiteLLM's own env key (no tenant BYOK required). Everything
// else that has a provider prefix requires a tenant key (secret byok:<provider>).
var platformProviders = map[string]bool{} // empty by default: all prefixed providers are BYOK.
// (If you later want a provider to use the platform env key for all tenants, add it here.)

// providerOf returns the provider prefix of a model id ("gemini/gemini-2.5-flash" -> "gemini"),
// or "" for a bare alias with no slash ("auto", "cheap", "guardrail-judge").
func providerOf(model string) string {
	if i := strings.IndexByte(model, '/'); i > 0 {
		return model[:i]
	}
	return ""
}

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

// ProviderOf is the exported prefix helper (used by the catalog + agent validation).
func ProviderOf(model string) string { return providerOf(model) }

// IsByok reports whether a model needs a tenant key (has a provider prefix that isn't platform/keyless).
func IsByok(model string) bool {
	if _, ok := keylessBase[model]; ok {
		return false
	}
	p := providerOf(model)
	return p != "" && !platformProviders[p]
}
```

Also replace the fixed `Catalog` with the full provider set (the AI Providers page lists these; each stores `byok:<name>`):
```go
var Catalog = []struct{ Name, Label, SignupURL string }{
	{"openai", "OpenAI", "https://platform.openai.com/api-keys"},
	{"anthropic", "Anthropic", "https://console.anthropic.com/settings/keys"},
	{"gemini", "Google AI Studio", "https://aistudio.google.com/apikey"},
	{"groq", "Groq", "https://console.groq.com/keys"},
	{"openrouter", "OpenRouter", "https://openrouter.ai/keys"},
	{"mistral", "Mistral", "https://console.mistral.ai/api-keys"},
	{"cerebras", "Cerebras", "https://cloud.cerebras.ai"},
	{"deepseek", "DeepSeek", "https://platform.deepseek.com/api_keys"},
}
```

> If any other file references the removed `Catalog` field `ModelID` or `byokProvider`/`IsByok(modelID)`
> with an old BYOK id, update it to the prefix form. Grep: `rg 'ModelID|byokProvider|groq-byok|gemini-byok' control-plane` and fix call sites (providers.go Task 3, agents.go Task 5).

- [ ] **Step 4: Run to verify it passes**

Run: `cd control-plane && go test ./internal/provider/ -v`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add control-plane/internal/provider/
git commit -m "feat(provider): resolve BYOK key from the provider/model prefix, org-scoped, any provider"
```

---

## Task 3: providers.go + resolveModelCred → org(tenant) scope

**Files:** Modify `control-plane/internal/api/providers.go`, `control-plane/internal/api/api.go`

**Context:** BYOK secrets move from `auth.Scope` (workspace) to `auth.OrgID` (tenant). The list/save/delete/test handlers + the `resolveModelCred` call site all switch scope. Keys are still stored via the encrypted secret store; the list handler returns presence only (never the value).

- [ ] **Step 1: (no unit test)** — this task is a mechanical scope swap (`auth.Scope` → `auth.OrgID`) across the provider handlers + the resolveModelCred call site. There is no pure function to unit-test; correctness is verified by the grep in Step 4 (no workspace-scoped `byok:` secret remains) + the live e2e in Task 9 (a tenant's key resolves for any of its workspaces). Proceed to Step 2.

- [ ] **Step 2: Switch the scope in every provider handler**

In `providers.go`, replace each `auth.Scope(r.Context())` used for a `byok:` secret with `auth.OrgID(r.Context())`:
- `listProviders` (~line 41): `scope := auth.OrgID(r.Context())`
- `saveProvider` (~line 70): `a.store.CreateSecret(r.Context(), auth.OrgID(r.Context()), "byok:"+name, "byok", b.Key)`
- `deleteProvider` (~line 87): `a.store.DeleteSecretByName(r.Context(), auth.OrgID(r.Context()), "byok:"+name)`
- `testProvider` (~line 94): read at `auth.OrgID(r.Context())`.

Iterate `provider.Catalog` by `.Name`/`.Label`/`.SignupURL` (the `.ModelID` field is gone — see Task 2). Confirm `listProviders` returns only `{name,label,signup_url,configured:bool}` — never `b.Key`.

- [ ] **Step 3: Switch the resolveModelCred call site** — in `api.go` `createSession` (the call at ~line 366): `cred, err := a.resolveModelCred(ctx, model, auth.OrgID(ctx))` (was `auth.Scope(ctx)`). If `resolveModelCred` internally passes the scope to `provider.Resolve`, its signature already takes a scope string — just pass org. Grep for other `resolveModelCred(` / `provider.Resolve(` call sites and switch them to `auth.OrgID`.

- [ ] **Step 4: Verify**

Run: `cd control-plane && go build ./... && rg -n 'auth.Scope\(.*\).*byok|byok.*auth.Scope' control-plane/internal/api/providers.go`
Expected: build OK; the grep returns NOTHING (no workspace-scoped byok secret left).
Run: `rg -n 'provider.Resolve\(|resolveModelCred\(' control-plane/internal` — confirm every call passes an org id (auth.OrgID), not auth.Scope.

- [ ] **Step 5: Commit**

```bash
git add control-plane/internal/api/providers.go control-plane/internal/api/api.go control-plane/internal/api/providers_scope_test.go
git commit -m "feat(providers): tenant(org)-scoped BYOK keys (was per-workspace)"
```

---

## Task 4: model catalog — `GET /models` (fetch + cache + group + filter)

**Files:** Create `control-plane/internal/api/catalog.go`, `control-plane/internal/api/catalog_test.go`; Modify the route table in `api.go`

**Context:** fetch LiteLLM `/v1/models` (returns `{"data":[{"id":"gemini/gemini-2.5-flash"},...]}`), cache ~1h, group by provider prefix, attach a display name (strip the `provider/`) + a provider icon, and include a group only if the tenant has a key for that provider (a `byok:<provider>` secret OR the provider is in `platformProviders`). Never returns a key.

- [ ] **Step 1: Write the failing test**

```go
// control-plane/internal/api/catalog_test.go
package api

import "testing"

func TestGroupModels(t *testing.T) {
	ids := []string{"gemini/gemini-2.5-flash", "gemini/gemini-2.0-flash", "groq/llama-3.3-70b", "deepseek/deepseek-chat"}
	hasKey := func(prov string) bool { return prov == "gemini" || prov == "groq" } // tenant lacks deepseek
	groups := groupModels(ids, hasKey)
	if len(groups) != 2 {
		t.Fatalf("want 2 keyed groups (gemini, groq), got %d: %+v", len(groups), groups)
	}
	var gem *modelGroup
	for i := range groups {
		if groups[i].Provider == "gemini" {
			gem = &groups[i]
		}
	}
	if gem == nil || len(gem.Models) != 2 || gem.Models[0].ID != "gemini/gemini-2.5-flash" || gem.Models[0].Name != "gemini-2.5-flash" {
		t.Fatalf("gemini group wrong: %+v", gem)
	}
	if gem.Icon == "" || gem.Label == "" {
		t.Fatalf("group needs icon+label: %+v", gem)
	}
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `cd control-plane && go test ./internal/api/ -run TestGroupModels`
Expected: FAIL (undefined `groupModels`/`modelGroup`).

- [ ] **Step 3: Implement `catalog.go`**

```go
package api

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"aapcp/internal/auth"
	"aapcp/internal/provider"
)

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

// provider display metadata (label + icon). Falls back to the raw provider name.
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

// GET /models -> grouped catalog for the tenant (only providers it has a key for).
func (a *API) listModels(w http.ResponseWriter, r *http.Request) {
	org := auth.OrgID(r.Context())
	hasKey := func(prov string) bool {
		if _, ok := a.store.GetSecretValue(r.Context(), org, "byok:"+prov); ok {
			return true
		}
		return false // (extend here if you add platformProviders that need no tenant key)
	}
	groups := groupModels(a.litellmModelIDs(r.Context()), hasKey)
	writeJSON(w, http.StatusOK, groups)
}
```

> `envOr` already exists in the api package (used by works.go/server.go). If not in scope, use `os.Getenv` with the same defaults.

- [ ] **Step 4: Register the route** in `api.go` (near the other `mux.HandleFunc`):
```go
	mux.HandleFunc("GET /models", a.listModels)
```

- [ ] **Step 5: Run + build**

Run: `cd control-plane && go test ./internal/api/ -run TestGroupModels -v && go build ./...`
Expected: PASS + build OK.

- [ ] **Step 6: Commit**

```bash
git add control-plane/internal/api/catalog.go control-plane/internal/api/catalog_test.go control-plane/internal/api/api.go
git commit -m "feat(api): GET /models — cached LiteLLM catalog grouped by provider, tenant-key filtered"
```

---

## Task 5: drop the `allowedModels` whitelist — validate via provider key

**Files:** Modify `control-plane/internal/api/agents.go`; Test `control-plane/internal/api/agents_model_test.go`

**Context:** agent create/update currently rejects any `Model` not in the hand-maintained `allowedModels` map (agents.go ~59-63). Replace with: accept a bare alias (auto/cheap/fast/smart/local) OR a `provider/model` whose provider the tenant has a key for. Reject an unknown/keyless provider with a clear error.

- [ ] **Step 1: Write the failing test**

```go
// control-plane/internal/api/agents_model_test.go
package api

import "testing"

func TestValidAgentModel(t *testing.T) {
	hasKey := func(prov string) bool { return prov == "gemini" }
	// alias always ok
	if !validAgentModel("cheap", hasKey) {
		t.Fatal("alias cheap should be valid")
	}
	// provider with a key ok
	if !validAgentModel("gemini/gemini-2.5-flash", hasKey) {
		t.Fatal("gemini model should be valid (tenant has key)")
	}
	// provider without a key rejected
	if validAgentModel("deepseek/deepseek-chat", hasKey) {
		t.Fatal("deepseek should be rejected (no tenant key)")
	}
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `cd control-plane && go test ./internal/api/ -run TestValidAgentModel`
Expected: FAIL (undefined `validAgentModel`).

- [ ] **Step 3: Replace `allowedModels` with `validAgentModel`**

In `agents.go`, delete the `allowedModels` map + its lookup, add:
```go
// aliasModels are bare (no-provider) ids that always route via LiteLLM config.
var aliasModels = map[string]bool{"auto": true, "cheap": true, "fast": true, "smart": true, "local": true, "pollinations": true, "": true}

// validAgentModel accepts an alias, or a provider/model whose provider the tenant has a key for.
func validAgentModel(model string, hasKey func(prov string) bool) bool {
	if aliasModels[model] {
		return true
	}
	prov := provider.ProviderOf(model)
	return prov != "" && hasKey(prov)
}
```
At the create/update handlers, replace the old whitelist check with:
```go
	hasKey := func(prov string) bool {
		_, ok := a.store.GetSecretValue(r.Context(), auth.OrgID(r.Context()), "byok:"+prov)
		return ok
	}
	if !validAgentModel(body.Model, hasKey) {
		http.Error(w, "unknown model or no API key for its provider — add the key on the Providers page", http.StatusBadRequest)
		return
	}
```
Add `"aapcp/internal/provider"` to imports if not present.

- [ ] **Step 4: Run + build**

Run: `cd control-plane && go test ./internal/api/ -run TestValidAgentModel -v && go build ./...`
Expected: PASS + build OK.

- [ ] **Step 5: Commit**

```bash
git add control-plane/internal/api/agents.go control-plane/internal/api/agents_model_test.go
git commit -m "feat(agents): validate model via tenant provider-key, drop the hardcoded allowedModels whitelist"
```

---

## Task 6: tenant `ops_model` — schema + helper + wire planner/grader/eval

**Files:** Modify `control-plane/internal/store/schema_aaop.sql`, `control-plane/internal/store/governance.go`, `control-plane/internal/api/governance.go`; Create `control-plane/internal/api/opsmodel.go` (+ test); Modify `control-plane/internal/api/works.go`, `control-plane/internal/runtimesvc/server.go`, `control-plane/internal/api/evals.go`, `control-plane/internal/api/report.go`

**Context:** planner/grader/eval hardcode `PLANNER_MODEL`→`auto` / `LLM_MODEL`→`claude`. Replace with a per-org `ops_model` setting; when unset, fall back to env `OPS_MODEL_DEFAULT` (default `auto`) with the platform key. The helper also resolves the tenant key for the chosen model's provider.

- [ ] **Step 1: Add the schema column** — append to `schema_aaop.sql` near the other `org_settings` ALTERs:
```sql
ALTER TABLE org_settings ADD COLUMN IF NOT EXISTS ops_model TEXT NOT NULL DEFAULT '';  -- tenant default model for planner/grader/eval (empty = platform default)
```

- [ ] **Step 2: Thread `ops_model` through Settings** — in `store/governance.go`:
  - Add `OpsModel string` to the `Settings` struct.
  - `GetSettings`: add `ops_model` to the SELECT + scan into `OpsModel`.
  - `SetSettings`: add an `opsModel string` param, include `ops_model` in the INSERT/UPDATE column list + `$N`.
  - Update the `SetSettings` call site in `api/governance.go` (`setGovernance`) to pass `b.OpsModel` (add `OpsModel` to the request struct + read it from the body).

- [ ] **Step 3: Write the failing helper test**

```go
// control-plane/internal/provider/ops_test.go
package provider

import "testing"

func TestOpsModel(t *testing.T) {
	// empty tenant setting -> env default (auto), no tenant key required
	m, cred := OpsModel("", "auto", func(string) (string, bool) { return "", false })
	if m != "auto" || cred.APIKey != "" {
		t.Fatalf("empty ops_model should default to auto/no-key, got %q %+v", m, cred)
	}
	// tenant ops_model with a key
	m, cred = OpsModel("gemini/gemini-2.5-flash", "auto", func(name string) (string, bool) {
		if name == "byok:gemini" {
			return "gkey", true
		}
		return "", false
	})
	if m != "gemini/gemini-2.5-flash" || cred.APIKey != "gkey" {
		t.Fatalf("tenant ops_model resolve: %q %+v", m, cred)
	}
}
```

- [ ] **Step 4: Implement `opsmodel.go`**

```go
package api

import (
	"context"
	"os"

	"aapcp/internal/provider"
)

// tenantOpsModel loads the org's ops_model setting and resolves its credential via the pure
// helper provider.OpsModel (see Step 5 — the same helper the gRPC grader uses, so the logic
// lives in one place).
func (a *API) tenantOpsModel(ctx context.Context, orgID string) (string, provider.ModelCredential) {
	s, _ := a.store.GetSettings(ctx, orgID)
	return provider.OpsModel(s.OpsModel, envOr("OPS_MODEL_DEFAULT", "auto"), func(name string) (string, bool) {
		return a.store.GetSecretValue(ctx, orgID, name)
	})
}
```

The pure `provider.OpsModel` function (defined in Step 5) is what the test in Step 3 targets — put that test at `control-plane/internal/provider/ops_test.go` (testing `provider.OpsModel` directly), not in the api package.

- [ ] **Step 5: Wire the call sites**

- `works.go` (~183) planner: replace `model := os.Getenv("PLANNER_MODEL")` + `"auto"` default with:
  ```go
  model, opsCred := a.tenantOpsModel(ctx, auth.OrgID(ctx))
  ```
  and pass `opsCred.APIKey`/`opsCred.APIBase` to the planner LLM client (the client is `planner.NewLiteLLMChat(url, key, model)` — pass `opsCred.APIKey` when non-empty, else the existing `LITELLM_API_KEY`). If the planner client can't take a per-call key, set the request's `extra_body{api_key}` where it builds the call (mirror the worker's `cred_extra_body`).
- `runtimesvc/server.go` (~33) `GradeOutcome`: this is gRPC (no `auth` ctx) — a DIFFERENT struct than `*API`, so it can't call `a.tenantOpsModel`. To avoid duplicating the logic, put the PURE resolver in the `provider` package instead of `api`:
  ```go
  // provider/ops.go
  // OpsModel picks the ops model + credential. opsModel empty -> envDefault. getSecret reads a tenant secret.
  func OpsModel(opsModel, envDefault string, getSecret func(name string) (string, bool)) (string, ModelCredential) {
      m := opsModel
      if m == "" { m = envDefault }
      cred := ModelCredential{Model: m}
      if prov := ProviderOf(m); prov != "" {
          if key, ok := getSecret("byok:" + prov); ok && key != "" { cred.APIKey = key }
      }
      return m, cred
  }
  ```
  Then `resolveOps` (Task 6 Step 4) and the api `tenantOpsModel` both delegate to `provider.OpsModel(...)`, and `GradeOutcome` does: resolve org from the worker token (server.go already does this via `AgentForWorkerToken`/its org lookup — reuse it), then `model, cred := provider.OpsModel(s.store.GetSettings(ctx, org).OpsModel, envOr("OPS_MODEL_DEFAULT","auto"), func(n string)(string,bool){ return s.store.GetSecretValue(ctx, org, n) })`, replacing `os.Getenv("LLM_MODEL")`/`"claude"`. Update the `opsmodel_test.go` in Step 3 to test `provider.OpsModel` (move it to `provider/ops_test.go`) — the pure function lives in provider now.
- `evals.go` (~115) + `report.go` (~80) eval judge: replace `getenv("LLM_MODEL","claude")` with the org's ops model via `a.tenantOpsModel(ctx, auth.OrgID(ctx))`.

- [ ] **Step 6: Run + build + grep-assert no hardcoded model literals remain**

Run: `cd control-plane && go test ./internal/provider/ ./internal/api/ -run 'TestOpsModel|TestResolve' -v && go build ./...`
Expected: PASS + build OK.
Run: `rg -n '"claude"|"auto"|PLANNER_MODEL|LLM_MODEL' control-plane/internal/api/works.go control-plane/internal/runtimesvc/server.go control-plane/internal/api/evals.go control-plane/internal/api/report.go`
Expected: no hardcoded model default remains as the OPS model source (the only matches should be inside `resolveOps`/`OPS_MODEL_DEFAULT` or unrelated).

- [ ] **Step 7: Commit**

```bash
git add control-plane/internal/store/schema_aaop.sql control-plane/internal/store/governance.go control-plane/internal/api/governance.go control-plane/internal/api/opsmodel.go control-plane/internal/api/opsmodel_test.go control-plane/internal/api/works.go control-plane/internal/runtimesvc/server.go control-plane/internal/api/evals.go control-plane/internal/api/report.go
git commit -m "feat(ops): tenant ops_model for planner/grader/eval (replaces hardcoded claude/auto)"
```

---

## Task 7: cost from LiteLLM `response_cost`

**Files:** Modify `worker/worker/llm.py`, `worker/worker/loop.py`, `control-plane/internal/store/credit.go`; Test `control-plane/internal/store/credit_test.go`

**Context:** cost is currently computed as `TokenCostUSD(model, prompt, completion)` summed over `StepCompleted` events' `usage` (credit.go). Make the worker also emit LiteLLM's real `response_cost` in the usage payload; the CP sums that when present, falling back to `TokenCostUSD` only when it's absent (so unknown models still get *some* cost, and known ones get the exact provider price).

- [ ] **Step 1: Worker captures `response_cost`** — in `worker/worker/llm.py` `complete()`, after the LiteLLM response returns, read `resp["_hidden_params"]["response_cost"]` (or `resp.get("_hidden_params",{}).get("response_cost")`) and include it in the usage dict the worker emits. In `loop.py` where the `StepCompleted` event's `usage` is assembled, add `"response_cost": <float or 0>` alongside `prompt_tokens`/`completion_tokens`.

```python
# llm.py complete(): return the cost alongside usage
cost = 0.0
try:
    cost = float((getattr(resp, "_hidden_params", None) or {}).get("response_cost") or 0.0)
except Exception:
    cost = 0.0
# include `cost` in whatever usage/result structure complete() returns to loop.py
```

- [ ] **Step 2: Write the failing CP test**

```go
// add to control-plane/internal/store/credit_test.go
func TestResponseCostPreferred(t *testing.T) {
	// when usage carries response_cost, use it; else fall back to the token table.
	if got := usageCostUSD("gemini/x", 1000, 500, 0.0123); got != 0.0123 {
		t.Fatalf("should use response_cost, got %v", got)
	}
	if got := usageCostUSD("gpt-4o-mini", 1_000_000, 0, 0); got == 0 {
		t.Fatalf("no response_cost -> fall back to TokenCostUSD, got 0")
	}
}
```

- [ ] **Step 3: Implement `usageCostUSD` + use it in the SQL rollups**

In `credit.go`:
```go
// usageCostUSD prefers LiteLLM's real response_cost; falls back to the token price table.
func usageCostUSD(model string, prompt, completion int, responseCost float64) float64 {
	if responseCost > 0 {
		return responseCost
	}
	return TokenCostUSD(model, prompt, completion)
}
```
In the two rollup queries (~lines 51-52, 96-97), also select the summed `response_cost`:
```sql
coalesce(sum((e.payload->'usage'->>'response_cost')::float8) FILTER (WHERE e.type = 'StepCompleted'), 0)
```
and change the Go accumulation from `total += TokenCostUSD(model, prompt, completion)` to `total += usageCostUSD(model, prompt, completion, respCost)` (scan the new column into `respCost`).

- [ ] **Step 4: Run + build**

Run: `cd control-plane && go test ./internal/store/ -run 'TestResponseCost|TestTokenCost|TestCredit' -v && go build ./...`
Expected: PASS + build OK.

- [ ] **Step 5: Commit**

```bash
git add worker/worker/llm.py worker/worker/loop.py control-plane/internal/store/credit.go control-plane/internal/store/credit_test.go
git commit -m "feat(cost): prefer LiteLLM response_cost, fall back to the token price table"
```

---

## Task 8: UI — grouped, iconned model dropdown from `GET /models`

**Files:** Modify `control-plane/web/agents.html`

**Context:** the model `<select>` is currently a hardcoded list (mirrors the old whitelist). Replace it with a grouped dropdown populated from `GET /models` (uses `<optgroup label="icon Label">` per provider, `<option value="provider/model">short-name</option>`). If the response is empty (tenant has no keys), show a hint linking to the Providers page.

- [ ] **Step 1: Replace the static `<select>` population** — find the model `<select id="agentModel">` (search `agents.html` for `model` select) and its hardcoded `<option>`s. Replace the option list with a fetch:
```javascript
async function loadModels(selectedId) {
  const sel = document.getElementById('agentModel');
  sel.innerHTML = '';
  const groups = await fetch('/models', {credentials:'same-origin'}).then(r => r.ok ? r.json() : []);
  if (!groups.length) {
    sel.innerHTML = '<option value="">— no models: add an API key on Providers —</option>';
    return;
  }
  for (const g of groups) {
    const og = document.createElement('optgroup');
    og.label = (g.icon ? g.icon + ' ' : '') + g.label;
    for (const m of g.models) {
      const o = document.createElement('option');
      o.value = m.id;            // "gemini/gemini-2.5-flash"
      o.textContent = m.name;    // "gemini-2.5-flash"
      if (m.id === selectedId) o.selected = true;
      og.appendChild(o);
    }
    sel.appendChild(og);
  }
}
```
Call `loadModels(agent?.model)` when the agent editor opens (wherever the form is populated).

- [ ] **Step 2: Manual verify** (no unit test for static HTML)

Run: bring up the stack (Task 9 stack), open `http://localhost:8080/agents.html`, open the agent editor.
Expected: the model dropdown shows provider optgroups with icons + short names for providers the tenant has a key for; selecting one stores the full `provider/model` id.

- [ ] **Step 3: Commit**

```bash
git add control-plane/web/agents.html
git commit -m "feat(web): grouped/iconned model dropdown from GET /models"
```

---

## Task 9: full verification (live)

- [ ] **Step 1: Go build + all unit tests**

Run: `cd control-plane && go build ./... && go test ./internal/provider/ ./internal/api/ ./internal/store/ 2>&1 | tail`
Expected: PASS.

- [ ] **Step 2: Bring up the live stack** (real proxy + keys)

Run: `bash scripts/dev_up_live.sh` (litellm/.env holds the tenant keys as env for enumeration; the tenant also stores them as `byok:<provider>` secrets via the Providers page/API).
Expected: CP :8080 + proxy :4000 healthy.

- [ ] **Step 3: Add a tenant key for a provider NOT in the old whitelist + use a new model**

1. As a logged-in tenant, `POST /providers {"name":"groq","key":"<groq-key>"}` (or via the Providers page) → stored as an org secret.
2. `GET /models` → the `groq` group appears with its live models.
3. Create an agent with `model: "groq/llama-3.1-8b-instant"` (a model never in the old whitelist) → accepted (Task 5).
4. `POST /sessions {agent_id}` → the worker runs it through LiteLLM `groq/*` with the tenant key → session COMPLETES with real output.
5. `GET /reports/agents` → cost recorded from `response_cost` (Task 7).

- [ ] **Step 4: Verify the pinned-model removal**

- planWork on that agent's loop → uses the tenant `ops_model` (set one via `PUT /governance {"ops_model":"groq/llama-3.3-70b-versatile"}`), not `auto`/`claude`.
- Confirm no operation 400s with "unknown model" for a model whose provider has a tenant key.

- [ ] **Step 5: Security spot-check**

- `GET /providers` → returns `configured:true` for the set providers, NEVER the key value.
- `rg -i 'api_key|byok' /tmp/cp.log` → no raw key value in logs (only provider names / "byok:<provider>" secret NAMES, never values).

- [ ] **Step 6: Done** — mark the feature complete; note embeddings + guardrail-judge remain intentionally pinned (spec Out-of-scope).

---

## Notes / invariants

- Keys are only ever stored via the encrypted secret store at org scope, never returned by an API, never logged. `GET /models` + agent config carry model ids only.
- Fail-closed: a `provider/model` whose provider has no tenant key errors at agent-save AND at resolve; it never borrows a platform key.
- `guardrail-judge` stays an explicit alias (Task 1 keeps it) so the guardrail recursion bypass (`model == "guardrail-judge"`) still works; it stays out of the catalog (no provider prefix → not grouped) and out of `allowedModels`/agent selection.
- Embeddings unchanged (EMBED_MODEL/EMBED_DIM global) — dim is pinned to the pgvector column.
- A brand-new provider (not among the Task-1 wildcards) still needs one `model_list` line — wildcards are provider-scoped.
