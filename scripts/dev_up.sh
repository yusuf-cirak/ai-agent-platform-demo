#!/usr/bin/env bash
# Bring up the whole stack in KEYLESS test mode: datastores + stub LLM + stub connector
# + control plane with k8s worker launching. Open http://localhost:8080 and test.
set -uo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DB="postgres://aap:aap@localhost:5432/aap?sslmode=disable"

echo "== datastores"
docker start aap-pg aap-redis >/dev/null 2>&1
for i in $(seq 1 15); do docker exec aap-pg pg_isready -U aap >/dev/null 2>&1 && break; sleep 1; done

echo "== jaeger (tracing UI :16686, OTLP :4318)"
docker start aap-jaeger >/dev/null 2>&1 || docker run -d --name aap-jaeger -p 16686:16686 -p 4318:4318 jaegertracing/all-in-one:latest >/dev/null 2>&1

echo "== build + load worker image into k8s node"
bash "$ROOT/scripts/load_image.sh" >/dev/null 2>&1 && echo "   image loaded"

echo "== stub LLM (:4010) + stub connector (:4020)"
# pkill -f is unreliable for python.exe on Windows/Git Bash — kill by listening port
powershell -Command "Get-NetTCPConnection -State Listen -LocalPort 4010,4020 -ErrorAction SilentlyContinue | Select-Object -Expand OwningProcess -Unique | ForEach-Object { Stop-Process -Id \$_ -Force -ErrorAction SilentlyContinue }" 2>/dev/null
sleep 1
py "$ROOT/scripts/stub_openai.py" 4010 >/tmp/stub_llm.log 2>&1 &
py "$ROOT/scripts/stub_connector.py" 4020 >/tmp/stub_connector.log 2>&1 &
sleep 1

echo "== control plane (:8080 http, :9090 grpc) with k8s launch + stub LLM"
powershell -Command "Get-NetTCPConnection -State Listen -LocalPort 8080,9090 -ErrorAction SilentlyContinue | Select-Object -Expand OwningProcess -Unique | ForEach-Object { Stop-Process -Id \$_ -Force -ErrorAction SilentlyContinue }" 2>/dev/null
( cd "$ROOT/control-plane" && go build -o /tmp/aapcp ./cmd/server )
DATABASE_URL="$DB" REDIS_ADDR="localhost:6379" \
LAUNCH_K8S=1 WORKER_IMAGE="aap-worker:latest" WORKER_CP_ADDR="host.docker.internal:9090" \
LITELLM_URL="http://host.docker.internal:4010" WORKER_STEP_DELAY="1.0" \
OTEL_EXPORTER_OTLP_ENDPOINT="http://localhost:4318" WORKER_OTEL_ENDPOINT="http://host.docker.internal:4318" \
/tmp/aapcp >/tmp/cp.log 2>&1 &
sleep 2
curl -s -o /dev/null -w "   control plane http=%{http_code}\n" localhost:8080/healthz

echo
echo "READY → open http://localhost:8080"
echo "  /agents.html  /knowledge.html  /chat.html  /works.html  /dashboard.html  /governance.html"
echo "  stub LLM calls whatever tool the agent has; connector (MCP) stub at http://host.docker.internal:4020/mcp"
echo "  logs: /tmp/cp.log /tmp/stub_llm.log /tmp/stub_connector.log"
