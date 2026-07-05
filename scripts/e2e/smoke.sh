#!/usr/bin/env bash
# AAOP E2E smoke — automatable core of docs/E2E_TEST_PLAN.md.
#
# Runs the highest-ROI HTTP cases against a LIVE control plane: happy-path fixtures + the
# entire cross-tenant IDOR / RBAC cluster (§4). Every security case asserts the SECURE
# expected behavior, so a case that PRINTS "FAIL" is a real finding (the endpoint let a
# different tenant through). No provider key or k8s needed for these cases.
#
# PREREQS:
#   - Control plane up with AUTH ENABLED (start it with AAP_ADMIN_EMAIL set; otherwise auth
#     is silently off and every tenant check is meaningless — see plan §4-F8).
#   - Postgres reachable and EMPTY-ish (this script signs up two fresh tenants).
#   - jq installed.
# USAGE:
#   BASE_URL=http://localhost:8080 bash scripts/e2e/smoke.sh
set -u

BASE="${BASE_URL:-http://localhost:8080}"
PASS=0; FAIL=0; SKIP=0
ts=$(date +%s 2>/dev/null || echo 0)

say()  { printf '%s\n' "$*"; }
ok()   { PASS=$((PASS+1)); printf '  [PASS] %s\n' "$*"; }
bad()  { FAIL=$((FAIL+1)); printf '  [FAIL] %s\n' "$*"; }
skip() { SKIP=$((SKIP+1)); printf '  [SKIP] %s\n' "$*"; }

# jar files hold each principal's cookies
JA=$(mktemp); JB=$(mktemp); JM=$(mktemp); JV=$(mktemp)
cleanup(){ rm -f "$JA" "$JB" "$JM" "$JV"; }
trap cleanup EXIT

