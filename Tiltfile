# -*- mode: Python -*-
# AAOP dev environment.  `tilt up`  →  the whole stack; edits auto-rebuild/restart.
#
# Topology: api + frontend + stubs run as LOCAL host processes; the worker runs as ephemeral
# k8s pods the api launches into Docker-Desktop k8s (so we only build+import its image here).
# Default = keyless: api AUTH_DISABLED + frontend VITE_DEV_BYPASS → no login. See scripts/dev/run_api.sh
# for the Clerk-mode variant. Requires Docker Desktop with Kubernetes enabled.

# ── datastores: postgres + redis (+ jaeger) — create-or-start, wait for pg ──
local_resource(
    "datastores",
    cmd="bash scripts/dev/datastores.sh",
    labels=["infra"],
    allow_parallel=True,
)

# ── worker image: build + import into the k8s node (Docker-Desktop registry gotcha) ──
# Rebuilds when the worker runtime, connector manifests, or proto change.
local_resource(
    "worker-image",
    cmd="bash scripts/load_image.sh",
    deps=["apps/worker", "packages/connectors", "packages/proto"],
    # load_image.sh stages packages/connectors into apps/worker/connectors then deletes it, and
    # gen_certs writes apps/worker/certs — ignore those (+ pycache) or Tilt loops rebuilding.
    ignore=["apps/worker/connectors", "apps/worker/certs", "apps/worker/**/__pycache__", "apps/worker/**/*.pyc"],
    resource_deps=["datastores"],
    labels=["backend"],
)

# ── keyless stubs: OpenAI-compatible LLM (:4010) + connector MCP (:4020) ──
# The stub is the DEFAULT LLM (keyless, 16-dim embeds, and now plans loops). Real LiteLLM
# runs alongside on :4000 for real-model use — see the litellm resource below.
local_resource("stub-llm", serve_cmd="py scripts/stub_openai.py 4010",
               labels=["backend"], allow_parallel=True)
local_resource("stub-connector", serve_cmd="py scripts/stub_connector.py 4020",
               labels=["backend"], allow_parallel=True)

# ── real LiteLLM proxy (:4000): keys from infra/litellm/.env; any provider behind one gateway ──
# Always up. To ROUTE through it instead of the stub, set in run_api.sh:
#   LITELLM_URL=http://host.docker.internal:4000  +  EMBED_DIM to the embed model's dim
#   (then re-ingest KBs — switching embed dim invalidates existing 16-dim vectors).
local_resource(
    "litellm",
    serve_cmd="docker compose -f infra/litellm/docker-compose.yml up",
    links=[link("http://localhost:4000/health", "litellm /health")],
    labels=["backend"],
    allow_parallel=True,
)

# ── control plane (api): build → run; rebuild+restart on Go changes ──
local_resource(
    "api",
    cmd="bash scripts/dev/build_api.sh",
    serve_cmd="bash scripts/dev/run_api.sh",
    deps=["apps/api"],
    resource_deps=["datastores", "worker-image", "stub-llm", "stub-connector"],
    readiness_probe=probe(period_secs=4, http_get=http_get_action(port=8080, path="/healthz")),
    links=[link("http://localhost:8080/healthz", "api /healthz")],
    labels=["backend"],
)

# ── frontend (apps/web): Vite dev server; hot-reloads itself. VITE_DEV_BYPASS skips Clerk login. ──
local_resource(
    "web",
    serve_cmd="pnpm --dir apps/web dev",
    serve_env={"VITE_DEV_BYPASS": "1"},
    resource_deps=["api"],
    links=[link("http://localhost:5290", "web")],
    labels=["frontend"],
)

print("AAOP dev up. Web: http://localhost:5290  ·  API: http://localhost:8080  ·  Jaeger: http://localhost:16686")
