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

---

## Post-C work (permission, durable, security, exec, loop) — DONE

Built after Phases A/B/C. All committed; worker tests (9) + Go inttest (4) green.

| Area | What | Verify |
|---|---|---|
| **Provider-agnostic LLM** | LiteLLM config: gemini/claude/gpt-4o-mini/groq-llama/local(ollama) + embeddings. Worker is OpenAI-protocol, model picked per-agent. Zero code to add a provider. | `litellm/config.yaml` |
| **Context manager** | `worker/context.py` fit() budgets messages[] (system+recent), no tool-orphan; trim_tool_result caps output. CONTEXT_TOKENS. | `test_context` |
| **Permission engine** | Modes auto/ask/readonly/plan; glob rules deny>allow>ask; tool risk (read-only auto-allow); approve-once / approve-always(session) / allow-always(org rule) / reject+feedback(continue) / reject+end; ask_user (agent->human single/multi-select). gRPC GetPermissions. Per-session allow-list (no cross-session leak). | `test_permission`, `test_ask_user`; e2e plan=deny, ask=risk |
| **Durable execution** | Crash-resume: k8s Job backoffLimit=3 auto-restarts; worker GetHistory -> rebuild messages[], skip completed tools, re-run only the unfinished tool with idempotency_key, continue. main() exits 0 on graceful terminals (only true crash retries). | `test_resume`; e2e kill-pod -> resumes, tool not re-run |
| **Security hardening** | Pod securityContext: non-root uid1000, readOnlyRootFilesystem (writable /tmp + /workspace emptyDir), drop ALL caps, seccomp RuntimeDefault, cpu/mem limits. NetworkPolicy manifest (in-cluster only). | RO-fs enforced; uid 1000 |
| **Slim non-root image** | multi-stage Dockerfile, no-bytecode, runs as 1000. ~189MB base (now ~283MB with git). | — |
| **update_task** | Built-in tool: agent records outcome on its own loop task (status+result) via UpdateTask RPC. | `TestUpdateTask` |
| **Sandbox terminal** | bash / read_file / write_file / edit_file run in /workspace inside the hardened pod (the security boundary). git + ca-certs in image. Bound per-agent (not always-on). | `test_exectools`; e2e bash in pod, git 2.47 |
| **Loop rename** | Work -> Loop everywhere (DB works->loops + work_tasks->loop_tasks via ALTER, data kept; Go/API /loops; UI loops.html). | /loops 200, /works 404 |
| **Loop prompt (env)** | Base loop system prompt = org setting (org_settings.loop_prompt, default Ralph). Launcher injects LOOP_PROMPT env per container; worker prepends to system prompt. Edited in /governance. | pod LOOP_PROMPT env |

UI pages now: `/` (live + agent picker + 5-option gate + ask_user) · `/chat` · `/agents` (tools incl bash/file + MCP) · `/knowledge` · `/loops` · `/graph` · `/dashboard` · `/governance` (budget + mode + rules + loop prompt + report).

## REMAINING WORK (handoff — do in this order)

1. **aap CLI** — a CLI binary in the worker image wrapping platform gRPC ops
   (`aap kb search`, `aap task update`, `aap context`, ...). The agent shells out to it
   via bash. Move the gRPC tools (search_kb/update_task) behind the CLI. Integration
   surface between platform and worker.
2. **Skills** — skill = prompt fragment + optional scripts/resources materialized into
   /workspace. USER-authored + SYSTEM skills. Tables: `skills`, `skill_tools` (or just
   scripts), `agent_skills` (binding, like MCP/knowledge). GetAgent resolves skills ->
   inject prompt + materialize scripts at startup. **Workspace skill-driven**: a skill
   with `needs_repo` -> clone repo_url into /workspace (git creds via k8s Secret). UI:
   skill builder + bind to agent. Security: the sandbox pod is the boundary -> keep light
   (no heavy managed-tool wrappers; real exec/git allowed).
3. **pre-warm pool** — Deployment of N idle workers (WAIT_FOR_ASSIGNMENT mode): start
   without a session, register on the gRPC stream, block. POST /sessions -> if a warm
   worker is free, push Assign{session_id,task,agent_id...} down its stream (no Job create);
   worker runs, exits; Deployment replenishes (Agones-style buffer). Fallback: create a
   Job when pool empty. Eliminates cold start.

## How to run (handoff)

```bash
docker start aap-pg aap-redis aap-registry
bash scripts/dev_up.sh     # builds+loads worker image, starts stub LLM+MCP + control plane (k8s launch)
# http://localhost:8080  (gate testing: /governance -> permission_mode=ask)
```
When worker code changes: `bash scripts/load_image.sh` (ctr import into Docker Desktop k8s node).
When control-plane changes: rebuild `go build -o /tmp/aapcp ./cmd/server` + restart (kill 8080/9090 first).
Keyless: stub LLM calls the agent's first tool (or ask_user when task says "ask", or bash with a real command).
Real LLM: bring up litellm/docker-compose.yml with a key, set LITELLM_URL, pick model per agent.

## Skill system + aap CLI + warm pool — DONE (commit 2fa499b)

| Area | What | Verify |
|---|---|---|
| **aap CLI** | `worker/aapcli.py` on PATH (non-root); `aap kb search` (RAG over bound KBs), `aap task update` (loop outcome), `aap context`. Unary gRPC wrapper; agent shells out via bash. Default loop prompt advertises it. | in-pod: 3 subcommands reach CP |
| **Skills** | skills/agent_skills tables; `/skills.html` builder (name/prompt/scripts); bound like MCP/knowledge. GetAgent resolves over gRPC; worker appends each skill prompt + materializes script files into /workspace (path-traversal-guarded). | bound skill's script lands at /workspace/scripts/* |
| **Warm pool** | `internal/pool` + Register RPC. Idle workers (`deploy/worker-pool.yaml`, WAIT_FOR_ASSIGNMENT) block until assigned; POST /sessions assigns to pool (no Job) else falls back to Job. Worker runs one session, exits, Deployment re-registers → self-replenishing. | 2 warm workers; session "worker":"pool", no Job, TaskCompleted |

Fixed along the way: Work→Loop rename had renamed the worker mount /workspace→/loopspace
(broke sandbox terminal + skills) — restored. Security review fixes: skill-script path
traversal guard + skills.html path XSS escape.

All four of the user's planned items (Loop rename, aap CLI, skills, pre-warm pool) are complete.
