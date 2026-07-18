#!/usr/bin/env bash
# End-to-end human-in-the-loop demo:
#   server <- gRPC -- live worker (gated) ;  WS controller approves tools + injects.
# Verifies the intervention round-trip and that it's persisted.
set -uo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
DB="postgres://aap:aap@localhost:5432/aap?sslmode=disable"

echo "== build server"
( cd "$ROOT/apps/api" && go build -o /tmp/aapcp ./cmd/server ) || exit 1

echo "== start control plane"
DATABASE_URL="$DB" /tmp/aapcp >/tmp/cp.log 2>&1 & SRV=$!
trap 'kill $SRV 2>/dev/null' EXIT
sleep 2

echo "== create session"
SID=$(curl -s -XPOST localhost:8080/sessions -d '{"task":"gated demo"}' | py -c "import sys,json;print(json.load(sys.stdin)['session_id'])")
echo "session=$SID"

echo "== start WS controller (acquires lock, approves tools)"
py "$ROOT/scripts/ws_controller.py" "$SID" >/tmp/ctl.log 2>&1 & CTL=$!
sleep 1   # let it connect + acquire before the worker needs approval

echo "== start gated worker"
( cd "$ROOT/apps/worker" && CONTROL_PLANE_ADDR="localhost:9090" SESSION_ID="$SID" WORK_ID="w-e2e" \
    TASK="gated demo" GATE=1 STEP_DELAY=0.3 LOCAL_DB="$TEMP/$SID.db" py -m worker ) >/tmp/wrk.log 2>&1
echo "worker exit=$?"

wait $CTL; echo "controller exit=$?"

echo "== verify (Postgres)"
echo "-- events:"
curl -s "localhost:8080/sessions/$SID/events" | py -c "
import sys,json
d=json.load(sys.stdin)
hi=[e for e in d if e['type']=='HumanIntervention']
print('total events:', len(d))
print('HumanIntervention:', [e['payload'].get('action') for e in hi])
print('final:', d[-1]['type'])
"
echo "-- interventions table:"
docker exec aap-pg psql -U aap -tAc "select kind, payload::text from interventions where session_id='$SID' order by id"
echo "-- session status:"
docker exec aap-pg psql -U aap -tAc "select status from sessions where id='$SID'"
