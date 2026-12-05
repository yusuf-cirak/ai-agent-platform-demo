#!/usr/bin/env bash
# Run the control-plane (api) with the keyless dev env: k8s worker launch + stub LiteLLM + tracing.
# AUTH_DISABLED=1 → default-owner (matches the keyless frontend when VITE_DEV_BYPASS=1).
# Clerk-mode instead: unset AUTH_DISABLED, set CLERK_SECRET_KEY=sk_... (see apps/web/.env.local).
# WORKER_WORKSPACE_PVC (default 1Gi here; needs a default StorageClass): per-session workspace
# that survives pod crashes. Set it to an empty string to fall back to emptyDir.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/../.." && pwd)"
BIN="$ROOT/bin/aapcp.exe"
[ -f "$BIN" ] || BIN="$ROOT/bin/aapcp"   # non-Windows fallback

exec env \
  DATABASE_URL="postgres://aap:aap@localhost:5432/aap?sslmode=disable" \
  REDIS_ADDR="localhost:6379" \
  AUTH_DISABLED="${AUTH_DISABLED:-1}" \
  LAUNCH_K8S=1 WORKER_IMAGE="aap-worker:latest" WORKER_CP_ADDR="host.docker.internal:9090" \
  LITELLM_URL="${LITELLM_URL:-http://host.docker.internal:4000}" \
  EMBED_MODEL="${EMBED_MODEL:-gemini-embedding}" EMBED_DIM="${EMBED_DIM:-768}" \
  WORKER_STEP_DELAY="1.0" \
  TAVILY_API_KEY="${TAVILY_API_KEY:-}" SEARXNG_URL="${SEARXNG_URL:-}" \
  WORKER_WORKSPACE_PVC="${WORKER_WORKSPACE_PVC-1Gi}" \
  OTEL_EXPORTER_OTLP_ENDPOINT="http://localhost:4318" \
  WORKER_OTEL_ENDPOINT="http://host.docker.internal:4318" \
  "$BIN"
