# Connectors — Integration Plan

> Rename the platform's "MCP servers / integrations" into a single first-class **Connectors**
> system that supports **every** connector transport (HTTP-MCP, SSE-MCP, stdio-MCP) **plus**
> Activepieces-style **app connectors** ("pieces" — ~400 MIT-licensed connectors: Slack, GitHub,
> Gmail, Notion, Stripe, Postgres, …). Every connector — regardless of kind — ultimately yields
> **agent tools** that flow through the existing gated `dispatch()` pipeline. Grounded in the real
> code (current MCP layer) and real research (Activepieces license + architecture).

---

## 0. TL;DR / key decision  (NO Node in the stack)

- A **Connector** is anything that gives an agent capabilities. Kinds: `mcp-http`, `mcp-sse`,
  `mcp-stdio` (today's MCP, renamed) and **`app`** — a **declarative** app connector (Slack,
  GitHub, Gmail, …) whose actions are HTTP-recipes.
- **The universal output is always a tool** (`REGISTRY`+`SCHEMAS` entry, gated by `dispatch()` /
  `permission.resolve`). Nothing downstream changes — connectors are just new sources of tools.
- **No Node service.** Activepieces pieces are TypeScript, but each action is fundamentally
  `httpClient.sendRequest({method, url, headers, body})`. So we do **NOT run their code** — we
  **port the HTTP recipe** of each action into a **declarative connector manifest** (JSON/YAML)
  and execute it with a **generic connector runtime inside the existing Python worker**. The
  worker already has the tool pipeline (`REGISTRY`/`dispatch`), an HTTP tool (`http_request`), and
  the SSRF egress guard — the runtime is ~one generic executor, not a new service.
- **Three manifest sources** (breadth without Node): (a) **hand-authored manifests** derived from
  Activepieces' MIT recipes for the top apps; (b) **OpenAPI import** — point at an API's OpenAPI
  spec → auto-generate one action per operation; (c) the **generic HTTP connector** + MCP
  connectors for everything else. The few Activepieces actions that aren't a single HTTP call
  (vendor SDK / multi-step) are hand-written as a small Python `native` action.
- **Legal:** Activepieces `packages/pieces/community/*` are **MIT** (root `LICENSE`, MIT Expat).
  We may read/derive/copy the request recipes provided we keep the MIT attribution. **Never touch
  `packages/ee/**`** (commercial). We're taking *recipes/knowledge*, not shipping their runtime.

---

## 1. Why this is cheap (existing seams)

From the current-code map, the platform is already connector-shaped:

- **Transport is first-class** end to end: `mcp_servers.transport` column, proto `McpServer.transport`
  (field 3), worker client-class switch (`__main__.py:101`: `stdio→StdioMCPClient` else `MCPClient`),
  API validation arm (`api/mcp.go:66`). Adding a kind = one new arm in each of these; the `app`
  kind adds a single generic executor in the worker (no new transport, no new service).
- **Tools are the universal output**: `register_mcp_tool` (`tools.py:271`) puts `REGISTRY[key]=call`
  + `SCHEMAS[key]=openai_fn(inputSchema)`; every call goes through `dispatch()` (`tools.py:286`) →
  `TOOL_REQUESTED/EXECUTED` events + `permission.resolve` gate (auto/ask/deny, glob rules like
  `mcp_*`). A connector action is exactly this shape.
- **Auth is transport-agnostic**: `auth_enc = {headers, env}` (AES-GCM), and `{{secret:NAME}}` /
  `{{oauth:PROVIDER}}` refs are resolved **and audited** at `GetAgent` (`server.go:246-249`) before
  they travel the gRPC channel. Any connector auth reuses this — secrets never stored plaintext,
  never sent to the client.
- **Catalog is data**: a Go slice of `CatalogEntry` (`mcp_catalog.go:39`) with a `{param}` subst
  model + a live registry importer (`registry.modelcontextprotocol.io`). Activepieces pieces map
  onto the same catalog shape (add fields), so browse/connect is one UI.
