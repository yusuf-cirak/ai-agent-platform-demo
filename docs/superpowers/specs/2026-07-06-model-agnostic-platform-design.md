# Model-Agnostic Platform — design

**Date:** 2026-07-06
**Status:** approved (brainstorming) → next: writing-plans
**Related:** [[byok-free-providers]], [[tenancy-auth]], [[live-e2e-harness]], [[prompt-guardrail]].

## Problem / goal

Any model available through LiteLLM must be able to drive **every** platform operation, chosen
by `(tenant API key + model name)`. Today the platform pins models in several places and gates
agent creation behind a hand-maintained whitelist, so adding a model means editing Go code +
config. Goal: pick a model by name, supply the tenant's provider key once, and it works
everywhere — with **no per-model config edits**.

## Decisions (confirmed in brainstorming)

1. **Model selection = pick, not type.** Names come from the LiteLLM API, cached in Go, grouped
   by provider (`gemini/*` → "Gemini") with icons; UI shows the short name (`gemini-2.5-flash`),
   stores/sends the full id (`gemini/gemini-2.5-flash`). A provider's models are offered only if
   the tenant has a key for it.
2. **Catalog source = LiteLLM proxy `/v1/models`** (`check_provider_endpoint: true`) + a Go cache
   (TTL ~1h), filtered to the tenant's keyed providers.
3. **API keys are TENANT (org) scoped**, not per-workspace. One key per provider covers the whole
   tenant. `provider.Resolve` scope changes workspace → org.
4. **Ops model+key = a tenant-level default.** Planner / grader / eval-judge use the tenant's
   `ops_model` + the tenant key for its provider (replacing hardcoded `claude`/`auto`). Chat uses
   the agent's own model with the tenant key.
5. **Cost = LiteLLM's returned `response_cost`** (`_hidden_params.response_cost`); the hardcoded
   `credit.go` price table becomes a fallback only.
6. **Keys stored as encrypted secrets** (see Security — this is a hard requirement).

## Architecture — three layers

### Gateway (LiteLLM config)

- Replace the explicit per-model `model_list` with **provider wildcards**: one entry per provider
  (`openai/*`, `anthropic/*`, `gemini/*`, `groq/*`, `openrouter/*`, `mistral/*`, `cerebras/*`,
  `deepseek/*`, …). Each carries a platform enumeration key from env (where we have one) AND
  `configurable_clientside_auth_params: ["api_key", "api_base"]` so a per-request tenant key
  overrides the env key.
- `litellm_settings.check_provider_endpoint: true` so `GET /v1/models` enumerates each keyed
  provider's live catalog (a bare wildcard otherwise returns nothing).
