# AAOP — Autonomous AI Organization Platform

Built ON the ephemeral agent runtime (see [PLAN.md](PLAN.md), [PROGRESS.md](PROGRESS.md)).
Users build agents in a UI (model, prompt, tools, knowledge), run them, watch every step
live, intervene, and observe cost — with the runtime unchanged underneath.

## Core insight (simplification thesis)

The vision lists ~15 "systems" (knowledge, tools, sessions, trace, event-sourcing,
override, execution graph, reporting, analytics, governance…). Most are **views / thin
layers over two cores we already have**:

1. **Event store** (Postgres, append-only) — trace, replay, audit, execution graph,
   analytics, reporting, override all DERIVE from it. One write path, many read-models.
2. **Ephemeral worker runtime** — execution, intervention, resume, k8s lifecycle.

So: **don't build 15 services.** The architecture stays **1 Go control plane + 1 Python
worker + Postgres/pgvector + Redis + plain embedded UI**. Everything else = tables,
modules, read-models. One database for all (config + events + knowledge + analytics).

## Decisions

- **Frontend:** plain HTML/CSS/JS, embedded + served from the control plane (no SPA).
- **Tenancy:** `org_id` on every table now; real auth/RBAC later (single DefaultOrg for now).
- **LLM:** worker uses the **OpenAI SDK pointed at the LiteLLM proxy** → 100+ models, per-
  agent `model` selects the LiteLLM model_name. ONE tool-calling loop. `MockLLM` for keyless
  dev. Embeddings via the same proxy (`EMBED_DIM=1536`; mock dev = 16).
- **Worker ↔ control plane is fully gRPC:** event stream (bidi) + `GetAgent` + `SearchKnowledge`
  (unary) on one channel. The worker's only HTTP is to the LLM (LiteLLM, an external service).
  REST/WS stay for the browser UI + external clients.

## Architecture

- **Agent = a config row**, not a service. Becomes a process (worker pod) only when a
  session starts. Tools / MCP / knowledge are **bindings** the worker loads at startup.
- **Worker is generic**; agent config makes it specific. Tools run through the existing
  gated dispatch → approval + audit (events) for free, including MCP and `search_kb`.
- **RAG = built-in `search_kb` tool** over pgvector, scoped by the agent's bound KBs.
- **Real agent loop:** `messages[] → chat.completions(model, tools) → if tool_calls: gated
  dispatch → tool results → repeat → final answer`. Chat mode waits for the next user
  message after a final answer (idle-timeout → end).
- **Multi-agent (Phase B):** Work → `work_tasks` DAG → scheduler launches a worker per task
  when deps met. No separate orchestration engine.
- **Graph / analytics / reporting = read-models** over `events` (+ `work_tasks`), on demand.
- **Governance (Phase C) = `org_id` everywhere + roles + policy + cost check**, not a service.

## Data model (Postgres, all carry org_id)

- `organizations`, `users`
- `agents` + `agent_tools` / `agent_knowledge` / `agent_mcp_servers` (bindings)
- `tools`, `mcp_servers`
- `knowledge_bases`, `knowledge_docs`, `knowledge_chunks` (vector + HNSW)
- `works`, `work_tasks` (DAG)
- runtime: `sessions` (+ org_id/agent_id/work_task_id), `events`, `interventions`, `memory`

## gRPC surface (worker-facing)

```
service Runtime {
  rpc Session(stream Event) returns (stream Command);   // events up / commands down
  rpc GetAgent(GetAgentRequest) returns (AgentConfig);  // startup config
  rpc SearchKnowledge(SearchKnowledgeRequest) returns (SearchKnowledgeResponse); // RAG
}
```

## Phases

- **A — single-agent vertical (DONE):** A1 data model · A2 agent builder · A3 knowledge/RAG ·
  A4 real LLM tool-calling (fully gRPC) · A5 multi-turn chat · A6 observability dashboard.
- **B — multi-agent + graph (B1-B3 DONE):** B1 MCP tools · B2 Work DAG + scheduler ·
  B3 execution graph + time-travel + fork. (B4 replay/rollback: deferred.)
- **C — governance + autonomy (DONE):** cost budgets (402 over-budget) · gate_all approval
  policy · autonomous reporting (`POST /report`). (Auth/RBAC + secrets: deferred.)

## Provider-agnostic by design (the actual goal)

The point is **remote agentic development with ANY provider key** — not Claude
specifically. The worker talks OpenAI-protocol to the LiteLLM proxy, which routes to
100+ models (Gemini, GPT, Claude, Mistral, Groq, local Ollama…). To use a provider:
add it to `litellm/config.yaml` with its key env, then set the agent's `model` field to
that model_name in `/agents.html`. **Zero code changes.**

- Tool-calling (the agentic loop) works on any model that supports function calling —
  Gemini, GPT, Claude, Groq-Llama, etc. Some local models don't; those degrade to
  no-tool answers.
- Embeddings (RAG) also go through the proxy; set `EMBED_DIM` to the embedder's dim
  (OpenAI `text-embedding-3-small` = 1536, Gemini `text-embedding-004` = 768).

## Run (with a real LLM — any provider)

```bash
# drop ANY provider key(s) you have:
GEMINI_API_KEY=... docker compose -f litellm/docker-compose.yml up -d
# control plane: LITELLM_URL=http://localhost:4000  EMBED_DIM=1536  (+ usual DATABASE_URL/REDIS_ADDR)
# build an agent at /agents.html (model = gemini), add knowledge, chat, watch /dashboard.html
```

Keyless dev: omit `LITELLM_URL` (MockLLM) or point it at `scripts/stub_openai.py`.
