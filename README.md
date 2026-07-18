# AAOP (working name)

Autonomous AI agent organization platform. Monorepo.

## Layout
- `apps/api` — Go backend (HTTP API + gRPC runtimesvc + k8s launcher + triggers); serves the cockpit UI.
- `apps/worker` — ephemeral Python agent runtime.
- `packages/proto` — shared gRPC contract (Go + Python stubs generated from here).
- `packages/connectors` — connector manifests.
- `infra/litellm`, `infra/deploy` — LLM proxy config + k8s/compose.

## Dev
Prereqs: Go 1.25, Python 3.13, Node 22 + pnpm, Docker + kind, `task`.
- `task build` — build api + cockpit
- `task test` — test api + worker
- `task cockpit` — cockpit dev server
- `task proto` — regenerate proto stubs

Start datastores: `docker start aap-pg aap-redis`.