- **The `tools` table already has `kind: builtin|mcp|http`** — it anticipates non-MCP tool kinds.

**Net:** this is mostly a rename + one generic in-worker executor + manifest data + catalog/UX
work. No new service, no Node. The runtime tool/gate/audit/auth pipeline is reused unchanged.

---

## 2. Concept model

```
Connector (a configured integration for a workspace/tenant)
├─ kind: mcp-http | mcp-sse | mcp-stdio | app
├─ identity: name, icon, category, description
├─ endpoint/spec:
│   • mcp-http/sse : url (+ header templates)
│   • mcp-stdio    : command, args, env
│   • app          : a MANIFEST — base_url, auth kind, actions[] (each an HTTP recipe), triggers[]
├─ Connection (auth instance): none | secret-ref | oauth-conn | custom-props
│   → resolved+audited server-side from our secrets/oauth store
└─ yields → TOOLS  (REGISTRY + SCHEMAS entries, gated by dispatch)
     and (phase 2) → TRIGGERS (on our cron/webhook)

Agent ── agent_connectors ──> Connector(s)   (binding; replaces agent_mcp_servers)
```

**Everything is a tool at the agent boundary.** `mcp-*` connectors expose their `tools/list`;
`app` connectors expose their manifest's actions (executed by the worker's generic runtime).
Tool key namespacing: `conn_{connectorSlug}_{action}` (was `mcp_{server}_{tool}`).

### Connector manifest (the `app` kind) — declarative, no code
```yaml
name: slack
category: communication
icon: "…"
auth: { kind: oauth2, provider: slack }        # or {kind: secret} / {kind: custom, props:[…]}
base_url: https://slack.com/api
actions:
  - name: send_message
    description: Post a message to a Slack channel.
    params:                                     # → JSON-Schema for OpenAI function-calling
      channel: { type: string, required: true }
      text:    { type: string, required: true }
    http:                                       # the recipe (ported from the AP piece)
      method: POST
      path: /chat.postMessage
      headers: { Authorization: "Bearer {{auth.access_token}}" }
      body: { channel: "{{channel}}", text: "{{text}}" }
    returns: { path: "$" }                      # optional response projection
triggers:                                       # phase 2 (run on our cron/webhook)
  - name: new_message
    type: polling
    http: { method: GET, path: /conversations.history, params: { channel: "{{channel}}" } }
    dedupe: { by: "ts" }
```
The worker's runtime binds `{{auth.*}}` (resolved credential), `{{param}}` (LLM args), does the
HTTP call (through the existing egress guard), and returns the projected result. A `native:`
Python callable replaces `http:` for the rare non-HTTP action.

---

## 3. Architecture — a declarative connector runtime in the existing worker (NO Node)

### 3.1 The runtime (lives in the Python worker)
No new service. Add a **generic connector executor** to the worker (`worker/worker/connectors.py`):
- Input: a connector **manifest** (from CP via `GetAgent`), the chosen **action**, the LLM
  **args**, and the **resolved auth** (already decrypted+audited CP-side).
- For each manifest action, register a tool `conn_{slug}_{action}` → `REGISTRY` + a `SCHEMAS`
  entry built from the action's `params` (→ OpenAI JSON-Schema). Exactly the `register_mcp_tool`
  shape (`tools.py:271`) — so it inherits `dispatch()` gating, `TOOL_REQUESTED/EXECUTED` events,
  permission rules, idempotency, audit — for free.
- On call: template `{{auth.*}}` + `{{param}}` into `{method, url=base_url+path, headers, body,
  query}`, run it through the existing HTTP path with the **SSRF egress guard**
  (`guard.egress_allowed`), then project the response (`returns.path`). A `native:` action is a
  small Python callable instead of `http:` (for the rare non-HTTP piece).
- Templating: a tiny, safe `{{...}}` interpolator (no eval) over `auth`, `params`, and a
  per-connector `store` (Redis KV, for trigger cursors / pagination).

