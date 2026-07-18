# Monorepo Restructure — Design Spec

**Date:** 2026-07-18
**Status:** approved-pending-review
**Sub-project:** #1 of the productization program (structure + tooling). Enables CI/CD,
deploy, hardening, docs slices that follow.

## Goal

Turn the demo's flat top-level directories into a clean monorepo: two applications
(`api`, `worker`) plus shared packages and infra, with root-level workspace tooling.
No behavior change — same binaries, same runtime — only structure, build ergonomics, and
API route namespacing.

Working product name stays **AAOP** (Go module `aapcp`); a real name rename is a separate
later step, so this restructure must not bake the name into hard-to-change places.

## Decisions (locked)

1. **Modular monolith.** The backend stays ONE Go binary (HTTP API + gRPC runtimesvc +
   k8s launcher + triggers). No api/orchestrator split.
2. **Two apps only:** `api` (the backend, was `control-plane/`) and `worker`. The cockpit
   frontend lives *inside* the api app and is served by it.
3. **Worker↔control-plane transport stays gRPC** (runtimesvc :9090 — GetAgent, IngestEvent,
   GetHistory, Recall). Unchanged.
4. **Route namespacing on the single api:**
   - `/api/*` — product API (cockpit + external consumers).
   - `/api/control-plane/*` — the internal orchestration / worker-exchange HTTP surface
     (reserved; today minimal since worker↔CP is gRPC — e.g. worker health/registration,
     launch callbacks land here as they appear).
   - `/hooks/*` (external webhooks) and `/oauth/*/callback` stay top-level public (neither
     product-API nor worker-exchange).
5. **Tooling:** single Go module `aapcp` (dir moves, module path unchanged → low churn);
   pnpm workspace for JS; `Taskfile.yml` as the cross-platform root task runner; `go.work`
   at root for editor + future modules.

## Target layout

```
aaop/
├── apps/
│   ├── api/                    # was control-plane/ — the single backend, name "api"
│   │   ├── cmd/server/
│   │   ├── internal/           # api, store, runtimesvc, k8s, triggers, ws, bus, pb...
│   │   ├── web/
│   │   │   ├── cockpit/        # was cockpit/ — React source; api serves the build
│   │   │   └── legacy/         # was control-plane/web/*.html — kept until cockpit supersedes
│   │   ├── go.mod              # module stays `aapcp`
│   │   └── Dockerfile
│   └── worker/                 # was worker/ — Python runtime (unchanged internals)
│       └── Dockerfile
├── packages/
│   ├── proto/                  # was proto/ — source .proto + gen; stubs generated into each app
│   └── connectors/             # was connectors/ — manifests + THIRD_PARTY_LICENSES
├── infra/
│   ├── litellm/                # was litellm/
│   └── deploy/                 # was deploy/ — k8s, compose
├── db/                         # unchanged
├── scripts/                    # dev_up, load_image, live_e2e... — paths updated
├── docs/
├── go.work                     # -> apps/api
├── pnpm-workspace.yaml         # -> apps/api/web/cockpit
├── Taskfile.yml                # dev, build, test, proto, image, lint
└── README.md
```

## Components / what moves

| From | To | Notes |
|------|----|----|
| `control-plane/` | `apps/api/` | Go module path `aapcp` unchanged (go.mod moves with it) |
| `control-plane/web/*.html` | `apps/api/web/legacy/` | embed path in `web.go` updated |
| `cockpit/` | `apps/api/web/cockpit/` | Vite base + `//go:embed` of the built assets |
| `worker/` | `apps/worker/` | internals untouched |
| `proto/` | `packages/proto/` | `task proto` regenerates into apps |
| `connectors/` | `packages/connectors/` | loader dirs (`CONNECTOR_MANIFESTS_DIR` / relative) + `load_image.sh` staging updated |
| `litellm/` | `infra/litellm/` | compose paths |
| `deploy/` | `infra/deploy/` | manifest paths |

## Data flow (unchanged)

Cockpit → `/api/*` (cookie, same-origin) → api. Worker ⇄ api via gRPC (:9090, mTLS+token).
api launches workers via k8s. LiteLLM proxy for LLM+embeddings. No flow changes — only the
product HTTP routes gain the `/api` prefix.

## Route namespacing (phase 3)

Every product route gains `/api`: `/agents`→`/api/agents`, `/dashboard`→`/api/dashboard`,
`/connectors`→`/api/connectors`, `/auth/*`→`/api/auth/*`, `/reports/*`→`/api/reports/*`, etc.
Consumers updated in lockstep:
- Go: one place — the mux registration in `internal/api/api.go` (prefix helper).
- cockpit: `src/lib/api.ts` base + `vite.config.ts` proxy (one prefix).
- legacy html: fetch calls (sweep).
`/hooks/*`, `/oauth/*/callback`, `/healthz` stay unprefixed (public/infra).

## Migration approach

Branch `restructure/monorepo`. Phased, each phase builds+tests green before the next:

- **P1 — tooling scaffolding:** add `go.work`, `pnpm-workspace.yaml`, `Taskfile.yml`,
  root `README.md` at current paths; prove `task build`/`task test` wrap the existing dirs.
- **P2 — directory moves:** `git mv` per the table; fix every path ref (Dockerfiles,
  `scripts/*.sh`, `infra/deploy/*`, embed paths, connector loader dirs, proto gen out-paths,
  go.work, pnpm-workspace). `task build` + `task test` (Go + worker) green.
- **P3 — cockpit-in-api:** move cockpit under `apps/api/web/cockpit`; embed its build output
  and serve it at **`/cockpit`** (legacy html stays at `/*.html` at root during transition,
  so current UI + bookmarks keep working); vite dev proxy → api. `pnpm build` green; api
  serves cockpit at `/cockpit`.
- **P4 — route namespacing:** `/api/*` + `/api/control-plane/*`; update Go mux, cockpit
  client+proxy, legacy html. Live-verify: cockpit loads + binds; old html works; worker
  gRPC unaffected; `/hooks`,`/oauth` still public.

Each phase = one commit. Merge `--no-ff` when P1–P4 green.

## Testing / verification

- `task build` (Go `go build ./...` in apps/api + `pnpm build` in cockpit) + `task test`
  (Go `go test ./...` + worker pytest) green after every phase.
- Post-move smoke: boot api against pg/redis, `curl /healthz`, login, `GET /api/dashboard`,
  cockpit dev server binds through the proxy, worker image rebuilds with connectors bundled.
- No new tests needed — this is a move; existing suites are the regression net.

## Out of scope (explicit)

- Product name rename (later; keep `aapcp`/AAOP placeholders).
- api/orchestrator service split (chose monolith).
- gRPC→HTTP unification of worker↔CP (separate slice).
- Legacy `web/*.html` retirement (kept until cockpit supersedes).
- CI/CD, deploy hardening, observability — later sub-projects #2–#6.

## Risks

- **Path-ref misses** (Dockerfiles, load_image.sh staging, embed dirs, connector loader) —
  caught by per-phase build+image rebuild + the live smoke.
- **Route prefix breaks a consumer** — mitigated by doing P4 last, in lockstep, with a live
  cockpit+legacy smoke before merge.
- **go.work confusing single-module builds** — keep it minimal (one `use ./apps/api`).
