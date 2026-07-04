# BYOK Free AI Providers — design

**Date:** 2026-07-04
**Status:** approved (brainstorming) → next: writing-plans
**Related:** [[scope-inconsistency-loops]], tenancy-auth memory (per-workspace governance),
OmniRoute research (2026-07-04).

## Problem / goal

Let users run agents on **free** AI providers using **their own keys** (BYOK), so a
workspace runs at zero LLM cost on free tiers without the platform pooling/exhausting a
shared key (we already hit Gemini AI Studio's 20/day) and without reselling or scraping
anything. Inspired by OmniRoute's breadth, but deliberately adopting only the **safe**
subset: official free-tier providers + one legitimately-keyless community provider.

**Explicitly rejected** (from OmniRoute, with reason): its 23 "web cookie" providers
(Playwright scraping of ChatGPT/Gemini/Claude consumer web UIs via harvested browser
cookies) and 20 "OAuth CLI-token" providers (repurposing someone's Claude Code / Copilot /
Cursor subscription token as an API). Both are ToS violations + legal/ban risk on a hosted
multi-tenant paid service. We never touch them.

## Decisions (confirmed in brainstorming)

1. **BYOK per workspace** — each workspace supplies its own free provider keys; no shared
   platform key for free providers.
2. **Mechanism:** per-request provider key through LiteLLM. **Verified empirically**
   (2026-07-04) against the running proxy: a request to model `gemini` with a bogus
   `api_key` in the body was rejected by Google (`API_KEY_INVALID`) — proving LiteLLM
   forwards the request-body `api_key` to the provider, overriding the config key. So a
   BYOK model only needs a `model_list` entry (with a placeholder key); the worker
   overrides `api_key` per request.
3. **Catalog:** core 5 BYOK providers — **Groq, Google AI Studio (Gemini), OpenRouter
   (`:free` models), Cerebras, Mistral** — plus **Pollinations** as a keyless zero-setup
   default. Catalog can grow later; these 6 ship first.
4. **Precedence:** BYOK free models **require the workspace's own key — no platform
   fallback** (protects quota, keeps the "use your own free tier" story clean). Missing key
   → fail closed with a clear message. Platform-default models (`auto/gemini/claude/...`)
   keep using platform keys, unchanged. Pollinations is always keyless.
5. **Structured credential everywhere:** the model + its key travel together as one typed
   `ModelCredential`, not a loose `BYOK_API_KEY` env var. One shape used uniformly across
   the whole LLM path.
6. **UX:** a dedicated **AI Providers** workspace page with per-provider key input + a live
   **Test** button (1-token ping). Agent model dropdown shows BYOK models only when the
   workspace has that provider's key.

## Architecture

### The structured credential

New proto message, carried on `Assignment`:

```proto
message ModelCredential {
  string model    = 1; // the concrete model id LiteLLM routes (e.g. "cerebras")
  string api_key  = 2; // the workspace's provider key ("" for keyless/platform)
  string api_base = 3; // optional override endpoint ("" = use the model_list entry)
}
// Assignment gains:  ModelCredential model_cred = 11;
```

Regen Go + Py (protoc, then the `sed` fix for `from . import runtime_pb2` in `*_grpc.py`).

### Model catalog — two classes

- **Platform-default** (unchanged, platform keys from config env): `auto, gemini, claude,
  gpt-4o-mini, groq-llama, local, cheap, fast, smart`.
- **BYOK free** (new `model_list` entries in `litellm/config.yaml`, each with a PLACEHOLDER
  `api_key` that the per-request key overrides; providers below use LiteLLM's native prefix):
  | model id     | LiteLLM `model:`                    | key source secret   | keyless |
  |--------------|-------------------------------------|---------------------|---------|
  | `groq-byok`  | `groq/llama-3.3-70b-versatile`      | `byok:groq`         | no |
  | `gemini-byok`| `gemini/gemini-2.5-flash`           | `byok:gemini`       | no |
  | `cerebras`   | `cerebras/llama-3.3-70b`            | `byok:cerebras`     | no |
  | `mistral`    | `mistral/mistral-small-latest`      | `byok:mistral`      | no |
  | `openrouter` | `openrouter/<a free model>`         | `byok:openrouter`   | no |
  | `pollinations`| `openai/openai` via `api_base` `https://text.pollinations.ai/openai` | — | **yes** |

  Exact upstream model strings + Pollinations base path are verified during implementation
  (the LiteLLM prefix is the load-bearing part; the model suffix is swappable).

Go: a `store.ModelProvider` map (or a small `provider` package) maps BYOK model id →
provider secret name; platform-default ids map to "" (no BYOK lookup). Pollinations maps to
a keyless sentinel.

### Flow

1. Agent is configured with a model (existing `agents.model`). `allowedModels` (agents.go)
   extended with the 6 new ids.
2. **Session launch (CP)** — for the session's model:
   - Resolve model → provider. Platform-default or `pollinations` → no key needed.
   - BYOK provider → `GetSecretValue(ctx, auth.Scope(ctx), "byok:"+provider)`. **If absent →
     refuse to launch**: for a chat/single session return HTTP 400
     `{error:"missing_provider_key", provider}`; for a Work task, mark the task/session
     failed with that reason (no silent platform fallback).
   - Build `ModelCredential{model, api_key: <decrypted or "">, api_base: <"" or pollinations>}`.
   - Put it on `LaunchSpec` and the `Assignment`.
3. **Worker** reads `assignment.model_cred` once into a module-level/global credential and
   applies it **uniformly** to every LiteLLM call. In `worker/worker/llm.py` the OpenAI-SDK
   path (`openai_client()` → `.chat.completions.create`) passes
   `extra_body={"api_key": cred.api_key, ...("api_base": cred.api_base if set)}` on **every**
   completion (the OpenAI SDK puts `api_key` in the Authorization header, so the per-request
   provider key must go through `extra_body`, which LiteLLM reads from the JSON body — the
   mechanism we verified). When `cred.api_key == ""` (platform/keyless) no `extra_body` key is
   added → today's behavior. `cred.model` replaces the ad-hoc `LLM_MODEL` env as the source of
   truth for which model to call.
4. **Grading / planner** (CP-side LLM calls) keep using platform models — they're internal
   and must not depend on a tenant's BYOK key. They may construct the same `ModelCredential`
   shape internally for consistency, but default to platform models.

### AI Providers page + endpoints

New `web/providers.html` (workspace-scoped) + `internal/api/providers.go`:
- `GET /providers` → the catalog with, per provider, `{name, label, signup_url, configured:
  bool}` (**never the key value** — write-only).
- `POST /providers/{name}` body `{key}` → validate name ∈ catalog, light format check, store
  as `byok:<name>` via `CreateSecret(ctx, auth.Scope(ctx), "byok:"+name, "byok", key)`.
- `POST /providers/{name}/test` body `{key}` → CP pings LiteLLM: `model=<byok id>`,
  `extra`/body `api_key=<key>`, `max_tokens:1`. 200 → `{ok:true}`; provider 401/invalid →
  `{ok:false, detail}`. Validates before saving.
- `DELETE /providers/{name}` → delete the secret.
- **agents.html** model dropdown: fetch `GET /providers`, show a BYOK model only if its
  provider is `configured`; always show platform-default + `pollinations`.

## Security / invariants

- Keys AES-GCM encrypted at rest (reuse the secrets crypto); **never returned to any client**
  (endpoints expose only `configured: bool` + masked state).
- Workspace-scoped via the existing secrets scoping (`byok:*` secrets are per-workspace;
  cross-workspace read is already closed).
- **Fail-closed launch:** a BYOK model with no workspace key never runs — no silent platform
  fallback, no silent Pollinations substitution.
- Provider endpoints are fixed/known (in `config.yaml` or the catalog), never user-supplied →
  no SSRF surface. `api_base` override is only set by CP from the fixed catalog, not from
  client input.
- Light per-provider key format check (e.g. Groq `gsk_`, OpenRouter `sk-or-`) — a soft guard,
  not the security boundary (the Test ping is the real check).
- The client cannot inject a raw model id: `allowedModels` gates it (backend), and a BYOK id
  without a stored key fails closed.

## Testing

- **planner/provider resolution (Go, unit):** model → provider mapping; platform ids → no
  lookup; BYOK id + missing key → launch-refusal error; BYOK id + key present → correct
  `ModelCredential` built (api_key set, api_base only for pollinations).
- **API (Go):** `POST /providers/{name}` rejects an unknown provider (400); stored secret is
  `byok:<name>` under the caller's workspace; `GET /providers` never leaks a key value;
  `/test` returns ok on a 200 ping and not-ok on a 401 (LiteLLM mocked/injected).
- **worker (py):** with a `ModelCredential{api_key:"k"}` the completion body carries
  `extra_body.api_key == "k"`; with `api_key:""` no `api_key` is sent; `cred.model` is used.
- **inttest (DB):** `byok:groq` secret round-trips (encrypt → decrypt) and is workspace-scoped
  (another workspace can't read it).
- **live (needs one real free key):** add a Groq key on the AI Providers page → Test goes
  green → create an agent with `model: groq-byok` → run a chat → the answer is served by Groq
  using the workspace key (platform Groq key untouched); delete the key → launching
  `groq-byok` now fails closed with the missing-key message.

## Out of scope (later)

- Catalog expansion (GitHub Models, HuggingFace, Cloudflare, NVIDIA NIM, DeepInfra, …).
- Per-workspace **budget/spend caps** on BYOK usage (would pair with LiteLLM virtual keys —
  the deferred governance phase).
- Embeddings via BYOK (RAG embeddings stay on the platform embedding model).
- OmniRoute's cookie/OAuth-token providers (permanently rejected — ToS/legal).
