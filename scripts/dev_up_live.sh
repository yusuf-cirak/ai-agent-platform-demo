#!/usr/bin/env bash
# Bring up the whole stack in LIVE mode: datastores + REAL LiteLLM proxy (:4000, keyed via
# infra/litellm/.env) + control plane with AUTH ENABLED and k8s worker launching pointed at the real
# proxy. Use for the live e2e (scripts/e2e/live_e2e.sh). Contrast: dev_up.sh = keyless stub.
#
# PREREQ: infra/litellm/.env holds a real key (e.g. OPENROUTER_API_KEY=sk-or-...). RAG/embeddings are
# skipped when the provider has no embedding model (OpenRouter).
set -uo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DB="postgres://aap:aap@localhost:5432/aap?sslmode=disable"

echo "== datastores"
docker start aap-pg aap-redis >/dev/null 2>&1
for i in $(seq 1 15); do docker exec aap-pg pg_isready -U aap >/dev/null 2>&1 && break; sleep 1; done

echo "== jaeger (tracing UI :16686, OTLP :4318)"
docker start aap-jaeger >/dev/null 2>&1 || docker run -d --name aap-jaeger -p 16686:16686 -p 4318:4318 jaegertracing/all-in-one:latest >/dev/null 2>&1

echo "== REAL LiteLLM proxy (:4000) — keyed from infra/litellm/.env"
( cd "$ROOT/infra/litellm" && docker compose up -d >/dev/null 2>&1 )
for i in $(seq 1 20); do [ "$(curl -s -o /dev/null -w '%{http_code}' http://localhost:4000/health/liveliness 2>/dev/null)" = "200" ] && break; sleep 2; done
echo "   litellm health=$(curl -s -o /dev/null -w '%{http_code}' http://localhost:4000/health/liveliness 2>/dev/null)"

echo "== build + load worker image into k8s node"
bash "$ROOT/scripts/load_image.sh" >/dev/null 2>&1 && echo "   image loaded"

echo "== control plane (:8080 http, :9090 grpc) — AUTH ENABLED, real proxy, k8s launch"
powershell -Command "Get-NetTCPConnection -State Listen -LocalPort 8080,9090 -ErrorAction SilentlyContinue | Select-Object -Expand OwningProcess -Unique | ForEach-Object { Stop-Process -Id \$_ -Force -ErrorAction SilentlyContinue }" 2>/dev/null
( cd "$ROOT/apps/api" && go build -o /tmp/aapcp ./cmd/server )
DATABASE_URL="$DB" REDIS_ADDR="localhost:6379" \
AAP_ADMIN_EMAIL="admin@e2e.test" \
LAUNCH_K8S=1 WORKER_IMAGE="aap-worker:latest" WORKER_CP_ADDR="host.docker.internal:9090" \
LITELLM_URL="http://host.docker.internal:4000" WORKER_STEP_DELAY="0.5" \
EMBED_MODEL="gemini-embedding" EMBED_DIM="768" \
GUARDRAIL_ENABLED="1" GUARDRAIL_MODE="block" \
GUARDRAIL_SCOPE="an internal business/ops AI agent platform: data analysis, reports, engineering, ops automation" \
OTEL_EXPORTER_OTLP_ENDPOINT="http://localhost:4318" WORKER_OTEL_ENDPOINT="http://host.docker.internal:4318" \
/tmp/aapcp >/tmp/cp.log 2>&1 &
sleep 2
curl -s -o /dev/null -w "   control plane http=%{http_code}\n" localhost:8080/healthz

echo
echo "READY (LIVE) → http://localhost:8080  | proxy :4000  | auth ENABLED"
echo "  run: BASE_URL=http://localhost:8080 MODEL=gemini bash scripts/e2e/live_e2e.sh"
echo "  logs: /tmp/cp.log ; proxy: docker logs litellm-litellm-1"
