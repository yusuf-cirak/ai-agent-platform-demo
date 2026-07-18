# Monorepo Restructure Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Restructure the flat repo into a monorepo — two apps (`apps/api`, `apps/worker`) with cockpit inside api, shared `packages/`, `infra/`, and root workspace tooling (go.work, pnpm, Taskfile) — with `/api/*` + `/api/control-plane/*` route namespacing, no behavior change.

**Architecture:** Modular monolith. The Go backend stays ONE binary (module `aapcp`, unchanged — go.mod moves with its dir so import paths don't change). Cockpit is served by the api. Worker↔api stays gRPC. Migration is mechanical `git mv` + path-ref fixes, phased P1→P4, each phase build+test green before the next.

**Tech Stack:** Go 1.25, Python (worker), React/Vite (cockpit), pnpm, Taskfile (go-task), Docker + kind, Postgres/Redis.

**Branch:** Create `restructure/monorepo` FROM `cockpit-app` (cockpit lives only on that branch). Verify: `git branch --show-current` → `cockpit-app` before branching.

**Verification model:** This is a move-heavy plan; the "test" is the existing build + test suites going green after each change. `task build` = `go build ./...` in apps/api + `pnpm build` in cockpit; `task test` = `go test ./...` + worker `pytest`. The pass criterion for every phase is: both green + a smoke boot.

**Reference values (verified 2026-07-18):**
- Go module: `aapcp` (control-plane/go.mod), go 1.25.5, no replace/toolchain.
- Only Dockerfile: `worker/Dockerfile`. The api has NO Dockerfile yet (runs as a local `go build` binary) — none to move.
- Embeds: `control-plane/web/web.go` (`//go:embed` html), `control-plane/internal/store/store.go` (`//go:embed schema*.sql` — relative, moves cleanly).
- Deploy files: `deploy/{worker-networkpolicy.yaml,worker-pool.yaml,HARDENING.md}`.
- Scripts with paths: `scripts/{dev_up.sh,dev_up_live.sh,e2e_intervene.sh,gen_certs.sh,load_image.sh,stub_connector.py}`.
- Connector manifest loaders: `worker/worker/connectors.py` `_MANIFEST_DIRS`, `control-plane/internal/api/connectors_catalog.go` `manifestDirs()`.
- Postgres/Redis dev: `docker start aap-pg aap-redis`; `DATABASE_URL=postgres://aap:aap@localhost:5432/aap?sslmode=disable`, `REDIS_ADDR=localhost:6379`.

---

## Task 0: Branch

- [ ] **Step 1: Branch from cockpit-app**

Run:
```bash
cd "D:/Yazılım/projects/ai-agent-platform-demo"
git branch --show-current   # expect: cockpit-app
git checkout -b restructure/monorepo
```
Expected: `Switched to a new branch 'restructure/monorepo'`.

---

## Task 1 (P1): Root tooling scaffolding (paths unchanged)

Add root tooling that wraps the CURRENT directories, so `task build`/`task test` work before any move. This isolates "does the tooling work" from "did the move break paths".

**Files:**
- Create: `go.work`, `pnpm-workspace.yaml`, `Taskfile.yml`, `README.md`

- [ ] **Step 1: Verify go-task is installed**

Run: `task --version`
Expected: a version (e.g. `Task version: v3.x`). If missing: `winget install Task.Task` (or `go install github.com/go-task/task/v3/cmd/task@latest`) and retry. Do not proceed until it prints a version.

- [ ] **Step 2: Create `go.work` (points at current control-plane dir)**

`go.work`:
```
go 1.25.5

use ./control-plane
```

- [ ] **Step 3: Create `pnpm-workspace.yaml` (points at current cockpit dir)**

`pnpm-workspace.yaml`:
```yaml
packages:
  - cockpit
```

- [ ] **Step 4: Create `Taskfile.yml` (wraps current paths)**

`Taskfile.yml`:
```yaml
version: "3"

vars:
  API_DIR: control-plane
  WORKER_DIR: worker
  COCKPIT_DIR: cockpit

tasks:
  build:
    desc: Build api (Go) + cockpit (Vite)
    cmds:
      - cd {{.API_DIR}} && go build ./...
      - cd {{.COCKPIT_DIR}} && pnpm build

  test:
    desc: Test api (Go) + worker (pytest)
    cmds:
      - cd {{.API_DIR}} && go test ./...
      - cd {{.WORKER_DIR}} && python -m pytest tests/ -q --ignore=tests/test_store.py

  api:
    desc: Build the api server binary to ./bin
    cmds:
      - cd {{.API_DIR}} && go build -o ../bin/aapcp ./cmd/server

  cockpit:
    desc: Cockpit dev server
    dir: "{{.COCKPIT_DIR}}"
    cmds:
      - pnpm dev

  image:
    desc: Rebuild + load the worker image into kind
    cmds:
      - bash scripts/load_image.sh

  proto:
    desc: Regenerate proto stubs (Go + Python) from packages/proto
    cmds:
      - 'protoc -I proto --go_out=control-plane --go_opt=module=aapcp --go-grpc_out=control-plane --go-grpc_opt=module=aapcp proto/runtime.proto'
      - 'python -m grpc_tools.protoc -I proto --python_out=worker/worker/pb --grpc_python_out=worker/worker/pb proto/runtime.proto'
      - "sed -i 's/^import runtime_pb2 as runtime__pb2/from . import runtime_pb2 as runtime__pb2/' worker/worker/pb/runtime_pb2_grpc.py"
```

- [ ] **Step 5: Create a minimal `README.md`**

`README.md`:
```markdown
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
```

- [ ] **Step 6: Verify the tooling wraps the current tree**

Run: `task build && task test`
Expected: Go builds, cockpit `pnpm build` succeeds, Go tests `ok`, worker pytest passes (55 passed). If cockpit deps aren't installed: `cd cockpit && pnpm install` first.

- [ ] **Step 7: Commit**

```bash
git add go.work pnpm-workspace.yaml Taskfile.yml README.md
git commit -m "build(monorepo): P1 root tooling — go.work, pnpm workspace, Taskfile (paths unchanged)"
```

---

## Task 2 (P2): Move directories + fix path refs

Move dirs to the target layout and fix EVERY path reference. Split into small commits per move-group so a break is bisectable.

### Task 2a: apps/ moves (api + worker)

**Files:**
- Move: `control-plane/` → `apps/api/`, `worker/` → `apps/worker/`
- Modify: `go.work`, `Taskfile.yml`, `pnpm-workspace.yaml` (path vars)

- [ ] **Step 1: git mv the two app dirs**

```bash
mkdir -p apps
git mv control-plane apps/api
git mv worker apps/worker
```

- [ ] **Step 2: Update `go.work`**

Change `use ./control-plane` → `use ./apps/api`.

- [ ] **Step 3: Update `Taskfile.yml` vars**

```yaml
vars:
  API_DIR: apps/api
  WORKER_DIR: apps/worker
  COCKPIT_DIR: cockpit
```
And in the `proto` task, change `--go_out=control-plane` → `--go_out=apps/api`, and `--python_out=worker/worker/pb` → `--python_out=apps/worker/worker/pb` (and the sed path to `apps/worker/worker/pb/...`), and `-I proto` stays for now (proto moves in 2c).

- [ ] **Step 4: Build the Go app (module path unchanged proves the move is clean)**

Run: `cd apps/api && go build ./... && cd ../..`
Expected: builds with no errors (module `aapcp`, imports `aapcp/internal/...` unchanged).

- [ ] **Step 5: Worker tests**

Run: `cd apps/worker && python -m pytest tests/ -q --ignore=tests/test_store.py && cd ../..`
Expected: 55 passed.

- [ ] **Step 6: Commit**

```bash
git add -A
git commit -m "refactor(monorepo): P2a move control-plane->apps/api, worker->apps/worker"
```

### Task 2b: packages/ moves (proto + connectors) + loader fixes

**Files:**
- Move: `proto/` → `packages/proto/`, `connectors/` → `packages/connectors/`
- Modify: `Taskfile.yml` (`-I proto` → `-I packages/proto`, `proto/runtime.proto` → `packages/proto/runtime.proto`), `apps/worker/worker/connectors.py` (`_MANIFEST_DIRS` dev fallback), `apps/api/internal/api/connectors_catalog.go` (`manifestDirs()`), `scripts/load_image.sh` (connectors staging path)

- [ ] **Step 1: git mv**

```bash
mkdir -p packages
git mv proto packages/proto
git mv connectors packages/connectors
```

- [ ] **Step 2: Fix worker manifest dev-fallback dirs**

In `apps/worker/worker/connectors.py`, replace the `_MANIFEST_DIRS` list's dev-fallback entries. New relative path from `apps/worker/worker/` to `packages/connectors/manifests` is `../../../packages/connectors/manifests`. Set:
```python
_MANIFEST_DIRS = [
    os.environ.get("CONNECTOR_MANIFESTS_DIR", ""),
    os.path.join(os.path.dirname(__file__), "manifests"),
    # image layout: package at /app/worker, manifests at /app/connectors/manifests (one ..)
    os.path.join(os.path.dirname(__file__), "..", "connectors", "manifests"),
    # dev layout: apps/worker/worker -> packages/connectors/manifests
    os.path.join(os.path.dirname(__file__), "..", "..", "..", "packages", "connectors", "manifests"),
]
```

- [ ] **Step 3: Fix Go manifest dirs**

In `apps/api/internal/api/connectors_catalog.go` `manifestDirs()`, update the relative fallbacks to the new location. The api dev-runs from `apps/api` (its go.mod dir) or repo root; cover both:
```go
func manifestDirs() []string {
	return []string{
		os.Getenv("CONNECTOR_MANIFESTS_DIR"),
		"packages/connectors/manifests",            // from repo root
		"../../packages/connectors/manifests",      // from apps/api
	}
}
```

- [ ] **Step 4: Fix `scripts/load_image.sh` connector staging**

The script `cp -r`'s the connectors dir into the worker build context before `docker build`. Update its connectors source path from `connectors/` (or `../connectors`) to `packages/connectors`. Read the script and change the staging source line accordingly; the worker Dockerfile `COPY connectors/ ./connectors/` line and staged path stay the same (it stages INTO `apps/worker/connectors` before build). Update the `cp` source to `packages/connectors` and the worker build context to `apps/worker`.

- [ ] **Step 5: Update Taskfile proto paths**

`-I proto` → `-I packages/proto`; `proto/runtime.proto` → `packages/proto/runtime.proto` (both protoc lines).

- [ ] **Step 6: Build + worker tests + a manifest-load smoke**

```bash
cd apps/api && go build ./... && cd ../..
cd apps/worker && python -m pytest tests/test_connectors.py -q && python -c "import sys; sys.path.insert(0,'.'); import worker.connectors as c; print('manifests:', len(__import__('glob').glob('../../packages/connectors/manifests/*.json')))" && cd ../..
```
Expected: Go builds; test_connectors passes; manifest glob prints 33.

- [ ] **Step 7: Commit**

```bash
git add -A
git commit -m "refactor(monorepo): P2b move proto+connectors to packages/, fix loaders + load_image"
```

### Task 2c: infra/ moves + remaining script/deploy path fixes

**Files:**
- Move: `litellm/` → `infra/litellm/`, `deploy/` → `infra/deploy/`
- Modify: `scripts/{dev_up.sh,dev_up_live.sh,e2e_intervene.sh,load_image.sh}` (any `litellm/`, `deploy/`, `control-plane/`, `worker/` path refs), `Taskfile.yml` (`bash scripts/load_image.sh` unchanged)

- [ ] **Step 1: git mv**

```bash
mkdir -p infra
git mv litellm infra/litellm
git mv deploy infra/deploy
```

- [ ] **Step 2: Sweep scripts for stale paths**

Run: `grep -rnE "control-plane|(^|[^/])worker/|litellm/|deploy/|proto/|connectors/" scripts/`
For each hit, update to the new path (`control-plane`→`apps/api`, `worker/`→`apps/worker/`, `litellm/`→`infra/litellm/`, `deploy/`→`infra/deploy/`, `proto/`→`packages/proto/`, `connectors/`→`packages/connectors/`). Leave `stub_connector.py`'s own relative logic if self-contained.

- [ ] **Step 3: Verify deploy manifests need no path edits**

Run: `grep -rnE "path|context|/app|control-plane|worker/" infra/deploy/*.yaml`
The worker-pool.yaml references the worker IMAGE (`aap-worker:latest`), not a filesystem path — no edit needed. Confirm no filesystem paths point at old dirs.

- [ ] **Step 4: Rebuild the worker image end-to-end (proves load_image + staging + Dockerfile paths)**

Run: `bash scripts/load_image.sh`
Expected: exit 0; image builds. Then verify manifests bundled:
```bash
docker run --rm --entrypoint sh aap-worker:latest -c "ls /app/connectors/manifests/*.json | wc -l"
```
Expected: 33.

- [ ] **Step 5: Full build + test**

Run: `task build && task test`
Expected: all green.

- [ ] **Step 6: Commit**

```bash
git add -A
git commit -m "refactor(monorepo): P2c move litellm+deploy to infra/, fix script paths"
```

---

## Task 3 (P3): Cockpit inside api

Move cockpit under `apps/api/web/cockpit`, embed its build, serve at `/cockpit`. Legacy html stays at root `/*.html`.

**Files:**
- Move: `cockpit/` → `apps/api/web/cockpit/`
- Modify: `pnpm-workspace.yaml`, `Taskfile.yml` (`COCKPIT_DIR`), `apps/api/web/cockpit/vite.config.ts` (base), `apps/api/web/web.go` (embed + serve cockpit)
- Create: `apps/api/web/cockpit/.gitignore` already exists (node_modules)

- [ ] **Step 1: Move cockpit + move legacy html into a subdir**

```bash
git mv cockpit apps/api/web/cockpit
mkdir -p apps/api/web/legacy
git mv apps/api/web/*.html apps/api/web/legacy/ 2>/dev/null || true
```
NOTE: if `web.go` and its embed live directly in `apps/api/web/`, keep `web.go` where it is; only the `.html` files move into `legacy/`.

- [ ] **Step 2: Update `pnpm-workspace.yaml` + Taskfile**

`pnpm-workspace.yaml`:
```yaml
packages:
  - apps/api/web/cockpit
```
Taskfile `COCKPIT_DIR: apps/api/web/cockpit`.

- [ ] **Step 3: Set cockpit Vite base to `/cockpit`**

In `apps/api/web/cockpit/vite.config.ts`, add `base: "/cockpit/"` to the config object so built asset URLs resolve under `/cockpit`.

- [ ] **Step 4: Read `web.go` to learn the current embed + mux wiring**

Run: `cat apps/api/web/web.go`
Note the `//go:embed` directive and how the FS is served. You will (a) point the html embed at `legacy/*.html`, (b) add an embed of the cockpit build dir `cockpit/dist` served under `/cockpit/`.

- [ ] **Step 5: Update `web.go` embeds + serving**

- Change the html embed to `//go:embed legacy/*.html` and keep serving those at root `/`.
- Add: `//go:embed all:cockpit/dist` into an `embed.FS`, and serve it under `/cockpit/` with a SPA fallback (unmatched `/cockpit/*` → `cockpit/dist/index.html`). Use `http.FileServerFS` on a sub-FS rooted at `cockpit/dist`, stripping the `/cockpit/` prefix.
- Guard: `go:embed` fails to build if `cockpit/dist` doesn't exist — so Step 6 builds cockpit FIRST.

- [ ] **Step 6: Build cockpit (produces the embedded dist)**

```bash
cd apps/api/web/cockpit && pnpm install && pnpm build && cd -
```
Expected: `apps/api/web/cockpit/dist/` created. Ensure `dist` is NOT gitignored away from `go:embed` — `go:embed` reads the working tree, not git; the existing `.gitignore` ignoring `dist` is fine for git but the dir must physically exist at build time. Add a Taskfile `build` ordering so cockpit builds before `go build`.

- [ ] **Step 7: Update Taskfile build order (cockpit dist before go embed)**

`build` task cmds order:
```yaml
      - cd {{.COCKPIT_DIR}} && pnpm build
      - cd {{.API_DIR}} && go build ./...
```

- [ ] **Step 8: Build the api (embeds cockpit) + boot smoke**

```bash
task build
docker start aap-pg aap-redis
cd apps/api && go build -o ../../bin/aapcp ./cmd/server && cd ../..
DATABASE_URL="postgres://aap:aap@localhost:5432/aap?sslmode=disable" REDIS_ADDR="localhost:6379" AAP_ADMIN_EMAIL="admin@e2e.test" AAP_ADMIN_PASSWORD="admin12345" ./bin/aapcp >/tmp/cp.log 2>&1 &
sleep 4
curl -s -o /dev/null -w "healthz %{http_code}\n" http://localhost:8080/healthz
curl -s -o /dev/null -w "cockpit %{http_code}\n" http://localhost:8080/cockpit/
curl -s -o /dev/null -w "legacy %{http_code}\n" http://localhost:8080/agents.html
```
Expected: healthz 200, cockpit 200 (serves index.html), legacy 200.

- [ ] **Step 9: Point cockpit dev proxy at the api (unchanged) + note prod base**

`apps/api/web/cockpit/vite.config.ts` proxy already targets `:8080` — no change. Dev runs at `:5273` proxying to the api; prod is embedded at `/cockpit`.

- [ ] **Step 10: Commit**

```bash
git add -A
git commit -m "refactor(monorepo): P3 cockpit into apps/api/web, embedded + served at /cockpit; legacy html at web/legacy"
```

---

## Task 4 (P4): Route namespacing — `/api/*` + `/api/control-plane/*`

Prefix all product routes with `/api`; reserve `/api/control-plane/*`; keep `/hooks`, `/oauth/*/callback`, `/healthz` unprefixed. Update Go mux + cockpit client + vite proxy + legacy html in lockstep.

**Files:**
- Modify: `apps/api/internal/api/api.go` (mux registration), `apps/api/web/cockpit/src/lib/api.ts` (base) + `vite.config.ts` (proxy), `apps/api/web/legacy/*.html` (fetch calls), any other handler files that register routes

- [ ] **Step 1: Inventory current routes**

Run: `grep -rn "mux.HandleFunc" apps/api/internal/api/*.go`
List every path. Classify: product (get `/api` prefix) vs public/infra (`/hooks`, `/oauth`, `/healthz` — no prefix).

- [ ] **Step 2: Introduce a prefix helper + register product routes under `/api`**

In `apps/api/internal/api/api.go`, wrap the product-route registrations so each path is registered as `/api`+path. Keep public routes (`/healthz`, `/hooks/`, `/oauth/`) registered bare. Concretely: define `p := func(pat string) string { ... }` that inserts `/api` after the method verb (`"GET /agents"` → `"GET /api/agents"`), or register a subtree. Simplest robust approach: mount a sub-mux at `/api/` for product routes, leaving public routes on the root mux. Show the exact refactor after reading api.go.
  - Reserve `/api/control-plane/` for the internal surface; move any existing worker-facing HTTP handler (e.g. the org `/report` used internally) under `/api/control-plane/report` IF it is worker-facing; if `/report` is product (cockpit overseer), it becomes `/api/report`. Decide per its caller (cockpit Overseer calls it → product → `/api/report`).

- [ ] **Step 3: Build the api**

Run: `cd apps/api && go build ./... && cd ../..`
Expected: builds.

- [ ] **Step 4: Update cockpit api client base**

In `apps/api/web/cockpit/src/lib/api.ts`, prefix all request paths with `/api` (change the `req` helper to prepend `/api` to `path`, OR update the domain paths). Also update `vite.config.ts` proxy keys to proxy `/api` (single entry `...api("/api")`) plus keep `/hooks`,`/oauth`,`/healthz` if the cockpit hits them.

- [ ] **Step 5: Update legacy html fetches**

Run: `grep -rnoE "fetch\(\"/[a-z]" apps/api/web/legacy/*.html | head -50`
Prefix each product fetch path with `/api` (e.g. `fetch("/dashboard")` → `fetch("/api/dashboard")`). Leave `/oauth`, `/hooks` as-is.

- [ ] **Step 6: Rebuild + full live smoke**

```bash
task build
cd apps/api && go build -o ../../bin/aapcp ./cmd/server && cd ../..
# restart api (kill old on :8080 first), then:
J=$(mktemp)
curl -s -o /dev/null -c $J -X POST http://localhost:8080/api/auth/login -H 'Content-Type: application/json' -d '{"email":"admin@e2e.test","password":"admin12345"}'
curl -s -b $J -o /dev/null -w "me %{http_code}\n" http://localhost:8080/api/auth/me
curl -s -b $J -o /dev/null -w "dashboard %{http_code}\n" http://localhost:8080/api/dashboard
curl -s -o /dev/null -w "healthz(bare) %{http_code}\n" http://localhost:8080/healthz
curl -s -o /dev/null -w "old-route-gone %{http_code}\n" http://localhost:8080/dashboard
```
Expected: me 200, dashboard 200, healthz 200, old-route-gone 404.

- [ ] **Step 7: Verify worker gRPC unaffected**

Confirm no gRPC path changed: `grep -rn "runtimesvc\|:9090\|grpc" apps/api/cmd/server/main.go` — the gRPC server registration is untouched by P4 (HTTP-only change). Rebuild worker image + (if a live session harness is available) run one session; else assert the runtimesvc handlers compile unchanged.

- [ ] **Step 8: Commit**

```bash
git add -A
git commit -m "refactor(monorepo): P4 namespace product routes under /api/*, reserve /api/control-plane/*"
```

---

## Task 5: Merge

- [ ] **Step 1: Final full verification**

Run: `task build && task test && bash scripts/load_image.sh`
Expected: all green; worker image has 33 manifests.

- [ ] **Step 2: Merge to master (via cockpit-app if that is the integration branch)**

```bash
# cockpit-app is not yet on master; decide with the user whether to merge
# restructure/monorepo -> cockpit-app -> master, or restructure -> master directly.
git checkout cockpit-app
git merge --no-ff restructure/monorepo -m "merge: monorepo restructure (apps/api+worker, packages, infra, /api routes)"
```

- [ ] **Step 3: Update memory**

Note the new layout in `memory/` (new file `monorepo-layout.md` + MEMORY.md pointer): apps/api (was control-plane, module aapcp), apps/worker, packages/{proto,connectors}, infra/{litellm,deploy}, Taskfile tasks, `/api/*` routes, cockpit at `/cockpit`.

---

## Self-review notes (author)

- **Spec coverage:** P1 tooling ✓, P2 dir moves + loaders ✓, P3 cockpit-in-api + `/cockpit` ✓, P4 `/api/*` + `/api/control-plane/*` ✓, out-of-scope respected (no name rename, no service split, gRPC untouched, legacy html kept) ✓.
- **Ambiguity resolved:** `/report` classification (product vs worker) decided by caller in P4 Step 2.
- **Risk coverage:** each move-group is its own commit (bisectable); worker image rebuilt in P2c + P5; live smoke in P3 + P4; old-route-404 asserted.
- **Known soft spots to resolve at execution time by READING the file first:** exact `web.go` embed/mux refactor (P3 S4-S5) and exact `api.go` sub-mux refactor (P4 S2) — both instruct "read first, then apply" because the precise code depends on current structure. Not placeholders: the required end-state (embed legacy/*.html + cockpit/dist at /cockpit; product routes under /api) is fully specified.
