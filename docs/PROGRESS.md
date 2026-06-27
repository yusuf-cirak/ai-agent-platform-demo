# Progress — what's done, what's next

Two layers, both built on the same cores (event store + ephemeral worker):
1. **Runtime demo** — the 8-phase ephemeral agent runtime (below).
2. **AAOP** — the Autonomous AI Organization Platform on top (orgs/agents/knowledge/
   chat/observability). Phase A complete; B/C next. See [AAOP.md](AAOP.md).

## Runtime demo — done

All 8 phases complete and verified. Each phase left a runnable check.

### Done

| Phase | Delivered | Verification |
|---|---|---|
| 1 — Core loop | kagent agent loop, event schema (8 types), Emitter, pluggable sink, tool dispatch + approval gate, Mock/Proxy LLM | `worker/tests/test_loop.py` 5/5 |
| 1.5 — LocalStore | worker-local Limbo (Rust-SQLite), local-first sink, `shipped` flag for resync | `worker/tests/test_store.py` |
| 2 — Control plane | Go gRPC bidi server, Postgres event store (append-only, idempotent), REST create/replay, CommandRouter | `control-plane/internal/inttest/flow_test.go` |
| 3 — Worker↔CP | Python gRPC client (one object = EventSink + ControlChannel), resync, flush-on-close | e2e: 12 events host→Postgres |
| 4 — Live viewers | Redis Streams fan-out, WebSocket hub, late-join backfill (Postgres snapshot + Redis tail, seq-dedup), controller-lock | `ws_flow_test.go` |
| 5 — Human-in-loop | intervention API (pause/resume/cancel/inject/approve/reject), interventions audit table, embedded web UI | `scripts/e2e_intervene.sh` |
| 6 — k8s ephemeral | worker Dockerfile, client-go Job launcher, **explicit reap** (no TTL — reap after data persisted) | pod born→run→die→reaped |
| 7 — pgvector memory | `memory` table (vector + HNSW), StoreMemory on event, `POST /memory/search`, Go embedder mirroring Python mock | semantic search ranking correct |
| 8 — Polish | OpenTelemetry spans (session/step/tool/llm), UI memory-search panel, LiteLLM proxy config + ProxyLLM contract test | spans in pod logs; `test_proxy_llm.py` |

## AAOP layer — Phase A done (single-agent vertical)

| Phase | Delivered | Verification |
|---|---|---|
| A1 — Data model + tenancy | orgs/agents/bindings/tools/mcp/knowledge/work tables, `org_id` everywhere, DefaultOrg seed | schema applies; tables present |
| A2 — Agent builder | agent CRUD + tool/knowledge bindings; `/agents.html` UI | create/get/list round-trip |
| A3 — Knowledge/RAG | KB CRUD, ingest (chunk→embed→pgvector), `search_kb` tool; `/knowledge.html` | ingest + search returns relevant chunk |
| A4 — Real LLM worker | OpenAI-SDK→LiteLLM tool-calling loop (100+ models); agent config + `search_kb` over gRPC unary (fully gRPC, no worker HTTP) | `test_agentic`; keyless e2e chain agent→loop→search_kb→answer |
| A5 — Multi-turn chat | interactive loop (wait for next msg, idle-end); `/chat.html` | `test_chat`; 2-turn e2e |
| A6 — Observability | token/cost/tool read-model over events; `/dashboard.html` (totals + agent health) | `/dashboard` aggregates real usage |

UI pages: `/` live · `/chat` · `/agents` · `/knowledge` · `/dashboard` · `/works` · `/graph` · `/governance`.

## AAOP Phase B done (multi-agent + graph)

| Phase | Delivered | Verification |
|---|---|---|
| B1 — MCP tools | bind MCP servers to an agent; worker connects (Streamable HTTP/JSON-RPC), lists tools, exposes each via gated dispatch | `test_mcp`; bind → GetAgent resolves servers |
| B2 — Multi-agent | Work → `work_tasks` DAG; scheduler launches a worker per task when deps complete, hands results down, marks work done | `TestSchedulerDAG` (A→B order + handoff + completion) |
| B3 — Execution graph | read-model (nodes=tasks w/ status/agent/session/metrics, edges=deps); SVG DAG UI + drill-in time-travel slider + fork | graph endpoint + fork (deps remapped) |

