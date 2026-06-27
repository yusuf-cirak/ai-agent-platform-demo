# Positioning & landscape — where this fits, what we do / don't

Honest read of the AI-agent sector and where this platform sits. For strategy +
marketing. Verdict up front: **the combination is differentiated and on-trend,
not a silly direction — but the space is crowded and we need a sharp wedge.**

## What we built (one platform)

Ephemeral, k8s-native agent **runtime** + a full agent **vertical** on top:
- Per-session worker = an ephemeral k8s Job (spins up, streams every step to a
  control plane, dies on finish, reaped only after data is persisted). "GameLift/
  League-of-Legends for AI agents." Horizontal scale = pod per agent/session.
- **Event-sourced**: every step is an append-only event → replay, time-travel,
  audit, live multi-viewer, mid-run intervention. The runtime is the source of truth.
- **Provider-agnostic** (any model via LiteLLM — Gemini/GPT/Claude/Groq/local), self-host.
- Agent builder (prompt/model/tools/knowledge/MCP) · RAG (pgvector) · MCP tools ·
  multi-agent Work DAG + scheduler · execution graph + time-travel + fork ·
  observability (token/cost) · governance (budget + Claude-Code-grade permission
  gate: modes, rules, risk, approve-scopes, reject-feedback, ask_user).

## The landscape (who does what)

| Category | Players | How we differ |
|---|---|---|
| **In-process agent frameworks** | LangGraph, CrewAI, AutoGen, LlamaIndex Workflows, OpenAI Agents SDK, Pydantic AI, Google ADK, Mastra | They're LIBRARIES you embed; they own the loop in one process. No ephemeral runtime, no multi-tenant control plane, no k8s lifecycle, no event-sourced replay, no live multi-viewer/intervention. We're the runtime they'd run *inside*. |
| **Agent runtime / infra** | Kagent (CNCF, k8s-native agents) · Temporal/Inngest/Restate (durable execution) · E2B/Modal/Daytona (agent sandboxes) | Kagent is the closest peer (agents as k8s resources) but less of a product vertical. Temporal-class = durable workflow replay (we share the DNA) but general-purpose, no LLM/RAG/gate. Sandboxes = ephemeral compute only; we add the control plane + agent semantics. |
| **Managed cloud agent runtimes** | AWS Bedrock AgentCore · Azure AI Foundry Agent Service · Google Vertex Agent Engine | Closed, cloud-locked, provider-tied. We're self-host, provider-agnostic, own-your-data. |
| **Agent builders / low-code** | Dify, Flowise, Langflow, n8n, Relevance AI, Lindy, Sim Studio | We overlap on the builder + RAG + tools UI, but they're mostly single-process SaaS. We add ephemeral-k8s + event-sourcing + self-host + a real ops model. |
| **Observability / eval** | LangSmith, Langfuse, Arize Phoenix, Helicone, Braintrust | We have OTel + event trace + cost dashboard (overlap); they're deeper on eval/datasets/scoring. Complementary (we can export OTel to them). |
| **LLM gateways** | LiteLLM, OpenRouter, Portkey, Cloudflare AI Gateway | We *use* LiteLLM. Not competing. |
| **Human-in-the-loop / approvals** | Claude Code permissions, HumanLayer, Inngest AgentKit | We modeled the gate on Claude Code and brought it into a multi-tenant platform with live multi-viewer + ask_user. |

## What we do WELL (differentiators)

1. **Runtime + ops model others lack** — ephemeral pod-per-session, reap-after-persist,
   horizontal scale, k8s-native. Frameworks are in-process; SaaS builders hide infra.
2. **Event-sourced everything** — replay, time-travel, audit, live multi-viewer,
   intervention all fall out of one append-only log. Rare combination.
3. **First-class human-in-the-loop** — Claude-Code-grade permission gate (modes,
   glob rules, risk, approve-scopes, reject-with-feedback, ask_user) across a whole org.
4. **Provider-agnostic + self-host** — any key, your k8s, your data (vs cloud-locked).
5. **Owns RAG + tools natively** — identical behavior across providers (vs Assistants/
   Vertex pushing retrieval+tools server-side and locking you in).
6. **On-trend standards** — MCP for tools, OTel for traces, LiteLLM gateway, pgvector.

## What we DON'T do (honest gaps)

- **No auth/RBAC enforcement yet** — schema is multi-tenant, enforcement is the gap.
- **No durable-execution guarantees** like Temporal — no automatic cross-crash retry/
  compensation/checkpoint-replay yet (B4 deferred). A worker/CP crash mid-run isn't
  resumed; resync is best-effort.
- **Linear tool-calling loop** — no complex branching/reflection graphs (LangGraph
  stronger there). Pluggable "brain" is a design note, not built.
- **No eval/test harness** — no datasets, scoring, regression evals (vs LangSmith/Braintrust).
- **Thin context mgmt** — budget-trim only; no LLM summarization, no auto cross-session
  memory injection, no prompt caching.
- **Weak isolation/security** — workers call arbitrary MCP/tools without strong sandboxing;
  no secrets store, no egress policy, no SSRF allow-listing beyond basics.
- **No HA** — single control-plane instance; no leader election / failover.
- **No managed cloud offering** — self-host only (could be a pro, could be a barrier).
- **Mobile UI not built** — protocol is mobile-ready (gRPC/WS + structured events), app pending.

## Are we in a silly direction? — No.

The sector is converging on exactly these themes: agents-as-infrastructure (CNCF/
kagent), durable/replayable execution (Temporal), human-in-the-loop + approvals
(Claude Code/HumanLayer), MCP tools, provider gateways, self-host + data ownership.
We hit all of them in one integrated runtime — which most competitors do only in
pieces (a framework, OR a builder, OR an observability tool, OR a gateway).

**The risk is scope, not direction.** Competing with frameworks AND builders AND
platforms at once dilutes the story. The sharp wedge: **"the self-hostable, k8s-native,
event-sourced agent RUNTIME with first-class human-in-the-loop — bring any model, own
your data."** Sell the ops/runtime/governance layer that in-process frameworks and
closed clouds can't give, not "another agent framework."

## Marketing angles

- "Run agents like game servers — ephemeral, observable, governable."
- "Every agent step is an event: replay it, audit it, intervene live."
- "Bring any model (any key). Run on your own Kubernetes. Own your data."
- "Claude-Code-grade approvals for your whole org's agents."
- "Watch your AI org work — live, multi-viewer, with a kill switch."

## Closest comparables to watch

Kagent (CNCF), Temporal+AI, Inngest AgentKit, HumanLayer, Dify, AWS AgentCore.
Differentiate on: self-host + event-sourced replay + live human-in-the-loop +
provider-agnostic, as one runtime.
