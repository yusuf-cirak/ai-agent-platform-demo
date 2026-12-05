# AAOP — Autonomous AI Agent Platform

Build AI agents in a web UI, run each session in an ephemeral Kubernetes worker, watch every step live, and step in when needed. Works with any LLM provider through LiteLLM.

![Architecture](docs/architecture/architecture.png)

## Highlights

- **Ephemeral runtime**: one worker per session, taken from a warm pool or launched as a Kubernetes Job.
- **Event-sourced**: every step is an event, used for live view, audit, replay and crash resume.
- **Human in the loop**: permission modes and rules, approve or reject, `ask_user`, mid-run intervention.
- **Agent building blocks**: skills, knowledge bases (pgvector), connectors, sandboxed bash and file tools.
- **Multi-agent loops**: task DAGs, plus cron and connector triggers.
- **Subagents and planning**: `delegate` to child agents, todo progress, parallel read-only tools.
- **Web and files**: search (runs on the control plane), page fetch, optional browser, image and PDF input.
- **Governance**: budgets, guardrails, bring-your-own provider keys.

## Session flow

```mermaid
sequenceDiagram
    actor U as User
    participant W as Web app
    participant C as Control plane (Go)
    participant A as Worker pod (Python)
    participant L as LiteLLM
    participant D as Postgres / Redis

    U->>W: Start session
    W->>C: POST session (HTTPS)
    C->>A: Assign warm pod or create Job
    A->>C: Open gRPC stream, fetch agent config
    loop Until done
        A->>L: Chat completion with tools
        L-->>A: Answer or tool calls
        A->>A: Permission gate, run tools
        A->>C: Events
        C->>D: Persist and publish
        C-->>W: Live updates (SSE)
        U->>W: Approve, reject or intervene
        W->>C: Control request
        C-->>A: Command on the same stream
    end
```

## Agentic loop

![Agentic loop](docs/architecture/agentic-loop.png)

## Repository layout

| Path | Contents |
|---|---|
| `apps/api` | Go control plane: HTTP API, gRPC runtime service, scheduler, triggers, k8s launcher |
| `apps/web` | React + Vite web app |
| `apps/worker` | Python agent runtime |
| `packages/proto` | gRPC contract shared by Go and Python |
| `packages/connectors` | Connector manifests |
| `infra/litellm`, `infra/deploy` | LLM proxy config, Kubernetes manifests |

## Development

Prerequisites: Go 1.25, Python 3.13, Node 22 with pnpm, Docker Desktop with Kubernetes enabled, [Tilt](https://tilt.dev). `task` is optional.

1. Run `pnpm install`.
2. Put your provider keys in `infra/litellm/.env`.
3. Run `tilt up`.

The default dev setup disables authentication. Never use it in production.

| Command | Purpose |
|---|---|
| `task build` | Build the cockpit and the API |
| `task test` | Run Go and Python tests |
| `task proto` | Regenerate gRPC stubs |
| `task eval-gate` | Eval regression gate for CI: runs the eval cases against a running stack and exits non-zero when a score drops below `evals/baseline.json` (`task eval-gate -- --update-baseline` records one) |

## Worker configuration

Set these on the control plane; unless marked "control plane only", it forwards them to every worker pod (warm-pool pods read them from `infra/deploy/worker-pool.yaml`).

| Variable | Purpose |
|---|---|
| `TAVILY_API_KEY` | Control plane only, never sent to pods. Enables the `search` tool via Tavily; the control plane runs the search for the worker (gRPC `Search`) |
| `SEARXNG_URL` | Control plane only. Enables `search` via a self-hosted SearXNG (reachable from the control plane) when no Tavily key is set |
| `MAX_TURNS` | Max agent turns in task mode (default 50; chat sessions keep 100) |
| `STUCK_REPEAT` | Stop a session after this many identical consecutive tool-call turns (default 4, 0 = off) |
| `TOKEN_BUDGET` | Stop a session once it has used this many tokens (default 2000000, 0 = unlimited) |
| `DELEGATE_MAX_DEPTH`, `DELEGATE_MAX_CHILDREN`, `DELEGATE_TIMEOUT` | Control plane only. Subagent (`delegate` tool) limits: nesting depth (default 2), children per session (8), wait timeout (`15m`) |
| `TOOL_OUTPUT_MAX_CHARS` | Tool results longer than this (default 20000) are saved to `.tool-outputs/` in the workspace; the model gets a head excerpt and the path |
| `TOOL_SEARCH_THRESHOLD` | With more tools than this (default 30), connector tool schemas are not sent every turn; the agent loads them on demand with `tool_search` |
| `WORKER_WORKSPACE_PVC` | Control plane only. Size (e.g. `1Gi`) of a per-session PVC for `/workspace`, so files survive a pod crash and suspend/resume. Unset = `emptyDir` (lost with the pod). Needs a default StorageClass and PVC create/delete rights; the claim is deleted when the session ends |
| `WORKSPACE_PVC_TTL` | Control plane only. Workspace claims of sessions that never came back (suspended and not resumed, or crashed with no Job left) are deleted after this long without activity (default `168h`). Claims of ended sessions go at once; only claims the launcher created are touched |
| `CHAT_AGENT_TTL` | Control plane only. Hidden per-chat agents are deleted this long (default `168h`) after their last session ended; never while a session can still run or resume |
| `JANITOR_INTERVAL` | Control plane only. How often the two cleanups above run (default `1h`, and once at start) |
| `GRADE_MAX_PER_SESSION` | Control plane only. Max rubric-grading (judge LLM) calls one session may make (default 20) |

Without `TAVILY_API_KEY` or `SEARXNG_URL`, `search` is not offered. `search` is auto-allowed in `ask`/`readonly` mode (queries are capped at 400 characters). `web_fetch` (page reading) is always available and SSRF-guarded, but a GET to an arbitrary URL can carry data out, so it is gated like `http_request`: it asks for approval in `ask` and `readonly` mode. Under the worker NetworkPolicy, public web egress is opt-in: apply `infra/deploy/worker-networkpolicy-web.yaml`.

The `browser` tool (headless Chromium, for JavaScript-heavy pages) is optional and off by default: it is offered only when the worker image has `playwright` and Chromium installed (`pip install playwright && playwright install chromium`); every request it makes passes the same SSRF guard and leaves through a local proxy that connects only to the address the guard checked.

Chat messages — the first one included — can carry up to 4 images (PNG, JPEG, GIF, WebP) or PDFs, 5 MB in total; they need a model that accepts that input.

`task eval-gate` logs in with `EVAL_EMAIL` / `EVAL_PASSWORD` when set (not needed with `AUTH_DISABLED=1`).

## Updating the diagram

Edit `docs/architecture/architecture.html`, then export it:

```bash
chrome --headless=new --hide-scrollbars --force-device-scale-factor=2 --window-size=1800,1100 \
  --screenshot="$PWD/docs/architecture/architecture.png" "file://$PWD/docs/architecture/architecture.html"
```