### 3.2 Why in-worker declarative (not a Node sidecar)
- **No Node in the stack** (user constraint). Stack stays Go CP + Python worker + LiteLLM +
  Postgres/Redis.
- The worker already IS the tool runtime (`REGISTRY`/`dispatch`/gate/audit) and already makes
  guarded HTTP calls (`http_request`, `guard.egress_allowed`). An `app` connector is just data +
  a generic executor over that infra — minimal new code, maximal reuse.
- MCP connectors (`mcp-http/sse/stdio`) keep their existing client classes unchanged. `app`
  connectors are a **third source of tools** alongside built-ins and MCP.

### 3.3 Auth / secret flow (unchanged model)
1. A **Connection** stores the credential as our encrypted secret / oauth connection
   (`SecretText`→secret, `OAuth2`→oauth store w/ auto-refresh, `CustomAuth`→secret blob).
2. At `GetAgent`, the CP resolves the connection to a concrete credential (reusing
   `ResolveSecretsAudited` + `OAuthAccessToken`) and ships it to the worker alongside the manifest
   (same gRPC channel as MCP headers today). The worker binds it as `{{auth.access_token}}` /
   `{{auth.<prop>}}` — never stored on disk, resolved per launch, audited (`secret_access`).

### 3.4 Data flow (a Slack "send message" call)
```
LLM picks tool conn_slack_send_message({channel, text})
 → worker dispatch() gate (TOOL_REQUESTED, permission.resolve) — same as any tool
 → connectors.py: manifest[slack].actions[send_message].http
     POST https://slack.com/api/chat.postMessage
     headers Authorization: "Bearer <resolved token>"   body {channel, text}
 → guard.egress_allowed(url) → httpx POST → Slack API
 → project response → TOOL_EXECUTED event → back to the LLM
```

### 3.5 Porting Activepieces → manifests (offline codegen, one-time — no Node at runtime)
We take **recipes, not code**, so porting is an offline job:
- **LLM/codegen extraction**: each AP action's `run()` is a small `httpClient` call — a codegen
  pass (or an LLM) reads the MIT source and emits the manifest `http:` block, reviewed + checked
  in as `connectors/manifests/<app>.yaml`.
- **OpenAPI import**: for apps with an OpenAPI spec, auto-generate a manifest (one action per
  operation) — often faster than porting the piece.
- **Generic HTTP connector**: one free-form `request` action covers the long tail immediately.
- Manifests are plain data in the repo (MIT attribution file for AP-derived ones); updating a
  connector = editing YAML, no build, no Node.

---

## 4. Data model changes

Rename + extend (keep AES-GCM auth, secrets, oauth exactly as-is):

- `mcp_servers` → **`connectors`**. Add:
  - `kind TEXT` (`mcp-http|mcp-sse|mcp-stdio|app`) — supersedes/refines `transport`.
  - `app_slug TEXT` (manifest id, e.g. `slack`), `enabled_actions JSONB` (for `app`). Manifests
    themselves live as versioned files in `connectors/manifests/` (data, not a DB blob).
  - `connection_id UUID NULL` → a new **`connections`** table (an auth instance): `{id, org_id,
    workspace_id, connector_kind, provider, kind(secret|oauth|custom), secret_ref/oauth_provider/
    props_enc, created_at}`. (Or keep the current inline `auth_enc={headers,env}` for MCP and use
    `connections` only for pieces — simpler first cut: reuse `auth_enc`.)
  - `category TEXT`, `icon TEXT` (for the unified catalog UI).
- `agent_mcp_servers` → **`agent_connectors`** `(agent_id, connector_id)`.
- Keep `secrets`, `secret_access`, `oauth_connections`, crypto — unchanged.
- Migration: `ALTER TABLE ... RENAME`; backfill `kind` from `transport` (`http→mcp-http`, etc.);
  keep old names as SQL views for a release if needed. (Note: do it idempotently — see the
  migration-idempotency lesson.)

---

## 5. API changes

