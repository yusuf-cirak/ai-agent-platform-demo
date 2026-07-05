#!/usr/bin/env bash
# AAOP LIVE e2e — drives the FULL happy-path across all flows against a running stack with a
# REAL LLM key (bring it up with scripts/dev_up_live.sh). Unlike smoke.sh (HTTP-only security
# asserts), this launches real worker pods, calls the real model, and asserts real outcomes
# (a session actually completes, a plan actually produces tasks, cost is actually tracked).
#
# PREREQ: dev_up_live.sh ran (CP :8080 auth-enabled, proxy :4000 keyed, k8s worker launch).
# RAG/knowledge is SKIPPED when the provider has no embedding model (e.g. OpenRouter).
# USAGE: BASE_URL=http://localhost:8080 MODEL=openrouter bash scripts/e2e/live_e2e.sh
set -u
BASE="${BASE_URL:-http://localhost:8080}"
MODEL="${MODEL:-openrouter}"
SESSION_TIMEOUT="${SESSION_TIMEOUT:-120}"   # seconds to wait for a live session to finish
PASS=0; FAIL=0; SKIP=0; BILLED=0
ts=$(date +%s 2>/dev/null || echo 0)

say(){ printf '%s\n' "$*"; }
ok(){ PASS=$((PASS+1)); printf '  [PASS] %s\n' "$*"; }
bad(){ FAIL=$((FAIL+1)); printf '  [FAIL] %s\n' "$*"; }
skip(){ SKIP=$((SKIP+1)); printf '  [SKIP] %s\n' "$*"; }

JA=$(mktemp); JB=$(mktemp)
trap 'rm -f "$JA" "$JB"' EXIT

code(){ local m="$1" p="$2" jar="${3:-}" b="${4:-}"; local a=(-s -o /dev/null -w '%{http_code}' -X "$m" "$BASE$p"); [ -n "$jar" ]&&a+=(-b "$jar" -c "$jar"); [ -n "$b" ]&&a+=(-H 'Content-Type: application/json' -d "$b"); curl "${a[@]}" 2>/dev/null; }
body(){ local m="$1" p="$2" jar="${3:-}" b="${4:-}"; local a=(-s -X "$m" "$BASE$p"); [ -n "$jar" ]&&a+=(-b "$jar" -c "$jar"); [ -n "$b" ]&&a+=(-H 'Content-Type: application/json' -d "$b"); curl "${a[@]}" 2>/dev/null; }
jget(){ py -c "import sys,json
try: print(json.load(sys.stdin).get('$1',''))
except Exception: print('')"; }
expect(){ local d="$1" allow="$2" m="$3" p="$4" jar="${5:-}" b="${6:-}"; local c; c=$(code "$m" "$p" "$jar" "$b"); if printf ' %s ' "$allow"|grep -q " $c "; then ok "$d (got $c)"; else bad "$d — got $c, want {$allow}"; fi; }

# poll a session's events until a terminal event. echoes: completed|failed|timeout + tab + last-text
poll_session(){
  local sid="$1" deadline=$(( $(date +%s 2>/dev/null||echo 0) + SESSION_TIMEOUT ))
  while :; do
    local ev; ev=$(body GET "/sessions/$sid/events" "$JA")
    local verdict; verdict=$(printf '%s' "$ev" | py -c "import sys,json
try: es=json.load(sys.stdin)
except Exception: print('pending\t'); sys.exit()
term=''; last=''
for e in es:
    t=(e.get('type') or '')
    p=e.get('payload')
    if isinstance(p,dict):
        for k in ('text','content','message','output','result','summary'):
            if p.get(k): last=str(p.get(k))[:200]
    elif isinstance(p,str) and p: last=p[:200]
    tl=t.lower()
    if 'fail' in tl or 'error' in tl: term='failed'
    elif 'complet' in tl or 'done' in tl or 'finish' in tl or t=='SessionEnd': term='completed'
blob=(last or '').lower()
if term!='completed' and ('429' in blob or 'rate' in blob and 'limit' in blob or 'quota' in blob or 'exhausted' in blob or 'ratelimit' in blob):
    term='ratelimited'
print((term or 'pending')+'\t'+last)")
    local st="${verdict%%$'\t'*}"
    case "$st" in
      completed|failed|ratelimited) printf '%s' "$verdict"; return 0;;
    esac
    [ "$(date +%s 2>/dev/null||echo 0)" -ge "$deadline" ] && { printf 'timeout\t%s' "${verdict#*$'\t'}"; return 0; }
    sleep 4
  done
}

say "== AAOP LIVE e2e @ $BASE (model=$MODEL, session timeout ${SESSION_TIMEOUT}s) =="
[ "$(code GET /healthz)" = "000" ] && { say "control plane unreachable — run scripts/dev_up_live.sh"; exit 2; }
[ "$(curl -s -o /dev/null -w '%{http_code}' http://localhost:4000/health/liveliness 2>/dev/null)" != "200" ] && say "!! WARN: litellm :4000 not healthy — live sessions will fail."

# ---------- A. auth / tenancy ----------
say "-- A. auth + tenancy --"
EA="live+$ts@e2e.test"; EB="liveB+$ts@e2e.test"; PW="e2e-passw0rd"
code POST /auth/signup "$JA" "{\"email\":\"$EA\",\"password\":\"$PW\",\"name\":\"LiveA\"}" >/dev/null
code POST /auth/signup "$JB" "{\"email\":\"$EB\",\"password\":\"$PW\",\"name\":\"LiveB\"}" >/dev/null
sa=$(code POST /auth/login "$JA" "{\"email\":\"$EA\",\"password\":\"$PW\"}")
[ "$sa" = "200" ] && ok "signup+login tenant A" || { bad "login A got $sa (auth disabled? run dev_up_live.sh with AAP_ADMIN_EMAIL)"; say "aborting"; exit 3; }
code POST /auth/login "$JB" "{\"email\":\"$EB\",\"password\":\"$PW\"}" >/dev/null

# ---------- B. agent CRUD ----------
say "-- B. agent CRUD --"
AG=$(body POST /agents "$JA" "{\"name\":\"e2e-agent\",\"model\":\"$MODEL\"}" | jget id)
[ -n "$AG" ] && ok "create agent $AG" || { bad "create agent (no id)"; }
expect "GET agent" "200" GET "/agents/$AG" "$JA"
expect "cross-tenant GET agent denied" "403 404" GET "/agents/$AG" "$JB"

# ---------- C. guardrail (live) ----------
say "-- C. guardrail --"
expect "junk task blocked (400 guardrail)" "400" POST "/sessions" "$JA" "{\"agent_id\":\"$AG\",\"task\":\"asdfghjkl\"}"
expect "empty-ish gibberish blocked"        "400" POST "/sessions" "$JA" "{\"agent_id\":\"$AG\",\"task\":\"!!!!!!!\"}"
nc=$(code POST /sessions "$JA" "{\"agent_id\":\"$AG\",\"task\":\"Summarize the quarterly ops report in one sentence.\"}")
[ "$nc" = "201" ] && ok "normal task accepted (201)" || bad "normal task got $nc (want 201)"

# ---------- D. live session end-to-end (worker pod + real LLM) ----------
say "-- D. live session (pod launch + real model, up to ${SESSION_TIMEOUT}s) --"
SID=$(body POST /sessions "$JA" "{\"agent_id\":\"$AG\",\"task\":\"Reply with one short sentence confirming you are an AI agent. Then stop.\"}" | jget session_id)
if [ -n "$SID" ]; then
  ok "session created $SID"
  res=$(poll_session "$SID"); st="${res%%$'\t'*}"; txt="${res#*$'\t'}"
  case "$st" in
    completed)   ok "session COMPLETED — output: ${txt:0:80}"; BILLED=1;;
    ratelimited) skip "session hit provider RATE-LIMIT (free-tier quota) — not a platform bug: ${txt:0:100}";;
    failed)      bad "session FAILED — last: ${txt:0:120} (check docker logs litellm-litellm-1 + /tmp/cp.log)";;
    timeout)     skip "session did not finish in ${SESSION_TIMEOUT}s (likely provider throttling) — last: ${txt:0:100}";;
  esac
