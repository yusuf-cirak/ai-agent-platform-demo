# Gotchas — environment quirks that cost real time

## Docker Desktop Kubernetes can't pull local images (the big one)

Docker Desktop's Kubernetes has a **mandatory `registry-mirror:1273`** in front of all
pulls, and its k8s containerd is a **separate image store from the docker daemon**. So:
- `docker build` images are NOT visible to pods (ImagePullBackOff).
- A host registry is unreachable through the mirror (HTTP 500 on any port, any host alias).

**Fix:** the node `desktop-control-plane` is an **exec-able container** (hidden from
`docker ps`, but `docker exec desktop-control-plane ...` works). Import the image straight
into its containerd `k8s.io` namespace:

```bash
docker save aap-worker:latest | docker exec -i desktop-control-plane ctr -n k8s.io images import -
```

`scripts/load_image.sh` does this (build + import). The Job uses `ImagePullPolicy: Never`
to bypass the mirror entirely. **Re-run `load_image.sh` after every worker image rebuild.**

`kind` was attempted but `kind create cluster` failed with a kubeadm timeout (resource
contention while Docker Desktop k8s was also running). If you switch to real kind, the
equivalent is `kind load docker-image aap-worker:latest` and pullPolicy can be IfNotPresent.

## protobuf version must match the generated stubs

Stubs are generated with protoc 33.2 (gencode 6.33.5). The container runtime needs
`protobuf>=6.30,<7`. Pinning `<6` → `RuntimeError` on import inside the pod. Worker
`requirements.txt` is pinned correctly; keep it in sync if you regenerate stubs.

## limbo (pylimbo 0.0.22) API quirks

- No `Connection.execute` — use a cursor (`con.cursor().execute(...)`).
- No `executemany` — loop over `execute`.
- `commit` / `rollback` are on the connection.
- Python binding installs a manylinux wheel; works in `python:3.13-slim`.
- **No sqlite3 fallback** — limbo only, by design.

## Reap, not auto-clean

The worker Job has **no `ttlSecondsAfterFinished`**. The pod lingers in Completed state
until the control plane calls `ReapWorker` — and only AFTER the terminal event is
persisted (StoreMemory precedes TaskCompleted in the ordered stream, so data is durable
in Postgres + pgvector at reap time). "Pod is killable after data is thrown" = the
persisted terminal event triggers the reap. Don't reintroduce TTL.

## Stale control-plane processes hold :8080 / :9090

Background `go run` / built binaries survive across runs and keep the ports. Kill them:

```bash
powershell -Command "Get-NetTCPConnection -State Listen -LocalPort 8080,9090 -ErrorAction SilentlyContinue | Select-Object -Expand OwningProcess -Unique | ForEach-Object { Stop-Process -Id \$_ -Force }"
```

(The worker-pod variant of this is solved by reap.)

## EMBED_DIM must match the embedder

pgvector `memory.embedding` is a fixed-dim column created at startup from `EMBED_DIM`
(default 16 = mock). `CREATE TABLE IF NOT EXISTS` will NOT resize an existing table — set
`EMBED_DIM=1536` (LiteLLM) BEFORE first run, or drop the table when switching embedders.
The Go query embedder (`internal/embed`) must mirror the worker's embedder exactly.

## First-time datastore containers

```bash
docker run -d --name aap-pg    -e POSTGRES_USER=aap -e POSTGRES_PASSWORD=aap -e POSTGRES_DB=aap -p 5432:5432 pgvector/pgvector:pg16
docker run -d --name aap-redis -p 6379:6379 redis:7-alpine
```

`aap` is the DB superuser, so `CREATE EXTENSION vector` works.

## Demo not advancing? Gate is off

To pace the demo by hand, run the control plane with `WORKER_GATE=1`. Then each tool
emits `ToolRequested` and BLOCKS until a controller approves. Without it, the task runs
to completion in seconds and Approve/Reject have nothing to act on. In the UI you must
click **Acquire** first (else you're a read-only viewer and control buttons are disabled).
