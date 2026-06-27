# Ephemeral AI Agent Runtime (demo)

An agent runtime where **each session runs as an ephemeral worker** — spun up in
its own Kubernetes pod, it streams every step to an always-on API, and **dies when
done** (reaped only after its data is persisted). The League of Legends / GameLift
model applied to AI agents: ephemeral game-servers that report to a platform.

Humans (web/mobile) can join a running session live to watch the step-by-step flow,
and one controller at a time can intervene (pause / inject / approve tool calls).

## Status

- **Runtime (8 phases):** complete and verified.
- **AAOP layer (Autonomous AI Organization Platform):** Phases A, B (1-3), and C done — build
  agents in a UI with knowledge (RAG) + built-in/MCP tools, chat with a real LLM (Claude via
  LiteLLM, 100+ models), orchestrate multi-agent Work DAGs, watch the execution graph with
  time-travel, observe token/cost, and govern with cost budgets + approval policy + autonomous
  reporting. (B4 replay/rollback, auth/RBAC: deferred.)

UI pages (served by the control plane): `/` live runtime · `/chat` · `/agents` builder ·
`/knowledge` RAG · `/works` multi-agent · `/graph` execution graph · `/dashboard` observability ·
`/governance` budgets & policy.

See [docs/PROGRESS.md](docs/PROGRESS.md) for per-phase status, [docs/AAOP.md](docs/AAOP.md)
for the platform design, [docs/PLAN.md](docs/PLAN.md) for the runtime design, and
[docs/GOTCHAS.md](docs/GOTCHAS.md) before running (Docker Desktop k8s image-loading quirks).

## Architecture (LoL / GameLift mapping)

| LoL / GameLift | This system |
|---|---|
| Platform API + matchmaker (always on) | Go **control plane** (gRPC + REST + WebSocket) |
| Game-server process (per match, dies) | Python **worker** = k8s **Job** (per session) |
| Game state → platform | gRPC bidi event stream |
| Spectators (many, live) | WebSocket hub + Redis Streams fan-out |
| Game-server local replay file | worker-local **Limbo** (Rust-SQLite) |
| Admin pause / remake | intervention API (controller-lock) |
| Match history DB | Postgres event store + pgvector memory |

**Four channels:** domain events (kagent) · live fan-out (Redis→WS) · observability
(OpenTelemetry spans) · control (intervention down the gRPC stream).

**Data flow:** `worker tool/loop → LocalStore (Limbo) → gRPC → control plane →
(Postgres append + Redis XADD) → WS hub → N viewers`.

**3-tier persist:** worker-local Limbo (local-first, resync) → Postgres (durable event
source of truth + pgvector) → Redis Streams (live fan-out, reconnect-by-id).

## Stack

Go control plane (gRPC + REST + WS, client-go Job launcher) · Python worker (kagent
loop, Limbo, grpcio, OpenTelemetry) · Postgres + pgvector · Redis Streams · LiteLLM
proxy (optional, real Claude) · Docker Desktop Kubernetes (worker pods).

## Quickstart

```bash
# 1. datastores (host docker)
docker start aap-pg aap-redis   # or first time: see docs/GOTCHAS.md for create cmds

# 2. load worker image into the k8s node containerd (Docker Desktop quirk — see GOTCHAS)
bash scripts/load_image.sh

# 3. control plane (host), with k8s worker launching
cd control-plane
DATABASE_URL=postgres://aap:aap@localhost:5432/aap?sslmode=disable \
REDIS_ADDR=localhost:6379 \
LAUNCH_K8S=1 WORKER_IMAGE=aap-worker:latest \
WORKER_CP_ADDR=host.docker.internal:9090 \
WORKER_STEP_DELAY=1.5 WORKER_GATE=1 \
go run ./cmd/server

# 4. open the UI, create a session, watch live + intervene
#    http://localhost:8080
```

Host-only human-in-the-loop demo (no k8s): `bash scripts/e2e_intervene.sh`.

## Repo layout

```
proto/runtime.proto         gRPC contract (Event up / Command down)
control-plane/              Go: grpc bidi, REST, WS hub, Redis bus, pgvector store, k8s launcher, embedded UI
worker/worker/             Python kagent loop: events, control, tools(+gate), store(Limbo), grpc_client, llm, otel
db/migrations/             SQL schema
litellm/                   LiteLLM proxy config + compose (real Claude/embeddings)
scripts/                   load_image.sh, e2e_intervene.sh, ws_controller.py
docs/                      PLAN.md, PROGRESS.md, GOTCHAS.md
```

## Tests

```bash
cd worker && py tests/test_loop.py && py tests/test_store.py && py tests/test_proxy_llm.py
cd control-plane && go test ./internal/inttest/   # needs Postgres + Redis up
```