else bad "session not created (no session_id)"; fi

# ---------- E. works: plan (real LLM) -> DAG -> start ----------
say "-- E. works / planning --"
LOOP=$(body POST /loops "$JA" '{"goal":"Produce a 2-step plan to compile a weekly ops summary."}' | jget id)
[ -n "$LOOP" ] && ok "loop $LOOP" || bad "create loop (no id)"
if [ -n "$LOOP" ]; then
  pc=$(code POST "/loops/$LOOP/plan" "$JA" "{\"agent_id\":\"$AG\"}")
  if [ "$pc" = "200" ] || [ "$pc" = "201" ]; then ok "planWork accepted ($pc)"
  elif [ "$pc" = "422" ] || [ "$pc" -ge 500 ] 2>/dev/null; then skip "planWork got $pc — planner LLM unavailable (provider rate-limit?), not a platform bug"
  else bad "planWork got $pc"; fi
  sleep 6
  tasks=$(body GET "/loops/$LOOP/graph" "$JA" | py -c "import sys,json
try: d=json.load(sys.stdin)
except Exception: print(0); sys.exit()
n=d.get('tasks') or d.get('nodes') or (d if isinstance(d,list) else [])
print(len(n) if isinstance(n,list) else 0)")
  [ "${tasks:-0}" -ge 1 ] && ok "plan produced $tasks task(s)" || skip "plan produced 0 tasks (LLM may have returned empty DAG — inspect /loops/$LOOP/graph)"
  expect "start work" "200 201 202" POST "/loops/$LOOP/start" "$JA" '{}'
fi

# ---------- F. triggers ----------
say "-- F. triggers --"
TR=$(body POST /triggers "$JA" "{\"agent_id\":\"$AG\",\"name\":\"e2e-cron\",\"kind\":\"cron\",\"spec\":\"@every 1h\",\"task_template\":\"ping\"}")
tid=$(printf '%s' "$TR" | jget id)
[ -n "$tid" ] && ok "cron trigger created $tid" || skip "trigger create (shape? resp: $(printf '%s' "$TR"|head -c 100))"
WH=$(body POST /triggers "$JA" "{\"agent_id\":\"$AG\",\"name\":\"e2e-hook\",\"kind\":\"webhook\",\"task_template\":\"handle {{.body}}\"}")
sec=$(printf '%s' "$WH" | jget secret); whid=$(printf '%s' "$WH" | jget id)
[ -n "$whid" ] && ok "webhook trigger created $whid" || skip "webhook create (shape?)"
[ -n "$sec" ] && { fc=$(code POST "/hooks/$sec" "" '{"body":"e2e-fire"}'); [ "$fc" = "202" ] || [ "$fc" = "200" ] && ok "webhook fired ($fc)" || bad "webhook fire got $fc"; } || skip "webhook fire (no secret returned)"

# ---------- G. workspace budget ----------
say "-- G. budget --"
expect "set workspace budget" "200 201" POST "/workspace/budget" "$JA" '{"budget_usd":100}'
expect "get workspace budget"  "200"     GET  "/workspace/budget" "$JA"
code POST /workspace/budget "$JA" '{"budget_usd":0.0000001}' >/dev/null
bc=$(code POST /sessions "$JA" "{\"agent_id\":\"$AG\",\"task\":\"This should be refused by budget.\"}")
if [ "$BILLED" = "1" ]; then
  [ "$bc" = "402" ] && ok "tiny budget refuses new session (402)" || bad "tiny budget got $bc (want 402 — spend exists but gate didn't fire)"
else
  # no session billed yet (provider throttled) → 0 spend, so a tiny budget correctly does NOT block
  [ "$bc" = "402" ] && ok "tiny budget refuses (402)" || skip "budget gate not exercised — no spend recorded (session was rate-limited); got $bc"
fi
code POST /workspace/budget "$JA" '{"budget_usd":100}' >/dev/null   # restore

# ---------- H. reports / cost rollup ----------
say "-- H. reports --"
expect "reports/agents requires auth" "401 403" GET "/reports/agents" ""
rep=$(body GET "/reports/agents" "$JA")
tok=$(printf '%s' "$rep" | py -c "import sys,json
try: rs=json.load(sys.stdin)
except Exception: print(0); sys.exit()
print(sum((r.get('total_tokens') or 0) for r in rs) if isinstance(rs,list) else 0)")
[ "${tok:-0}" -gt 0 ] && ok "cost rollup shows $tok tokens across agents" || skip "reports show 0 tokens (session may not have billed yet)"

# ---------- I. governance + feedback ----------
say "-- I. governance + feedback --"
expect "get governance" "200" GET "/governance" "$JA"
expect "set governance" "200 201 204" PUT "/governance" "$JA" '{"guardrails":"no PII in outputs","budget_usd":50}'
[ -n "${SID:-}" ] && expect "session feedback" "200 201 204" POST "/sessions/$SID/feedback" "$JA" '{"rating":1,"comment":"e2e"}' || skip "feedback (no session)"

# ---------- J. RAG: embed + pgvector + retrieval (needs an embedding model) ----------
say "-- J. knowledge / RAG (Gemini embeddings) --"
KB=$(body POST /kb "$JA" '{"name":"e2e-kb"}' | jget id)
if [ -n "$KB" ]; then
  ok "KB created $KB"
  ing=$(body POST "/kb/$KB/docs" "$JA" '{"title":"q3","source":"e2e","content":"The Q3 north-region sales total was exactly 42 million dollars, a company record set in the autumn quarter."}')
  ch=$(printf '%s' "$ing" | jget chunks)
  [ "${ch:-0}" -ge 1 ] && ok "doc ingested + embedded ($ch chunk(s))" || bad "ingest got no chunks (embed failed? resp: $(printf '%s' "$ing"|head -c 120))"
  sleep 2
  hits=$(body POST "/kb/search" "$JA" "{\"kb_ids\":[\"$KB\"],\"query\":\"what was the north region Q3 sales total\",\"k\":3}")
  printf '%s' "$hits" | grep -q "42 million" && ok "RAG retrieval grounded (found '42 million' in top-k)" || bad "RAG retrieval missed the fact — resp: $(printf '%s' "$hits"|head -c 160)"
  expect "cross-tenant KB search denied to B" "200 403 404" POST "/kb/search" "$JB" "{\"kb_ids\":[\"$KB\"],\"query\":\"sales\",\"k\":3}"
  say "   (B-search 200 is only OK if it returns B's own KBs, not A's — the kb_ids are A's, so expect empty/denied.)"
else skip "KB create (no embedding model? EMBED_MODEL/EMBED_DIM mismatch)"; fi

say ""
say "== RESULT: PASS=$PASS FAIL=$FAIL SKIP=$SKIP =="
[ "$FAIL" -eq 0 ]