- Keep explicit entries for: `guardrail-judge` (recursion bypass — stays pinned, and stays out of
  the API's model list), the tier aliases (`cheap`/`fast`/`smart` via `model_group_alias`), and
  the embedding model(s). Keep `fallbacks`.
- LiteLLM returns `_hidden_params.response_cost` per call.

### Control-plane (Go) — the real work

- **`provider.Resolve(model, orgID, get)`** — generalize: the provider is the prefix before the
  first `/` in `provider/model`; look up the encrypted secret `byok:<provider>` at **org scope**;
  keyless/platform providers get no key (LiteLLM's env key is used). Fail closed if a tenant
  selects a provider model with no tenant key (never fall back to a platform key for a
  tenant-billed call). Retire the fixed `byokProvider` allow-map — any provider prefix works.
- **`catalog` unit + `GET /models`** — fetch LiteLLM `/v1/models`, cache (TTL ~1h), group by
  provider prefix, attach a display name + provider icon, and filter to providers the tenant has
  a key for (platform env key or tenant BYOK). Returns the grouped list for the UI dropdown. Never
  includes any key.
- **Remove the `allowedModels` whitelist** (`agents.go`) — validate an agent's `Model` against the
  live catalog (its provider must have a tenant/platform key), not the hand-map. Reject an unknown
  provider (no key) at agent-save with a clear error.
- **Tenant `ops_model` setting** — a new org-level setting. `planWork` (`works.go`), `GradeOutcome`
  (`server.go`), and the eval judge (`evals.go`/`report.go`) read `ops_model` + resolve the tenant
  key for its provider, replacing `os.Getenv("PLANNER_MODEL"|"LLM_MODEL")` and the `claude`/`auto`
  literals. A helper `tenantOpsModel(orgID) (model string, cred ModelCredential)` centralizes it.
  When a tenant hasn't set `ops_model`, it falls back to a platform default (env
  `OPS_MODEL_DEFAULT`, itself defaulting to `auto`) using the platform key — so infra operations
  never break for a tenant that only configured chat models.
- **Cost** — read `response_cost` from the LiteLLM response as the source of truth; keep
  `credit.go TokenCostUSD` as a fallback when `response_cost` is absent. Dashboard/reports unchanged
  downstream.
- **Embeddings stay platform-level** — the pgvector column dimension is fixed at KB creation, so a
  freely-swappable per-tenant embedding model would break existing vectors. Out of scope for v1.

### Worker (Python)

- No change. Chat is already model-agnostic (`agent.Model` + BYOK `extra_body{api_key}` via the
  existing `ModelCredential`). The scope change (workspace → org) is entirely CP-side; the worker
  still receives `ModelCred{model, api_key, api_base}` the same way.

### UI

- `web/agents.html`: the model `<select>` becomes a grouped-by-provider, iconned dropdown populated
  from `GET /models`, showing short display names.
- Tenant Providers page: manage one API key per provider at the tenant level. Keys are write-only
  (enter to set; shown masked/presence-only; never rendered back).

## Data flow

**Chat:** UI `GET /models` → pick "Gemini 2.5 Flash" → `agent.Model = "gemini/gemini-2.5-flash"` →
`POST /sessions {agent_id}` → `resolveModelCred(model, orgID)` → tenant secret `byok:gemini` →
`ModelCred{model, api_key, api_base}` → worker `complete()` sends `model + extra_body{api_key}` →
LiteLLM `gemini/*` routes with the tenant key → `response_cost` recorded per session.

**Ops (planner/grader/eval):** `tenantOpsModel(orgID)` → `ops_model` + tenant key → same routing,
no agent involved.

## Security (hard requirement — keys are secrets)

- Tenant API keys are stored **only** through the existing encrypted secret store (AES-GCM at rest),
  as `byok:<provider>` scoped to the org. No plaintext columns, no config files, no env.
- Keys are **never** returned by any API. The Providers GET returns presence + a masked hint
  (e.g. `sk-…last4`) — never the value. `GET /models` and agent config never carry a key.
- Keys are **never logged** — not in request logs, error messages, traces, or the guardrail. Errors
  reference the provider name, not the key.
- A key is decrypted **server-side only**, at resolve time, and handed to the worker via the same
  `ModelCredential`/`SecretEnv` channel BYOK already uses (worker pods over the internal network).
  The per-request `extra_body{api_key}` to LiteLLM travels only the CP/worker → proxy internal hop,
  never to an external client.
- Cross-tenant: `Resolve` uses `auth.OrgID(ctx)`; a tenant can only resolve its own keys. The
  Providers endpoints are org-scoped + admin-gated (mirror the existing providers RBAC).
- Fail closed: a tenant-provider model with no tenant key errors clearly; it never silently borrows
  a platform key (would leak the platform's quota/cost to a tenant and vice-versa).

## Testing

- `provider.Resolve`: any provider prefix → correct `byok:<provider>` lookup at org scope; keyless
  provider → no key; missing tenant key → fail-closed error; never returns a platform key for a
  BYOK provider.
- `catalog`: groups `provider/*` model ids by provider, attaches icon/short-name, filters to keyed
  providers, caches (stub `/v1/models`); a provider with no tenant key is absent.
- `agents.go`: agent-save accepts a catalog model for a keyed provider; rejects an unknown/keyless
  provider with a clear error (whitelist gone).
- `tenantOpsModel`: planner/grader/eval read the org `ops_model` + tenant key; no hardcoded
  `claude`/`auto` remains (grep-assert).
- Cost: a stub LiteLLM response with `_hidden_params.response_cost` is read as the session cost;
  fallback to `TokenCostUSD` only when absent.
- Security: Providers GET never returns the raw key (asserts masked); a key never appears in logs
  (assert on a captured log buffer); cross-tenant resolve denied.
- Live (needs a real key + quota): add a tenant key for a NEW provider/model not previously in the
  whitelist (e.g. `deepseek/deepseek-chat` or `groq/llama-3.1-8b-instant`) → it appears in
  `GET /models` → an agent using it runs a session to completion → cost recorded from
  `response_cost`.

## Out of scope (v1)

- Per-tenant embedding model (pgvector dim constraint) — stays platform-level.
- `guardrail-judge` stays pinned (recursion safety).
- Dynamic tier aliases (`cheap`/`fast`/`smart` mapping per tenant) — later.
- A brand-new provider not in the wildcard list still needs one `model_list` line (wildcards are
  provider-scoped, not global) — documented, not automated.
