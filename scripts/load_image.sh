#!/usr/bin/env bash
# Load the worker image into Docker Desktop Kubernetes' node containerd.
# Docker Desktop's mandatory registry-mirror can't pull from a host registry,
# and its k8s containerd is a separate image store from the docker daemon, so we
# import directly into the node (which is an exec-able container, just hidden
# from `docker ps`). Re-run whenever the worker image is rebuilt.
set -euo pipefail
IMAGE="${1:-aap-worker:latest}"
NODE="${2:-desktop-control-plane}"

bash "$(dirname "$0")/gen_certs.sh"  # ensure mTLS certs exist before they're baked into the image

echo "building $IMAGE ..."
# stage the shared connector manifests into the worker build context (like certs), then clean up
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cp -r "$ROOT/packages/connectors" "$ROOT/apps/worker/connectors" 2>/dev/null || true
( cd "$ROOT/apps/worker" && docker build -t "$IMAGE" . >/dev/null )
rm -rf "$ROOT/apps/worker/connectors"

echo "importing $IMAGE into node $NODE (k8s.io namespace) ..."
docker save "$IMAGE" | docker exec -i "$NODE" ctr -n k8s.io images import -

echo "done. present in node:"
docker exec "$NODE" ctr -n k8s.io images ls | grep "${IMAGE%%:*}" || true
