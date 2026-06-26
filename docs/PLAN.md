# Design / Plan

## Context

Need an agent runtime demo. Model: League of Legends / GameLift — each session runs as
an **ephemeral worker** in its own Kubernetes pod, streams every step to an always-on
control-plane API, and dies when done. Goals:

1. See every step (plan, tool call, result) live.
2. Intervene on a running session via API (human-in-the-loop): pause / resume / cancel /
   inject message / approve-or-reject tool calls.
3. Multiple web/mobile viewers join a live session; one controller at a time intervenes.
4. After a session, its data is in Postgres (event source of truth) and pgvector
   (semantic memory), and is searchable.

The worker's contract is the user-supplied "kagent" system prompt: it emits structured
events and "full execution can be replayed from events" → **event sourcing**.

## Decisions

- **Control plane:** Go — gRPC bidi server (workers) + REST + WebSocket hub (viewers) +
  client-go Job launcher. Module `aapcp`.
- **Worker:** Python — the kagent loop. Runs once per session, then exits.
- **Worker ↔ control plane:** gRPC bidi stream `Session(stream Event) → (stream Command)`.
  Events up, intervention commands down, one stream.
- **Viewers ↔ control plane:** WebSocket. Many viewers, one controller (per-session
  controller-lock). Lock holder's interventions accepted; others read-only.
- **3-tier persist:**
  1. Worker-local **Limbo** (Turso, Rust-SQLite) — local-first; survives CP disconnect,
     resync by seq on reconnect. (No sqlite fallback — limbo only.)
  2. **Postgres** — durable event store (source of truth, replay, backfill) + pgvector memory.
  3. **Redis Streams** — live fan-out, many viewers, reconnect-by-id, short TTL hot window.
- **Observability:** app-level OpenTelemetry (span per tool/LLM/step). LiteLLM proxy as
  the single LLM/embedding gateway (token/cost/latency + gate point).
- **LLM:** LiteLLM proxy → Claude (haiku) + embeddings. Mock LLM for keyless dev.
- **Environment:** Docker Desktop Kubernetes for worker pods; control plane + datastores
  on host (hybrid). See ../docs/GOTCHAS.md.

## Event model (kagent)

`TaskStarted · PlanCreated · StepCompleted · ToolRequested · ToolExecuted ·
HumanIntervention · TaskCompleted · TaskFailed · StoreMemory`. Each is appended to the
event store; `(session_id, seq)` is dense, monotonic, idempotent.

## Data model (Postgres)

- `sessions(id, work_id, task, status, pod_name, created_at, ended_at)`
- `events(session_id, seq, type, payload jsonb, ts)` — append-only, PK `(session_id, seq)`
- `interventions(id, session_id, kind, payload, status, created_at)` — audit
- `memory(id, session_id, content, embedding vector(EMBED_DIM), metadata, ts)` — HNSW cosine
- Worker-local Limbo: `local_events(seq, type, payload, ts, shipped)`
- Redis: `session:{id}:events` stream

## Session lifecycle

1. `POST /sessions {task}` → CP writes pending session, launches a k8s **Job** (env:
   SESSION_ID, WORK_ID, TASK, CONTROL_PLANE_ADDR, GATE, STEP_DELAY, optional LITELLM_URL).
2. Worker pod starts → opens gRPC stream → `TaskStarted`.
3. Loop: `PlanCreated` → per step: optional `ToolRequested` (if gated, block for
   `approve_tool`) → `ToolExecuted` → `StepCompleted`. Each event: LocalStore first, then
   stream up; OTel span; LLM via LiteLLM proxy.
4. CP persists each event to Postgres + XADD to Redis → WS hub fans out to all viewers.
5. Viewer joins `WS /sessions/{id}/watch?last_seq=N` → Postgres backfill + Redis tail
   (seq-dedup). With controller-lock → may intervene → CP sends Command down the stream →
   worker reacts → `HumanIntervention` flows back to all viewers.
6. End: worker `StoreMemory` (content + embedding) → CP writes pgvector → `TaskCompleted`
   → worker exits, pod Completed. CP persists terminal event, then **reaps** the Job
   (no TTL auto-clean — reap only after data durable).
7. `POST /memory/search {query}` → embed query → pgvector ANN → similar past sessions.

## Phase order (build sequence)

1 Core loop (no k8s) · 1.5 LocalStore · 2 Control plane + event store · 3 Worker↔CP gRPC ·
4 Redis fan-out + WS + controller-lock + backfill · 5 Human-in-the-loop + UI ·
6 Containerize + k8s Job + reap · 7 pgvector memory + recall · 8 OTel + UI search +
LiteLLM. All complete — see PROGRESS.md.

## Out of scope / future

Agones pre-warm pool, OTLP export to Langfuse/Tempo, in-cluster control plane + RBAC,
controller takeover + auth, provable at-least-once delivery (ack stream). See PROGRESS.md.