## AAOP Phase C done (governance + autonomy)

| Phase | Delivered | Verification |
|---|---|---|
| C — Governance | per-org cost budget (402 over-budget), `gate_all` approval policy (→ launcher + scheduler), autonomous reporting (`POST /report`, LLM-summarized) | budget → 402; report renders org state |

### AAOP remaining (optional)
- **B4 Replay + rollback** — checkpoints + per-tool compensation (low value while tools are read-only).
- **C1 Auth + RBAC** + real tenant enforcement (schema is multi-tenant; enforcement is the gap).
- Secrets store; deeper analytics/trends.

### B/C key facts (don't break)
- **Worker→CP fully gRPC** includes MCP-fed tools (worker's only outbound HTTP is to the MCP server URL + the LLM proxy).
- **Multi-agent = DAG over ephemeral workers**: the scheduler reuses the single-session launcher; a task session links to its `work_task_id` so the runtime advances the DAG on terminal events.
- **Governance reads, doesn't store**: spend is summed from events; budget/gate live in `org_settings`. MCP URLs are http(s)-validated + worker disables redirects (SSRF).

### AAOP key facts (don't break)
- **Agent = config row**, becomes a process only at session start; tools/knowledge/MCP are bindings loaded by the worker over gRPC.
- **Fully gRPC worker↔CP**: events (stream) + GetAgent + SearchKnowledge (unary), one channel. Worker's only HTTP is to the LLM (LiteLLM, external).
- **Embedder must match**: Go query embedder mirrors the worker/LiteLLM embedder; set `EMBED_DIM` before first run (mock 16 ↔ LiteLLM 1536).
- **Real LLM**: bring up `litellm/docker-compose.yml` with a key, set `LITELLM_URL` (worker + CP) + `EMBED_DIM=1536`. Keyless dev uses MockLLM / a stub OpenAI server (`scripts/stub_openai.py`).

## Key invariants (don't break)

- **Event sourcing:** `events` is append-only, `(session_id, seq)` ordered, idempotent insert → worker resync safe.
- **Reap after persist:** worker ships `StoreMemory` then `TaskCompleted`; control plane persists terminal event (StoreMemory precedes it, so data durable) → THEN `ReapWorker`. Never TTL auto-clean.
- **Backfill+tail dedup:** late viewer gets Postgres history (seq ≤ cursor) then Redis live (seq > cursor) — no gap, no dup.
- **Controller-lock:** many viewers, one intervener. Only lock holder's intervene is accepted.
- **Embedder match:** Go query embedder MUST match the worker's embedder (mock 16-dim ↔ LiteLLM 1536) or search is garbage. Set `EMBED_DIM` to match before first run.

## Next / TODO

- **Real LLM:** bring up `litellm/docker-compose.yml` with `ANTHROPIC_API_KEY`; set worker `LITELLM_URL` + `LLM_MODEL=claude`, control-plane `LITELLM_URL` + `EMBED_DIM=1536`. Code paths exist + contract-tested; only keys + dim wiring needed.
- **OTLP export:** set `OTEL_EXPORTER_OTLP_ENDPOINT` to ship worker spans to Langfuse / Phoenix / Grafana Tempo (currently console exporter).
- **Controller takeover:** lock is first-come; add takeover/handoff + auth on who may control.
- **In-cluster control plane:** currently CP runs on host (hybrid). Move to a k8s Deployment + Service + RBAC for a full in-cluster demo; datastores → k8s too.
- **Agones pre-warm pool:** for low-latency session start (vs cold Job create), an Agones-style fleet of warm worker pods.
- **Delivery guarantee:** Limbo `shipped` is marked on enqueue, not server-ack. Add an ack stream for provable at-least-once.
- **Reconnect resync:** `_resync()` re-ships unshipped local events; full mid-session reconnect path is wired but only lightly exercised.

## Environment state (as built)

- Postgres+pgvector container `aap-pg` (5432), Redis `aap-redis` (6379) — plain docker on host.
- Worker image `aap-worker:latest`, loaded into Docker Desktop k8s node via `scripts/load_image.sh`.
- Control plane runs on host (`go run ./cmd/server`), launches worker Jobs into Docker Desktop k8s.
- See [GOTCHAS.md](GOTCHAS.md) for the Docker-Desktop-specific image-load workaround.