- `GET/POST /mcp` → **`/connectors`** (list/create). Create body gains `kind`, `app_slug`,
  `enabled_actions`, `connection_id`. Validation arm per kind (app: manifest exists + actions valid).
- `GET /mcp/catalog` → **`/connectors/catalog`** — unified: curated MCP + `registry.mcp.io` +
  **the app-manifest catalog** (read from `connectors/manifests/*` → `{key:"app:slack", name,
  icon, category, kind:"app", auth_kind, actions[]}`). Query `?category=`, `?q=` (search),
  `?source=mcp|app|registry`.
- New: `GET /connectors/{id}/tools` — preview the tools a connector yields (MCP `tools/list`, or
  the app manifest's actions) so the UI + agent editor can show/enable individual actions.
- New: **connection management** — `POST /connections` (create an auth instance: secret/oauth/
  custom), `GET /connections`, `DELETE /connections/{id}`. OAuth reuses `/oauth/*`.
- Keep `/secrets*`, `/oauth*` as-is.
- Route/file renames: `api/mcp.go`→`api/connectors.go`, `mcp_catalog.go`→`connectors_catalog.go`.

---

## 6. Worker changes (small, additive)

- **New `worker/worker/connectors.py`** — the generic `app`-connector executor (§3.1): given a
  manifest + resolved auth, register each action as a `conn_{slug}_{action}` tool
  (`REGISTRY`+`SCHEMAS`) that templates + runs the HTTP recipe through the egress guard. This is
  the only functional addition; MCP client classes (stdio/http/sse) are untouched.
- Rename the tool-key prefix `mcp_*` → `conn_*` (`__main__.py:107`, `register_mcp_tool`), and the
  permission glob examples (`mcp_*`→`conn_*`) — keep a compat alias for a release.
- `__main__.py:98-111` loop renamed `mcp_servers`→`connectors`; for `mcp-*` kinds the client-class
  switch is unchanged; for `app` kind, register from the manifest via `connectors.py`.
- proto `McpServer`→`Connector` (add `kind`, `app_slug`, `manifest`/`enabled_actions`; keep name,
  url, transport, headers, command, args, env); `AgentConfig.mcp_servers`→`connectors`.

---

## 7. Triggers (Phase 2 — the hard part, deferred)

Activepieces triggers need AP's engine (`context.store`, scheduler, webhook registration) — do
**not** port that. Instead:
- **Polling triggers** → driven by **our cron**: a scheduled job runs the manifest's trigger
  HTTP recipe, using our Redis `store` for cursor/dedupe (`dedupe.by`), and emits a normal
  platform trigger → launches an agent (existing `LaunchTrigger`).
- **Webhook triggers** → registered on **our webhook system** (`POST /hooks/{secret}`); the
  manifest's `webhook` recipe normalizes `body` → event → launches an agent.
- This makes app connectors both **tools** (actions) and **event sources** (triggers) on our own
  cron/webhook — all declarative, no AP runtime.

---

## 8. UI — "Connectors" (rename `integrations.html`)

- **Browse**: a searchable, categorized gallery — **MCP servers** (curated + registry) **and ~400
  pieces**, each an icon card (name, category, auth badge, "actions: N"). Filters: category,
  source (MCP/Piece), auth type, "connected".
- **Connect flow**: pick a connector → choose/create a **Connection** (paste API key → secret,
  or OAuth connect, or custom props), → (piece) **select which actions to enable** (don't expose
  all — mirrors AP's per-tool enable), → save.
- **Custom MCP**: keep the current modal (http/sse/stdio, headers, env, `{{secret:}}`/`{{oauth:}}`
  refs).
- **Per-connector detail**: the tools it yields (from `/connectors/{id}/tools`), a **Test**
  button (calls `tools/list` / a dry action), connection health, bound agents.
- **Agent editor**: the current MCP checkboxes become **Connectors** multiselect + per-connector
  action enable; tools preview.
- Mobile: gallery → connector sheet → connect → enable actions.

---

## 9. Security

- **SSRF egress guard** stays on every connector HTTP hop — MCP and `app` alike run through
  `guard.egress_allowed` (`MCP_ALLOW_PRIVATE`). The `app` executor reuses the worker's guarded
  HTTP path, so every manifest recipe is egress-checked by construction.
- **stdio env allowlist** (`env_name_ok`, LD_/DYLD_ deny) unchanged.
- **Secrets**: resolved + **audited** CP-side (`secret_access`), shipped to the worker per launch
  (same channel as MCP headers), bound as `{{auth.*}}` at call time, **never stored on disk**;
  never returned to clients; connection list shows presence only.
- **No arbitrary code**: `app` actions are **declarative HTTP recipes** (no third-party code
  runs in our process) — the injection surface is a template, not `eval`; the interpolator is
  string-substitution only. The rare `native:` action is our own reviewed Python.
- **Permission gate**: connector actions are gated exactly like any tool (`dispatch` →
  `permission.resolve`); default-ask for write actions, glob rules `conn_*`.
- **MIT compliance**: because we ship *derived manifests* (not AP code), include an attribution
  note crediting Activepieces (MIT) in `THIRD_PARTY_LICENSES` for AP-derived manifests; never use
  `packages/ee/**`.

---

## 10. Phasing

- **P0 — Rename (mechanical, no behavior change):** `mcp_servers`→`connectors`,
  `agent_mcp_servers`→`agent_connectors`, proto `McpServer`→`Connector`, routes `/mcp*`→
  `/connectors*`, worker `mcp.py`/prefix, UI. Idempotent migration + compat views/aliases. Ship.
- **P1 — In-worker `app` runtime (proof):** `connectors.py` executor + a safe interpolator,
  proven on **4 manifests** (generic **HTTP**, Slack, GitHub, one OAuth app e.g. Gmail). Auth via
  secrets/oauth. Gate/audit reused. Manifests hand-authored/AP-derived.
- **P2 — Manifest catalog:** port/generate the top ~30-50 app manifests (AP recipes + OpenAPI
  import) into `connectors/manifests/`; `/connectors/catalog`; per-action enable + connection UX.
- **P3 — Triggers:** manifest polling on our cron + webhook on our webhook system.
- **P4 — Polish:** connector health, tool preview, per-connector analytics (calls, errors, cost),
  marketplace-style browse.

---

## 11. Adoption decision (recommended)

**Derive MIT recipes into declarative manifests, executed by an in-worker runtime (NO Node).**
- ✅ No new service/language; stack unchanged. Manifests are data (edit YAML, no build). The
  worker's tool/gate/audit/egress pipeline is reused; the injection surface is a template, not
  arbitrary third-party code. We own the schema + auth.
- ⚠️ We port recipes (offline codegen/LLM/OpenAPI) rather than getting piece code for free —
  more per-connector authoring than running AP's code, but far simpler + safer at runtime;
  dynamic dropdowns flatten to free-text/enum; triggers need our cron (P3).
- ❌ Rejected: **(A) Node piece-runtime** (runs AP code as MCP) — adds Node to the stack (user
  said no). **(B) full Activepieces sidecar** — heaviest ops (AP + Postgres + Redis + UI),
  couples us to AP; MCP exposes only actions anyway. Both violate the "no Node" constraint.

---

## 12. Rename touchpoints (checklist)

Tables `mcp_servers`/`agent_mcp_servers`; proto `McpServer`/`mcp_servers` (regenerate pb); routes
`/mcp*` + files `api/mcp.go`,`api/mcp_catalog.go`; `store/mcp.go` (`CreateMCPServer`/`ListMCPServers`/
`MCPAuth`/`SetAgentMCP`); `runtimesvc/server.go` MCP block (`:243-253`); worker `mcp.py`,
`__main__.py:98-111`, `register_mcp_tool`, `mcp_*` key prefix + `permission` globs; UI
`integrations.html`→`connectors.html` + agent editor. Keep back-compat (SQL views, tool-key alias,
route redirects) for one release.

---

## 13. Risks / open questions

- **Dynamic props** (AP `Dropdown` with API-backed option loaders) don't fit a static LLM tool
  schema — flatten to free-text/enum, or add an optional `options:` HTTP recipe the runtime calls
  to populate an enum. Decide per-action.
- **Recipe authoring cost**: we port recipes rather than run piece code, so breadth = authoring
  effort. Mitigate with OpenAPI import + LLM-assisted extraction + the generic HTTP connector;
  start with the ~30 apps that matter.
- **API/manifest churn**: version manifests; a CI check that hits a sandbox per connector.
- **Templating safety**: the `{{...}}` interpolator must be substitution-only (no eval), with
  strict escaping into URL/JSON/query contexts.

---

## 13b. Manifest schema (normative) + OpenAPI import

**Manifests are JSON** (no new worker dep; the CP ships them to the worker as a dict). Authored
files live in `connectors/manifests/<slug>.json`. Schema:

```jsonc
{
  "slug": "slack",                       // unique id; tool keys = conn_<slug>_<action>
  "name": "Slack", "category": "communication", "icon": "…",
  "base_url": "https://slack.com/api",
  "auth": { "kind": "oauth2|secret|custom|none",
            "provider": "slack",         // oauth2: our OAuth provider key
            "props": [ {"name":"api_base","label":"Base URL"} ] },  // custom only
  "actions": [{
    "name": "send_message",
    "description": "Post a message to a channel.",
    "params": {                          // → OpenAI function JSON-Schema
      "channel": {"type":"string","required":true,"description":"Channel id"},
      "text":    {"type":"string","required":true}
    },
    "http": {
      "method": "POST",
      "path": "/chat.postMessage",       // appended to base_url
      "headers": {"Authorization":"Bearer {{auth.access_token}}"},
      "query":  {},                      // optional
      "body":   {"channel":"{{channel}}","text":"{{text}}"}   // JSON body
    },
    "returns": {"path":"$"},             // optional projection (JSONPath-lite)
    "write": true                        // hint → default-ask in the permission gate
  }],
  "triggers": [{                          // phase 3
    "name":"new_message","type":"polling",
    "http":{"method":"GET","path":"/conversations.history","query":{"channel":"{{channel}}"}},
    "items":"$.messages", "dedupe":{"by":"ts"}
  }]
}
```

**Templating rules (worker `connectors.py`):**
- `{{path}}` resolves against a context of `{auth:{…resolved creds…}, …params}` by dotted path.
- **Whole-value**: a string that is *exactly* `{{x}}` yields the raw typed value (number/bool/obj
  preserved for JSON bodies). **Interpolated**: `{{x}}` inside a larger string → stringified +
  context-escaped (URL-encode in path/query, JSON-encode in body).
- Substitution only — **no eval, no expressions**. Missing required param → tool error before any
  HTTP call.

**OpenAPI import (codegen, offline):** given an API's OpenAPI 3 spec, generate a manifest —
one `action` per operation: `name`=operationId, `params`=parameters+requestBody schema (flattened
to our `params` shape), `http`={method, path (with `{var}`→`{{var}}`), body from requestBody},
`auth` from the spec's securitySchemes (apiKey→secret, oauth2→oauth). Emit to
`connectors/manifests/<slug>.json` for review. This yields breadth (any spec'd API) with zero
per-endpoint hand-work.

---

## 14. What to build first (if approved)

1. **P0 rename** branch (mechanical, fully reversible via compat) — small, high-signal.
2. **`worker/worker/connectors.py`** executor + safe interpolator, + `connectors/manifests/http.yaml`
   (generic) and `slack.yaml`, proven end to end: an agent calls `conn_slack_send_message`, gated
   by `dispatch`, auth from an OAuth/secret connection. No Node anywhere.
3. Then the manifest catalog (AP-derived + OpenAPI import) + connection UX, then triggers.