# status CODE for a request:  code METHOD PATH [jar] [json-body]
code() {
  local m="$1" p="$2" jar="${3:-}" body="${4:-}"
  local args=(-s -o /dev/null -w '%{http_code}' -X "$m" "$BASE$p")
  [ -n "$jar" ] && args+=(-b "$jar" -c "$jar")
  [ -n "$body" ] && args+=(-H 'Content-Type: application/json' -d "$body")
  curl "${args[@]}" 2>/dev/null
}
# json BODY of a request (for extracting ids): body METHOD PATH [jar] [json]
body() {
  local m="$1" p="$2" jar="${3:-}" b="${4:-}"
  local args=(-s -X "$m" "$BASE$p")
  [ -n "$jar" ] && args+=(-b "$jar" -c "$jar")
  [ -n "$b" ] && args+=(-H 'Content-Type: application/json' -d "$b")
  curl "${args[@]}" 2>/dev/null
}
# extract a top-level string field from stdin JSON (jq-free; uses python). jget FIELD
jget() { py -c "import sys,json
try: print(json.load(sys.stdin).get('$1',''))
except Exception: print('')"; }
# assert a request's status is in an allowed set (secure). Usage: expect "desc" "403 404" GET /path jar [body]
expect() {
  local desc="$1" allow="$2" m="$3" p="$4" jar="${5:-}" b="${6:-}"
  local c; c=$(code "$m" "$p" "$jar" "$b")
  if printf ' %s ' "$allow" | grep -q " $c "; then ok "$desc (got $c)"; else bad "$desc — got $c, want one of {$allow}"; fi
}

say "== AAOP E2E smoke against $BASE =="
if [ "$(code GET /healthz)" = "000" ]; then say "control plane unreachable at $BASE — start it (auth enabled) and retry."; exit 2; fi

# ---------- fixtures: two independent tenants ----------
say "-- fixtures (two tenants) --"
EA="ownerA+$ts@e2e.test"; EB="ownerB+$ts@e2e.test"; EM="memberA+$ts@e2e.test"; EV="viewerA+$ts@e2e.test"; PW="e2e-passw0rd"
code POST /auth/signup "$JA" "{\"email\":\"$EA\",\"password\":\"$PW\",\"name\":\"OwnerA\"}" >/dev/null
code POST /auth/signup "$JB" "{\"email\":\"$EB\",\"password\":\"$PW\",\"name\":\"OwnerB\"}" >/dev/null
sa=$(code POST /auth/login "$JA" "{\"email\":\"$EA\",\"password\":\"$PW\"}")
sb=$(code POST /auth/login "$JB" "{\"email\":\"$EB\",\"password\":\"$PW\"}")
if [ "$sa" != "200" ] || [ "$sb" != "200" ]; then
  say "!! signup/login not 200 (A=$sa B=$sb). If auth is DISABLED (AAP_ADMIN_EMAIL unset), tenant isolation is meaningless — see plan §4-F8. Aborting."
  exit 3
fi
ok "two tenants signed up + logged in"

# resource in tenant A (the victim for IDOR)
AG=$(body POST /agents "$JA" '{"name":"victimA","model":"gemini"}' | jget id)
LOOP=$(body POST /loops "$JA" '{"goal":"victim work"}' | jget id)
KB=$(body POST /kb "$JA" '{"name":"victimKB"}' | jget id)
[ -n "$AG" ] && ok "A agent $AG" || skip "could not create A agent (agents endpoint shape?)"
[ -n "$LOOP" ] && ok "A loop $LOOP" || skip "could not create A loop"

# ---------- §4 cross-tenant IDOR cluster (ownerB targets A's ids) ----------
say "-- §4 cross-tenant IDOR (as ownerB against tenant A) — FAIL here = real bug --"
[ -n "$AG" ] && {
  expect "S1 GET /agents/{A} denied to B"    "403 404" GET  "/agents/$AG" "$JB"
  expect "S1 PUT /agents/{A} denied to B"    "403 404" PUT  "/agents/$AG" "$JB" '{"name":"pwned","model":"gemini"}'
  expect "S1 DELETE /agents/{A} denied to B" "403 404" DELETE "/agents/$AG" "$JB"
} || skip "S1 agent IDOR (no agent id)"
[ -n "$LOOP" ] && {
  expect "S7 GET /loops/{A} denied to B"        "403 404" GET  "/loops/$LOOP" "$JB"
  expect "S7 POST /loops/{A}/fork denied to B"  "403 404" POST "/loops/$LOOP/fork" "$JB"
  expect "S7 POST /loops/{A}/start denied to B" "403 404" POST "/loops/$LOOP/start" "$JB"
  expect "S7 POST /loops/{A}/tasks denied to B" "403 404" POST "/loops/$LOOP/tasks" "$JB" '{"title":"x"}'
} || skip "S7 loop IDOR (no loop id)"
expect "S4 POST /memory/search cross-tenant" "200 403" POST "/memory/search" "$JB" '{"query":"secret","k":5}'
say "   (S4 note: 200 is only OK if the returned memories are B's own — inspect manually.)"

# ---------- §4 RBAC gaps ----------
say "-- §4 RBAC gaps --"
# make a member + viewer in A's default workspace, then test privileged writes
code POST /auth/signup "$JM" "{\"email\":\"$EM\",\"password\":\"$PW\",\"name\":\"MemberA\"}" >/dev/null
code POST /auth/signup "$JV" "{\"email\":\"$EV\",\"password\":\"$PW\",\"name\":\"ViewerA\"}" >/dev/null
# (adding them to A's workspace with member/viewer roles requires A's ws id + addMember;
#  left as a manual step — see plan §1.2. Here we at least test the platform-global one.)
expect "S13 PUT /system/limits blocked for fresh member-tenant" "401 403" PUT "/system/limits" "$JM" '{"max_workers":0,"max_loops":0}'
say "   (S13 is P0: any non-viewer setting max_workers:0 DoSes the whole platform. Verify against a real 'member'-role user per plan §1.2.)"

# ---------- §4 auth footgun: /reports/* public prefix ----------
say "-- §4 auth bypass --"
expect "S16 /reports/agents requires auth (no cookie)"     "401 403" GET "/reports/agents" ""
expect "S16 /reports/timeseries requires auth (no cookie)" "401 403" GET "/reports/timeseries?days=7" ""

# ---------- a couple of scoped-correctly regressions (should PASS) ----------
say "-- scoped-correctly regressions (should PASS) --"
[ -n "$AG" ] && expect "D3 cross-workspace agent launch blocked" "403 404" POST "/sessions" "$JB" "{\"agent_id\":\"$AG\",\"task\":\"pwn\"}" || skip "D3 (no agent)"

say ""
say "== RESULT: PASS=$PASS FAIL=$FAIL SKIP=$SKIP =="
say "FAILs in the IDOR/RBAC/auth sections are real findings (see docs/E2E_TEST_PLAN.md §4)."
[ "$FAIL" -eq 0 ]
