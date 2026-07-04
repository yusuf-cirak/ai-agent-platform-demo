# BYOK Free AI Providers Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Let each workspace run agents on free AI providers with its own keys (BYOK), via a structured `ModelCredential{model,api_key,api_base}` that flows CP→worker and is applied uniformly to every LLM call through LiteLLM's per-request `api_key` override.

**Architecture:** CP resolves the credential at session launch (agent model → provider → workspace `byok:<provider>` secret), fails closed if a BYOK model has no key, and passes the credential as JSON in the JIT-Secret env `MODEL_CRED` (Job path) or `Assignment.model_cred` (warm-pool path). The worker parses it once and applies `extra_body={"api_key",...}` on every completion. A dedicated AI Providers page manages keys with a live Test ping.

**Tech Stack:** Go (pgx, net/http ServeMux), gRPC/protobuf, Python worker (OpenAI SDK → LiteLLM), LiteLLM proxy, vanilla JS. Reference spec: `docs/superpowers/specs/2026-07-04-byok-free-providers-design.md`.

---

## File structure

- **Create `control-plane/internal/provider/provider.go`** (+test) — the catalog (model→provider→secret map), `ModelCredential` Go struct, `Resolve()` (fail-closed).
- **Modify `proto/runtime.proto`** — `ModelCredential` message + `Assignment.model_cred`; regen Go+Py.
- **Modify `control-plane/internal/api/api.go` / `works.go` / scheduler** — resolve the credential at launch, put it in `SecretEnv["MODEL_CRED"]`, fail closed.
- **Modify `control-plane/internal/k8s/launcher.go`** — carry `MODEL_CRED` (already handled generically if it's in `SecretEnv`; verify).
- **Modify `litellm/config.yaml`** — 6 BYOK `model_list` entries.
- **Modify `control-plane/internal/api/agents.go`** — `allowedModels` += 6 ids.
- **Modify `worker/worker/__main__.py` + `grpc_client.py` + `llm.py`** — parse `MODEL_CRED` / `assignment.model_cred`, apply `extra_body` uniformly.
- **Create `control-plane/internal/api/providers.go`** (+test) — GET/POST/DELETE/test endpoints.
- **Create `control-plane/web/providers.html`** + **modify `agents.html`** — key management UI + dropdown filter.

---

## Task 1: `provider` package — catalog + ModelCredential + Resolve

**Files:**
- Create: `control-plane/internal/provider/provider.go`
- Test: `control-plane/internal/provider/provider_test.go`

**Context:** BYOK model ids map to a provider whose key lives in a workspace secret named
`byok:<provider>`. Platform-default ids need no key. `pollinations` is keyless (needs an
`api_base` override). `Resolve` is pure over a tiny `SecretGetter` seam so it needs no DB.

- [ ] **Step 1: Write the failing test**

```go
// control-plane/internal/provider/provider_test.go
package provider

import (
	"context"
	"errors"
	"testing"
)

// fake secret store: only the keys in the map "exist".
func fakeGetter(have map[string]string) SecretGetter {
	return func(ctx context.Context, scope, name string) (string, bool) {
		v, ok := have[name]
		return v, ok
	}
}

func TestResolvePlatformModelNoKey(t *testing.T) {
	c, err := Resolve(context.Background(), "gemini", "ws1", fakeGetter(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.Model != "gemini" || c.APIKey != "" || c.APIBase != "" {
		t.Fatalf("platform model should carry no key: %+v", c)
	}
}

func TestResolvePollinationsKeyless(t *testing.T) {
	c, err := Resolve(context.Background(), "pollinations", "ws1", fakeGetter(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.APIKey != "" || c.APIBase == "" {
		t.Fatalf("pollinations should be keyless with an api_base: %+v", c)
	}
}

func TestResolveByokPresent(t *testing.T) {
	c, err := Resolve(context.Background(), "cerebras", "ws1",
		fakeGetter(map[string]string{"byok:cerebras": "csk-123"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Model != "cerebras" || c.APIKey != "csk-123" {
		t.Fatalf("byok key not threaded: %+v", c)
	}
}

func TestResolveByokMissingFailsClosed(t *testing.T) {
	_, err := Resolve(context.Background(), "cerebras", "ws1", fakeGetter(nil))
	if !errors.Is(err, ErrMissingKey) {
		t.Fatalf("want ErrMissingKey, got %v", err)
	}
}

func TestResolveUnknownModelIsPlatform(t *testing.T) {
	// an unknown/empty model is treated as platform (no BYOK lookup) — allowedModels gates ids elsewhere
	c, err := Resolve(context.Background(), "", "ws1", fakeGetter(nil))
	if err != nil || c.APIKey != "" {
		t.Fatalf("empty model should be platform, no key: %+v err=%v", c, err)
	}
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `cd control-plane && go test ./internal/provider/`
Expected: FAIL — undefined `Resolve`/`SecretGetter`/`ModelCredential`/`ErrMissingKey`.

- [ ] **Step 3: Implement**

```go
// control-plane/internal/provider/provider.go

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
```

- [ ] **Step 4: Run to verify it passes**

Run: `cd control-plane && go test ./internal/provider/ -v`
Expected: PASS — all 5 tests.

- [ ] **Step 5: Commit**

```bash
git add control-plane/internal/provider/
git commit -m "feat(provider): BYOK model->provider->key resolution (fail-closed)"
```

---

## Task 2: proto `ModelCredential` + regen

**Files:**
- Modify: `proto/runtime.proto`
- Regen: `control-plane/internal/pb/*.go`, `worker/worker/pb/*.py`

- [ ] **Step 1: Edit the proto**

Add the message (near `Assignment`) and the field:

```proto
message ModelCredential {
  string model    = 1;
  string api_key  = 2;
  string api_base = 3;
}
```

In `message Assignment { ... }` add after `int32 max_iter = 10;`:

```proto
  ModelCredential model_cred = 11;
```

- [ ] **Step 2: Regenerate Go + Python**

No checked-in regen script exists; the repo uses protoc 33.2 directly (see
`docs/GOTCHAS.md`: gencode 6.33.5, python `protobuf>=6.30,<7`). Generate Go into
`control-plane/internal/pb` and Python into `worker/worker/pb`, then apply the known import
fixup. From the repo root (adjust `protoc`/plugin paths to what's installed):

```bash
# Go
protoc -I proto --go_out=control-plane/internal/pb --go_opt=paths=source_relative \
  --go-grpc_out=control-plane/internal/pb --go-grpc_opt=paths=source_relative proto/runtime.proto
# Python
python -m grpc_tools.protoc -I proto --python_out=worker/worker/pb \
  --grpc_python_out=worker/worker/pb proto/runtime.proto
# Fixup: generated *_grpc.py uses `import runtime_pb2` — make it package-relative
sed -i 's/^import runtime_pb2/from . import runtime_pb2/' worker/worker/pb/runtime_pb2_grpc.py
```

If the generated file layout differs from the existing `internal/pb`/`worker/worker/pb`
files (package name, path), match the existing generated files exactly (diff against what's
already there). Then:
Run: `cd control-plane && go build ./...` → clean.
Run: `cd worker && python -c "from worker.pb import runtime_pb2 as r; print(r.ModelCredential, r.Assignment.DESCRIPTOR.fields_by_name['model_cred'])"` → prints without error.

- [ ] **Step 3: Commit**

```bash
git add proto/runtime.proto control-plane/internal/pb worker/worker/pb
git commit -m "feat(proto): ModelCredential message on Assignment (regen Go+Py)"
```

---

## Task 3: LiteLLM config — 6 BYOK model entries

**Files:**
- Modify: `litellm/config.yaml`

**Context:** Each BYOK model needs a `model_list` entry so LiteLLM will route it; the
per-request `api_key` (verified) overrides the placeholder below. Keep the existing
platform + `auto`/tier entries untouched.

- [ ] **Step 1: Add entries** (place with the other `model_list` items)

```yaml
  # --- BYOK free providers: the workspace supplies api_key per request (overrides the
  #     placeholder here). These entries exist only so LiteLLM will route the model id.
  - model_name: groq-byok
    litellm_params:
      model: groq/llama-3.3-70b-versatile
      api_key: "byok-placeholder"
  - model_name: gemini-byok
    litellm_params:
      model: gemini/gemini-2.5-flash
      api_key: "byok-placeholder"
  - model_name: cerebras
    litellm_params:
      model: cerebras/llama-3.3-70b
      api_key: "byok-placeholder"
  - model_name: mistral
    litellm_params:
      model: mistral/mistral-small-latest
      api_key: "byok-placeholder"
  - model_name: openrouter
    litellm_params:
      model: openrouter/meta-llama/llama-3.3-70b-instruct:free
      api_key: "byok-placeholder"
  - model_name: pollinations
    litellm_params:
      model: openai/openai
      api_base: https://text.pollinations.ai/openai
      api_key: "keyless"
```

- [ ] **Step 2: Validate the YAML loads**

Run: `cd .. && py -c "import yaml,sys; d=yaml.safe_load(open('litellm/config.yaml')); names={m['model_name'] for m in d['model_list']}; need={'groq-byok','gemini-byok','cerebras','mistral','openrouter','pollinations'}; print('missing:', need-names) if need-names else print('all 6 present')"`
Expected: `all 6 present`.

- [ ] **Step 3: Restart LiteLLM + confirm it still boots**

Run: `cd litellm && docker compose restart >/dev/null 2>&1; sleep 12; curl -s -o /dev/null -w '%{http_code}' http://localhost:4000/health/liveliness`
Expected: `200`.

> Note: exact upstream model strings (e.g. the OpenRouter free model, cerebras model id) may
> need adjusting to a currently-served model — the load-bearing part is the provider prefix
> (`groq/`, `gemini/`, `cerebras/`, `mistral/`, `openrouter/`, `openai/`+api_base). If a name
> 404s at live test, swap the suffix; don't change the structure.

- [ ] **Step 4: Commit**

```bash
git add litellm/config.yaml
git commit -m "feat(litellm): 6 BYOK free-provider model entries (per-request key)"
```

---

## Task 4: `allowedModels` — accept the new ids

**Files:**
- Modify: `control-plane/internal/api/agents.go`

- [ ] **Step 1: Extend the map**

Find `var allowedModels = map[string]bool{...}` and add the 6 ids:

```go
	"groq-byok": true, "gemini-byok": true, "cerebras": true,
	"mistral": true, "openrouter": true, "pollinations": true, // BYOK free providers
```

- [ ] **Step 2: Build + a quick guard test**

Run: `cd control-plane && go build ./... && go test ./internal/api/ -run TestCreateAgent 2>&1 | tail`
Expected: build clean; existing agent tests pass (unknown model still 400, new ids allowed).

- [ ] **Step 3: Commit**

```bash
git add control-plane/internal/api/agents.go
git commit -m "feat(api): allow BYOK free-provider model ids"
```

---

## Task 5: CP launch — resolve credential, put in SecretEnv, fail closed

**Files:**
- Modify: `control-plane/internal/api/api.go` (launchSession) and/or `works.go`/scheduler where sessions launch
- Test: `control-plane/internal/api/byok_launch_test.go`

**Context (verify by reading):** sessions launch via `launchSession(...)` in `api.go` and via
the scheduler's `CreateTaskSession`+`LaunchWorker`. Both build a `k8s.LaunchSpec`. The spec
already has `SecretEnv map[string]string` that becomes a JIT k8s Secret (sensitive env). We
resolve the credential and put it as JSON in `SecretEnv["MODEL_CRED"]`. The model comes from
the agent record (`store.GetAgent(agentID).Model`); the workspace scope is `auth.Scope(ctx)`
(user paths) or the session's workspace (worker/scheduler paths). Use `provider.Resolve` with
`store.GetSecretValue` as the getter.

- [ ] **Step 1: Write the failing test** (pure helper that builds the SecretEnv entry)

Add a small helper `modelCredEnv(ctx, model, scope) (map[string]string, error)` on `*API` and
test it (mock the secret getter via a store double or an interface method already present):

```go
// control-plane/internal/api/byok_launch_test.go
package api

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"aapcp/internal/provider"
)

func TestModelCredEnvByokMissing(t *testing.T) {
	a := &API{secretGet: func(ctx context.Context, scope, name string) (string, bool) { return "", false }}
	_, err := a.modelCredEnv(context.Background(), "cerebras", "ws1")
	if !errors.Is(err, provider.ErrMissingKey) {
		t.Fatalf("want ErrMissingKey, got %v", err)
	}
}

func TestModelCredEnvByokPresent(t *testing.T) {
	a := &API{secretGet: func(ctx context.Context, scope, name string) (string, bool) {
		if name == "byok:cerebras" {
			return "csk-1", true
		}
		return "", false
	}}
	env, err := a.modelCredEnv(context.Background(), "cerebras", "ws1")
	if err != nil {
		t.Fatal(err)
	}
	var c provider.ModelCredential
	if json.Unmarshal([]byte(env["MODEL_CRED"]), &c) != nil || c.APIKey != "csk-1" || c.Model != "cerebras" {
		t.Fatalf("bad MODEL_CRED: %q", env["MODEL_CRED"])
	}
}

func TestModelCredEnvPlatformOmits(t *testing.T) {
	a := &API{secretGet: func(ctx context.Context, scope, name string) (string, bool) { return "", false }}
	env, err := a.modelCredEnv(context.Background(), "gemini", "ws1")
	if err != nil {
		t.Fatal(err)
	}
	// platform model: a MODEL_CRED with an empty key is fine (worker treats "" as no override)
	var c provider.ModelCredential
	_ = json.Unmarshal([]byte(env["MODEL_CRED"]), &c)
	if c.APIKey != "" {
		t.Fatalf("platform model must carry no key: %q", env["MODEL_CRED"])
	}
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `cd control-plane && go test ./internal/api/ -run TestModelCredEnv`
Expected: FAIL — `API.secretGet` field and `modelCredEnv` undefined.

- [ ] **Step 3: Implement**

Add to the `API` struct a `secretGet provider.SecretGetter` field, defaulting (in the
constructor / `WithPool`) to `a.store.GetSecretValue`. Add the helper:

```go
// modelCredEnv resolves the session's model to a ModelCredential and returns it as the
// sensitive env entry MODEL_CRED (goes into the JIT Secret). Fails closed for BYOK models
// with no workspace key.
func (a *API) modelCredEnv(ctx context.Context, model, scope string) (map[string]string, error) {
	get := a.secretGet
	if get == nil {
		get = a.store.GetSecretValue
	}
	cred, err := provider.Resolve(ctx, model, scope, get)
	if err != nil {
		return nil, err
	}
	b, _ := json.Marshal(cred)
	return map[string]string{"MODEL_CRED": string(b)}, nil
}
```

Then, at each launch site (launchSession + the scheduler's launch), BEFORE building the
`LaunchSpec`: look up the agent's model (`store.GetAgent(agentID).Model`), call
`modelCredEnv`, and:
- on `ErrMissingKey`: for a user-facing chat/session launch return HTTP 400
  `{error:"missing_provider_key", detail:<provider>}`; for a scheduler task, mark the task
  failed with that reason and skip launch (do NOT start a keyless run).
- otherwise merge the returned map into `spec.SecretEnv` (create the map if nil).

For the warm-pool path (`Assign` over the stream), also set `assignment.ModelCred` from the
same resolved `provider.ModelCredential` (proto message) so both launch paths carry it.

> Read `launchSession` and the scheduler launch to place these calls correctly and to get
> the agent model + scope from the right source in each path. Match the existing error-render
> helpers (`writeJSON`, `writeLaunchErr`).

- [ ] **Step 4: Run to verify tests pass + build**

Run: `cd control-plane && go build ./... && go test ./internal/api/ -run TestModelCredEnv -v 2>&1 | tail`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add control-plane/internal/api/
git commit -m "feat(api): resolve BYOK credential at launch -> MODEL_CRED (fail-closed)"
```

---

## Task 6: launcher — carry `MODEL_CRED` (verify generic handling)

**Files:**
- Modify (if needed): `control-plane/internal/k8s/launcher.go`

- [ ] **Step 1: Confirm SecretEnv is materialized generically**

Read the JIT-Secret block (around line 135). If it iterates `spec.SecretEnv` into the k8s
Secret + `secretRef` env (generic), then `MODEL_CRED` already flows — no change needed;
verify by reading. If the block only handles specific known keys, extend it to include all
`SecretEnv` entries.

- [ ] **Step 2: Build**

Run: `cd control-plane && go build ./...`
Expected: clean.

- [ ] **Step 3: Commit (only if changed)**

```bash
git add control-plane/internal/k8s/launcher.go
git commit -m "feat(k8s): carry MODEL_CRED via the JIT secret env"
```

---

## Task 7: worker — parse credential, apply `extra_body` uniformly

**Files:**
- Modify: `worker/worker/__main__.py`, `worker/worker/grpc_client.py`, `worker/worker/llm.py`
- Test: `worker/tests/test_model_cred.py`

**Context:** `main()` reads config from env; the warm-pool path `_await_assignment` (in
`grpc_client.py`/`__main__.py`) translates the gRPC `Assignment` into env. The agentic LLM
call is `client.chat.completions.create(...)` in `llm.py` (~line 134). The OpenAI SDK sends
`api_key` as the Authorization header, so the per-request PROVIDER key must go in `extra_body`
(LiteLLM reads it from the JSON body — verified).

- [ ] **Step 1: Write the failing test**

```python
# worker/tests/test_model_cred.py
import json
from worker.llm import model_cred_from_env, cred_extra_body


def test_cred_with_key(monkeypatch):
    monkeypatch.setenv("MODEL_CRED", json.dumps({"model": "cerebras", "api_key": "k1", "api_base": ""}))
    c = model_cred_from_env()
    assert c.model == "cerebras" and c.api_key == "k1"
    eb = cred_extra_body(c)
    assert eb["api_key"] == "k1" and "api_base" not in eb


def test_cred_keyless_with_base(monkeypatch):
    monkeypatch.setenv("MODEL_CRED", json.dumps({"model": "pollinations", "api_key": "", "api_base": "https://text.pollinations.ai/openai"}))
    c = model_cred_from_env()
    eb = cred_extra_body(c)
    assert "api_key" not in eb and eb["api_base"].endswith("/openai")


def test_cred_absent(monkeypatch):
    monkeypatch.delenv("MODEL_CRED", raising=False)
    c = model_cred_from_env()
    assert c.model == "" and c.api_key == ""
    assert cred_extra_body(c) == {}
```

- [ ] **Step 2: Run to verify it fails**

Run: `cd worker && python -m pytest tests/test_model_cred.py -q`
Expected: FAIL — `model_cred_from_env`/`cred_extra_body` undefined.

- [ ] **Step 3: Implement in `llm.py`**

```python
from dataclasses import dataclass

@dataclass
class ModelCredential:
    model: str = ""
    api_key: str = ""
    api_base: str = ""

def model_cred_from_env() -> "ModelCredential":
    """Parse the structured MODEL_CRED env (JSON) into one credential used for every LLM call."""
    raw = os.environ.get("MODEL_CRED", "")
    if not raw:
        return ModelCredential()
    try:
        d = json.loads(raw)
        return ModelCredential(model=d.get("model", ""), api_key=d.get("api_key", ""), api_base=d.get("api_base", ""))
    except Exception:  # noqa: BLE001
        return ModelCredential()

def cred_extra_body(cred: "ModelCredential") -> dict:
    """The per-request overrides LiteLLM reads from the body: provider api_key / api_base.
    Empty when platform-default (worker keeps today's behavior)."""
    eb: dict = {}
    if cred.api_key:
        eb["api_key"] = cred.api_key
    if cred.api_base:
        eb["api_base"] = cred.api_base
    return eb
```

At the `client.chat.completions.create(...)` call site (~line 134), merge the extra body.
Thread the credential to the call — simplest is a module-level singleton set once in `main()`:
add `set_model_cred(cred)` / `_MODEL_CRED` in `llm.py`, and at each `create(...)` pass
`extra_body=cred_extra_body(_MODEL_CRED)` (merge with any existing extra_body). When
`_MODEL_CRED.model` is set, use it as the `model` arg (authoritative — CP resolved the key for
it); otherwise keep the agent-config model.

- [ ] **Step 4: Wire `main()` + warm-pool env**

- In `__main__.py main()`: after building the client, `from .llm import model_cred_from_env, set_model_cred; cred = model_cred_from_env(); set_model_cred(cred)`; if `cred.model`, prefer it over the agent `model`.
- In the warm-pool `_await_assignment` (grpc_client.py / __main__): after receiving the
  `Assignment`, if `a.model_cred` is set, serialize it to `os.environ["MODEL_CRED"] =
  json.dumps({"model":a.model_cred.model,"api_key":a.model_cred.api_key,"api_base":a.model_cred.api_base})`
  (mirror how it already turns `a.rubric`/`a.max_iter` into `OUTCOME_RUBRIC`/`OUTCOME_MAX_ITER`).

- [ ] **Step 5: Run tests (unit + full worker suite)**

Run: `cd worker && python -m pytest tests/test_model_cred.py -q && python -m pytest -q 2>&1 | tail`
Expected: new tests PASS; the existing suite stays green.

- [ ] **Step 6: Commit**

```bash
git add worker/worker/llm.py worker/worker/__main__.py worker/worker/grpc_client.py worker/tests/test_model_cred.py
git commit -m "feat(worker): apply structured ModelCredential to every LLM call (extra_body)"
```

---

## Task 8: AI Providers API — GET / POST / DELETE / test

**Files:**
- Create: `control-plane/internal/api/providers.go`
- Modify: `control-plane/internal/api/api.go` (route registration)
- Test: `control-plane/internal/api/providers_test.go`

**Context:** reuse the secrets store: `store.CreateSecret(ctx, scope, name, kind, value)`,
`store.GetSecretValue(ctx, scope, name)`, `store.DeleteSecret(ctx, scope, name)` (confirm exact
signatures). Keys are stored as `byok:<provider>` with kind `"byok"`, workspace-scoped via
`auth.Scope(ctx)`. Never return a key value.

- [ ] **Step 1: Write the failing tests**

```go
// control-plane/internal/api/providers_test.go
package api

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSaveProviderRejectsUnknown(t *testing.T) {
	a := &API{}
	req := httptest.NewRequest("POST", "/providers/notaprovider", strings.NewReader(`{"key":"x"}`))
	req.SetPathValue("name", "notaprovider")
	rec := httptest.NewRecorder()
	a.saveProvider(rec, req)
	if rec.Code != 400 {
		t.Fatalf("want 400 for unknown provider, got %d", rec.Code)
	}
}

func TestProviderKeyFormatHint(t *testing.T) {
	if looksLikeKey("groq", "gsk_abc") == false {
		t.Error("valid groq prefix should pass")
	}
	if looksLikeKey("groq", "") == true {
		t.Error("empty key must fail")
	}
}
```

- [ ] **Step 2: Run to verify it fails**

Run: `cd control-plane && go test ./internal/api/ -run 'TestSaveProvider|TestProviderKey'`
Expected: FAIL — `saveProvider`/`looksLikeKey` undefined.

- [ ] **Step 3: Implement `providers.go`**

```go
package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"aapcp/internal/auth"
	"aapcp/internal/provider"
)

func validProvider(name string) bool {
	for _, p := range provider.Catalog {
		if p.Name == name {
			return true
		}
	}
	return false
}

// looksLikeKey is a soft format guard (NOT the security boundary — the Test ping is).
func looksLikeKey(name, key string) bool {
	if strings.TrimSpace(key) == "" {
		return false
	}
	switch name {
	case "groq":
		return strings.HasPrefix(key, "gsk_")
	case "openrouter":
		return strings.HasPrefix(key, "sk-or-")
	}
	return true // others: accept any non-empty; Test confirms validity
}

// listProviders -> catalog with configured:bool (never the key value).
func (a *API) listProviders(w http.ResponseWriter, r *http.Request) {
	scope := auth.Scope(r.Context())
	out := []map[string]any{}
	for _, p := range provider.Catalog {
		_, ok := a.store.GetSecretValue(r.Context(), scope, "byok:"+p.Name)
		out = append(out, map[string]any{
			"name": p.Name, "label": p.Label, "signup_url": p.SignupURL, "configured": ok,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

func (a *API) saveProvider(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !validProvider(name) {
		http.Error(w, "unknown provider", http.StatusBadRequest)
		return
	}
	var b struct{ Key string `json:"key"` }
	_ = json.NewDecoder(r.Body).Decode(&b)
	if !looksLikeKey(name, b.Key) {
		http.Error(w, "key looks invalid for this provider", http.StatusBadRequest)
		return
	}
	// CreateSecret returns (id, error) and upserts on (workspace_id, name).
	if _, err := a.store.CreateSecret(r.Context(), auth.Scope(r.Context()), "byok:"+name, "byok", b.Key); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"configured": true})
}

func (a *API) deleteProvider(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !validProvider(name) {
		http.Error(w, "unknown provider", http.StatusBadRequest)
		return
	}
	// NOTE: the existing DeleteSecret takes a secret ID, not (scope,name). Add a
	// DeleteSecretByName(ctx, scope, name) to the store (see Step 3 note) and call it here.
	if err := a.store.DeleteSecretByName(r.Context(), auth.Scope(r.Context()), "byok:"+name); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"configured": false})
}

// testProvider does a 1-token ping through LiteLLM using the supplied key.
func (a *API) testProvider(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !validProvider(name) {
		http.Error(w, "unknown provider", http.StatusBadRequest)
		return
	}
	var b struct{ Key string `json:"key"` }
	_ = json.NewDecoder(r.Body).Decode(&b)
	modelID := ""
	for _, p := range provider.Catalog {
		if p.Name == name {
			modelID = p.ModelID
		}
	}
	ok, detail := pingLiteLLM(r.Context(), modelID, b.Key)
	writeJSON(w, http.StatusOK, map[string]any{"ok": ok, "detail": detail})
}
```

Add `pingLiteLLM(ctx, model, apiKey string) (bool, string)` — POST `LITELLM_URL +
"/chat/completions"` with `{model, api_key, messages:[{role:user,content:"hi"}], max_tokens:1}`,
`Authorization: Bearer <LITELLM_API_KEY|sk-noauth>`; return `(true,"")` on HTTP 200, else
`(false, <trimmed error/body>)`. Mirror the GradeOutcome HTTP style (bytes/net-http/time).
If `LITELLM_URL` is unset return `(false, "LITELLM_URL not configured")`.

Register routes in `api.go Routes()`:
```go
	mux.HandleFunc("GET /providers", a.listProviders)
	mux.HandleFunc("POST /providers/{name}", a.saveProvider)
	mux.HandleFunc("POST /providers/{name}/test", a.testProvider)
	mux.HandleFunc("DELETE /providers/{name}", a.deleteProvider)
```

> Confirmed signatures: `CreateSecret(ctx, scope, name, kind, value) (string, error)`
> (returns id; upserts on `(workspace_id,name)`), `GetSecretValue(ctx, scope, name) (string,
> bool)`. The existing `DeleteSecret(ctx, id)` takes an **id** — so ADD a by-name method to
> `store/secrets.go` mirroring the others:
> ```go
> func (s *Store) DeleteSecretByName(ctx context.Context, orgID, name string) error {
>     _, err := s.pool.Exec(ctx, `DELETE FROM secrets WHERE workspace_id=$1 AND name=$2`, orgID, name)
>     return err
> }
> ```
> (param named orgID but it's the workspace scope — the same misnomer the other secret methods
> use; the SQL filters `workspace_id`.) Add `DeleteSecretByName` to the api `Store` interface.

- [ ] **Step 4: Run to verify + build**

Run: `cd control-plane && go build ./... && go test ./internal/api/ -run 'TestSaveProvider|TestProviderKey' -v 2>&1 | tail`
Expected: PASS.

- [ ] **Step 5: Commit**

```bash
git add control-plane/internal/api/providers.go control-plane/internal/api/api.go control-plane/internal/api/providers_test.go
git commit -m "feat(api): AI Providers endpoints (list/save/delete/test BYOK keys)"
```

---

## Task 9: AI Providers page + agent dropdown filter

**Files:**
- Create: `control-plane/web/providers.html`
- Modify: `control-plane/web/agents.html`

- [ ] **Step 1: Build `providers.html`** (match the existing page shell — grep another page
  like `integrations.html`/`skills.html` for the header/nav/`$`/CSS-vars pattern and reuse it)

Render one card per provider from `GET /providers`: label, signup link, a key input, a
**Test** button (`POST /providers/{name}/test` with the typed key → green ✓ / red ✗ + detail),
a **Save** button (`POST /providers/{name}`), and a **Remove** button (`DELETE
/providers/{name}`) shown when `configured`. Never render a stored key (show `••••• set`).

- [ ] **Step 2: Filter the agent model dropdown** in `agents.html`

On load, `fetch('/providers')`. In the model `<select>`, always show platform-default options
+ `pollinations`; show each BYOK option (`groq-byok`, `gemini-byok`, `cerebras`, `mistral`,
`openrouter`) only when that provider's `configured` is true (disable/hide otherwise, with a
hint linking to the AI Providers page). Reuse the existing dropdown-building code.

- [ ] **Step 3: Build (embeds HTML) + eyeball**

Run: `cd control-plane && go build ./...`
Expected: clean.

- [ ] **Step 4: Commit**

```bash
git add control-plane/web/providers.html control-plane/web/agents.html
git commit -m "feat(web): AI Providers page + BYOK-aware model dropdown"
```

---

## Task 10: Full verification

- [ ] **Step 1: Whole build + all tests**

Run: `cd control-plane && go build ./... && go test ./... 2>&1 | tail -25`
Run: `cd worker && python -m pytest -q 2>&1 | tail -10`
Expected: provider/api tests PASS, inttest PASS or SKIP, worker suite green.

- [ ] **Step 2: Live end-to-end (needs one real free key, e.g. Groq)**

1. Open the AI Providers page → paste a Groq key → **Test** → green.
2. Save it. Create an agent with `model: groq-byok`.
3. Run a chat → the answer is served by Groq using the workspace key (platform Groq key
   untouched — check LiteLLM logs show the request used the passed key).
4. Delete the key → launching `groq-byok` now fails closed with the missing-key message.
5. Create an agent with `model: pollinations` (no key) → runs keyless.

> Provider keys in the current dev env are quota-exhausted; the deterministic Go/py tests
> prove the logic. Step 2 needs one live free key to demo end-to-end.

- [ ] **Step 3: Update roadmap / memory if tracked**

Note the BYOK feature done; the per-workspace **budget** piece remains deferred (separate
governance phase).

---

## Notes / deviations from spec

- **Credential carrier:** one structured `MODEL_CRED` (JSON) env via the JIT Secret for the
  Job path + `Assignment.model_cred` proto for the warm-pool path — both parse to the same
  `ModelCredential` in the worker (the spec's "structured, used everywhere").
- **Model authority:** when `cred.model` is set the worker uses it (CP resolved the key for
  that exact model); otherwise the agent-config model, unchanged.
- **Grading/planner** keep platform models (internal, must not depend on a tenant key).
- **No embeddings BYOK** (RAG stays on the platform embedding model).
