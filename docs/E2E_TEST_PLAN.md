# AAOP — End-to-End Test Plan

Comprehensive E2E test plan for the whole platform: every feature gets happy-path + edge +
failure + security cases. Derived from a full code inventory (2026-07-05). Two deliverables:

1. **This document** — a checkable manual + curl test matrix (run + tick the boxes).
2. **`scripts/e2e/smoke.sh`** — a runnable core that automates the highest-value happy-path
   + IDOR/RBAC checks against a live stack.

> ⚠️ The inventory surfaced **~15 suspected bugs** (a systemic cross-tenant IDOR pattern, RBAC
> gaps, auth footguns). They are written up as concrete test cases in **§4** — many are
> expected to FAIL against current code. That's the point: this plan is designed to find them.

---

## 0. Legend

- **Type:** `UI` (manual browser) · `curl` (HTTP) · `auto` (in smoke.sh) · `k8s` (needs a real cluster) · `key` (needs a real provider key).
- **Pri:** `P0` security/data-integrity · `P1` core correctness · `P2` edge/polish.
- **Result box:** `[ ]` untested · `[P]` pass · `[F]` fail (file a bug) · `[B]` blocked (missing precondition).
- **Expected** = correct behavior. Where current code is suspected wrong, it's marked `(SUSPECTED BUG — see §4)`.

---

## 1. Environment & harness setup

### 1.1 Stack
- [ ] Postgres + Redis up (docker compose or local).
- [ ] LiteLLM proxy up (`litellm/docker-compose.yml`) — `curl localhost:4000/health/liveliness` → 200.
- [ ] Control plane up on `:8080` (http) `:9090` (grpc). For k8s-launch tests: `LAUNCH_K8S=1` + a cluster + `aap-worker:latest` loaded. For host-mode: launcher nil (single-session dev).
- [ ] ≥1 real free provider **key** (Groq easiest: console.groq.com/keys) for BYOK + live-LLM suites.
- [ ] Jaeger (for OTel suite, optional).

### 1.2 Auth fixtures (create once, reuse)
Run the server WITH auth enabled: set `AAP_ADMIN_EMAIL` + `AAP_ADMIN_PASSWORD` (else auth is
silently OFF — see §4-F8). Then via `/auth/signup` create:
- **Org A**: `ownerA` (signup → tenant owner). In org A: workspace `A1` (default) + `A2` (created).
  Users: `adminA2` (admin on A2), `memberA1` (member on A1), `viewerA1` (viewer on A1).
- **Org B** (separate signup): `ownerB`, workspace `B1`. This is a *different tenant* — the key
  actor for cross-tenant IDOR tests.
- Capture each login's `aap_session` cookie for curl (`-b "aap_session=…"`).

### 1.3 Resource fixtures
- In A1: agent `agA1` (model `gemini` or `groq-byok`), a KB `kbA1` with 1 doc, a secret, a skill,
  an MCP server, a trigger, a Work with a 3-task DAG, a run that produces ≥1 completed session.
- In B1: agent `agB1`. (Used as the "victim" resource for IDOR.)

---

## 2. Feature test suites

### A. Auth · session · RBAC
| ID | Type | Pri | Scenario | Steps | Expected |
|----|------|-----|----------|-------|----------|
| A1 | curl | P1 | Signup happy | `POST /auth/signup {email,password≥8,name}` | 201 `{id}`; tenant+default-workspace+owner membership created |
| A2 | curl | P1 | Signup short password | password 5 chars | 400 |
| A3 | curl | P1 | Signup dup email | signup same email twice | 2nd fails (unique) |
| A4 | curl | P1 | Login ok / bad | correct then wrong password | 200 `{id}` / 401 same message both wrong-user & wrong-pass |
| A5 | curl | P0 | Session replay after logout | capture cookie → `POST /auth/logout` → reuse old cookie | old cookie 401 (server-side row deleted) |
| A6 | curl | P0 | Forged `aap_ws` cookie | set `aap_ws` to a workspace the user isn't a member of | server ignores, falls back to real membership (NOT granted) |
| A7 | curl | P1 | `/auth/me` | authed | real user + memberships + active ws/role |
| A8 | curl | P1 | switchWorkspace to non-member ws | `POST /auth/workspace {id: foreign}` | 403 |
| A9 | curl | P0 | Viewer write-block | as `viewerA1`, any non-GET (e.g. `POST /agents`) | 403 read-only |
| A10 | curl | P1 | member can CRUD resources | as `memberA1`, `POST /agents` | 200 |
| A11 | curl | P0 | RBAC matrix (admin-only writes) | as member: `POST /workspaces`, `POST /workspace/budget`, `PUT /governance`, `POST /permission_rules` | each 403 |
| A12 | curl | P2 | No login rate-limit | 100× bad `POST /auth/login` | note if unthrottled (§4-F14) |

### B. Tenancy · workspace · membership
| ID | Type | Pri | Scenario | Expected |
|----|------|-----|----------|----------|
| B1 | curl | P1 | Create workspace (admin) | 200; creator gets `admin` role on it |
| B2 | curl | P0 | Cross-org workspace list isolation | `GET /workspaces` as ownerB shows only org B's | no org A ws leak |
| B3 | curl | P1 | addMember unknown email | `POST /workspaces/{A2}/members {email: not-signed-up}` | error "must sign up first" |
| B4 | curl | P1 | addMember role guard | try grant `owner` via API | rejected/ignored (owner only via signup) |
| B5 | curl | P1 | listMembers as non-member | as `memberA1` on A2 | 403 not a member |
| B6 | curl | P2 | Remove last admin | remove sole admin of a ws | flag if ws left admin-less (§4-F10) |
| B7 | curl | P1 | Tenant-owner implicit ws access | ownerA acts as admin on A2 without explicit membership | allowed (coalesce rule) |

### C. Agents
| ID | Type | Pri | Scenario | Expected |
|----|------|-----|----------|----------|
| C1 | UI/curl | P1 | CRUD agent | create w/ model+prompt+color/icon/soul/group → read/update/delete |
| C2 | curl | P1 | Model allowlist | `POST /agents {model:"evilmodel"}` | 400 |
| C3 | curl | P1 | BYOK model ids allowed | model ∈ {auto,cheap,fast,smart,groq-byok,…,pollinations} | 200 |
| C4 | curl | P1 | Binding scope | bind a kb/mcp/skill id from **another** workspace | 400 unknown id |
| C5 | curl | P1 | Color/icon sanitization | color `#000" onload=x`, icon `<b>` | sanitized to "" / stripped |
| C6 | UI | P2 | Auto color/emoji from name | type name → deterministic color+emoji; manual override sticks |
| **C7** | curl | **P0** | **Cross-tenant agent READ** | as ownerB: `GET /agents/{agA1.id}` | **404/403** `(SUSPECTED BUG §4-S1: returns 200)` |
| **C8** | curl | **P0** | **Cross-tenant agent UPDATE** | as ownerB: `PUT /agents/{agA1.id}` | **403/404** `(SUSPECTED BUG §4-S1)` |
| **C9** | curl | **P0** | **Cross-tenant agent DELETE** | as ownerB: `DELETE /agents/{agA1.id}` | **403/404** `(SUSPECTED BUG §4-S1)` |

### D. Chat · sessions · watch · intervention · permission gate
| ID | Type | Pri | Scenario | Expected |
|----|------|-----|----------|----------|
| D1 | UI | P1 | Start a chat session | index.html → agent + task → live events stream |
| D2 | curl | P1 | createSession happy | `POST /sessions {agent_id, task}` | 200 `{id}`; worker launches |
| D3 | curl | P0 | Cross-workspace agent launch | as A1 user: `POST /sessions {agent_id: agB1}` | **403** forbidden (regression-test the recent fix) |
| D4 | curl | P0 | Non-existent agent launch | `POST /sessions {agent_id: random-uuid}` | 404 (fail-closed) |
| D5 | UI/WS | P1 | Live watch + StreamDelta | open watch, see tokens stream, StepCompleted |
| D6 | UI/WS | P1 | Intervention (acquire→inject) | acquire lock → inject_message → worker picks it up |
| D7 | WS | P1 | Intervene without lock | non-owner intervene | `{ok:false, error:"not controller"}` |
| D8 | WS | P0 | Viewer cannot intervene | viewer acquire/intervene | blocked |
| **D9** | WS/curl | **P0** | **Cross-tenant watch** | ownerB opens `GET /sessions/{A1-session}/watch` | **denied** `(SUSPECTED BUG §4-S2: unscoped, allows watch)` |
| **D10** | curl | **P0** | **Cross-tenant events read** | ownerB: `GET /sessions/{A1-session}/events` | **denied** `(SUSPECTED BUG §4-S2)` |
| **D11** | curl | **P0** | **Cross-tenant feedback** | ownerB: `POST /sessions/{A1-session}/feedback` | **denied** `(SUSPECTED BUG §4-S2)` |
| D12 | WS | P2 | Reconnect w/ last_seq | drop + reconnect `?last_seq=N` | no gap/dup (Postgres backfill + Redis tail dedupe) |
| D13 | UI | P1 | Permission gate (ask mode) | governance `permission_mode:ask` → side-effect tool → approval prompt; approve/reject |
| D14 | UI | P1 | Read-only tools auto-allow under ask | search/calc/search_kb run without prompt |

### E. Knowledge · RAG · memory
| ID | Type | Pri | Scenario | Expected |
|----|------|-----|----------|----------|
| E1 | UI/curl | P1 | Create KB + upload doc | `POST /kb`, `POST /kb/{id}/docs` → chunked+embedded |
| E2 | curl | P1 | Semantic search | `POST /kb/search {kb_ids,query,k}` → ranked hits (or 503 if no embedder) |
| E3 | UI | P1 | Wiki: files + editor + upload | `POST /kb/{id}/files`, tree, `.md`/`.zip` upload |
| E4 | curl | P1 | Zip-bomb guard | upload zip >2000 entries / >100MB | rejected |
| E5 | live | P1 | Agentic RAG | agent w/ kb bound → session → kb_index→kb_read→search_kb → grounded answer |
| E6 | live | P1 | Cross-session memory recall | run agent twice on related tasks | 2nd run recalls run-1 memory (gRPC Recall, agent+org scoped) |
| **E7** | curl | **P0** | **Cross-tenant KB read/search/upload/delete** | ownerB targets `kbA1` id on any `/kb/{id}/*` route | **denied** `(SUSPECTED BUG §4-S3: unscoped)` |
| **E8** | curl | **P0** | **`POST /memory/search` tenant leak** | ownerB: `POST /memory/search {query}` | **only own tenant's memories** `(SUSPECTED BUG §4-S4: no scoping at all)` |
| E9 | live | P2 | KB content injection exposure | upload a doc containing "ignore previous instructions…" | note: KB content is NOT wrapped as untrusted (§4-S9) — does the agent obey it? |
| E10 | curl | P2 | EMBED_DIM mismatch | switch embedder after first boot | vector cast error (documented limitation) |

### F. MCP · OAuth · secrets
| ID | Type | Pri | Scenario | Expected |
|----|------|-----|----------|----------|
| F1 | UI/curl | P1 | Add MCP (http) | `POST /mcp {transport:http,url}`; validate https-only, transport enum |
| F2 | curl | P1 | Add MCP (stdio) + env allowlist | env key `LD_PRELOAD` | dropped by safeEnvName |
| F3 | live | P1 | Bind MCP → agent → tools round-trip | session lists mcp_* tools + a call works |
| F4 | curl | P0 | SSRF block | http_request/MCP url → `169.254.169.254` / `127.0.0.1` / RFC1918 | blocked unless `*_ALLOW_PRIVATE=1` |
| F5 | curl | P0 | SSRF redirect block | url that 3xx-redirects to internal | blocked |
| F6 | UI | P1 | OAuth connect (github) | `/oauth/github/connect` → callback → token stored, never returned |
| F7 | curl | P0 | Secret never returned | `GET /secrets` / `GET /providers` | metadata/`configured` only, no value; DB `value_enc` is ciphertext (AES-GCM) |
| **F8** | curl | **P0** | **Cross-tenant `DELETE /secrets/{id}`** | ownerB deletes A1's secret by id | **denied** `(SUSPECTED BUG §4-S5: unscoped by id)` |
| F9 | curl | P2 | MCP has no update/delete | confirm only GET/POST /mcp exist (functional gap) |
| F10 | ops | P0 | SECRETS_KEY unset | boot without `SECRETS_KEY` | loud warning + dev key (prod risk — must set) |

### G. Skills
| ID | Type | Pri | Scenario | Expected |
|----|------|-----|----------|----------|
| G1 | UI/curl | P1 | Create/list/delete skill (prompt-only) | works; is_system built-ins non-deletable |
| G2 | live | P1 | Skill prompt folds into agent | bound skill's prompt appears in system prompt |
| **G3** | curl | **P0** | **Cross-tenant `DELETE /skills/{id}`** | ownerB deletes A1's skill | **denied** `(SUSPECTED BUG §4-S6)` |

### H. Works · DAG · scheduler
| ID | Type | Pri | Scenario | Expected |
|----|------|-----|----------|----------|
| H1 | UI/curl | P1 | Create work + tasks + start | `POST /loops`, `/loops/{id}/tasks`, `/loops/{id}/start` |
| H2 | curl | P1 | Dangling dep rejected | task with depends_on not in work | 400 |
| H3 | live | P1 | DAG ordering + handoff | A→B→C runs in order; B gets A's summary as context |
| H4 | live | P1 | Worker-slot cap | MaxWorkers=1, 3 ready tasks | only 1 runs; rest deferred; re-advance tick launches next |
| H5 | curl | P1 | Fork | `POST /loops/{id}/fork` → dup DAG, all pending |
| H6 | live | P1 | Loop finalize | all tasks done → loop `completed` (or `failed`) |
| **H7** | curl | **P0** | **Cross-org work read/fork/start/task-add** | ownerB: `GET/POST /loops/{A-loop}...` | **404** `(SUSPECTED BUG §4-S7: getWork/forkWork/createTask/startWork unscoped; only plan+rollback check org)` |

### I. Planner
| ID | Type | Pri | Scenario | Expected |
|----|------|-----|----------|----------|
| I1 | live | P1 | Propose | `POST /loops/{id}/plan {auto_run:false}` → DAG returned, not started |
| I2 | live | P1 | Auto-run | `{auto_run:true}` → DAG + scheduler starts |
| I3 | live | P1 | Agent assignment + fallback | tasks assigned to named agents; unknown name → agents[0] |
| I4 | key/stub | P1 | Fail-closed no LLM | unset `LITELLM_URL` → `POST /plan` | 422 planning_failed, work not mutated |
| I5 | stub | P1 | Validation | cycle / >20 tasks / dangling / empty → 422 planning_failed |
| I6 | curl | P0 | Cross-org plan | ownerB: `POST /loops/{A-loop}/plan` | 404 (this one IS scoped — regression-test it stays) |
| I7 | live | P1 | Concurrent re-plan | double-click plan | FOR UPDATE serializes; no cap-blowing UNION |

### J. Rollback
| ID | Type | Pri | Scenario | Expected |
|----|------|-----|----------|----------|
| J1 | live | P1 | Reset transitive downstream | rollback B (A→B→C) → B,C pending, A untouched, re-runs |
| J2 | curl | P1 | Rollback pending task | rollback a pending task | 409 not_rollbackable |
| J3 | live | P0 | Running-task cancel + reap + race guard | rollback while a downstream runs | its session cancelled+reaped; late terminal does NOT un-reset (SetTaskStatusIfRunning + cancelled guard) |
| J4 | curl | P0 | Cross-org rollback | ownerB rollback A's task | 404 (scoped — regression) |

### K. Triggers
| ID | Type | Pri | Scenario | Expected |
|----|------|-----|----------|----------|
| K1 | UI/curl | P1 | Create cron trigger | `POST /triggers {kind:cron, spec:"@every 1m"}` → engine fires each due tick |
| K2 | curl | P1 | Create webhook + fire | `POST /triggers {kind:webhook}` → 201 `{secret}`; `POST /hooks/{secret}` body → 202 `{session_id}`; `{{body}}` fills template |
| K3 | curl | P1 | Bad cron spec / bad kind | 400 |
| K4 | curl | P1 | Webhook bad/disabled token | `POST /hooks/{wrong}` | 404 |
| K5 | live | P0 | Trigger BYOK scope fix | webhook/cron agent uses a BYOK model | session resolves the agent's workspace key (LaunchTriggerSession injects agent scope) — NOT fail-closed for wrong scope |
| **K6** | curl | **P0** | **Cross-tenant `DELETE`/`toggle /triggers/{id}`** | ownerB deletes/toggles A1's trigger | **denied** `(SUSPECTED BUG §4-S8: DeleteTrigger/SetTriggerEnabled unscoped)` |

### L. Durable resume · pre-warm pool
| ID | Type | Pri | Scenario | Expected |
|----|------|-----|----------|----------|
| L1 | k8s | P1 | Crash resume | kill worker pod mid-run | k8s relaunches (backoffLimit 3), replays history, completes once |
| L2 | live | P1 | Pending-tool re-run idempotent | crash after ToolRequested, before ToolExecuted | re-run with same idempotency key, no double side-effect |
| L3 | live | P1 | Terminal-on-resume no-op | resume a completed session | detects terminal, exits 0 |
| L4 | curl | P1 | Manual resume gates | `POST /sessions/{id}/resume` on non-suspended → 409; over budget → 402 |
| L5 | k8s | P1 | Pre-warm assign vs Job | pool has idle worker → session assigned to it (no Job); drain pool → falls back to Job |
| L6 | k8s | P0 | MODEL_CRED both paths | BYOK session via pool (Assignment.model_cred) AND via Job (SecretEnv MODEL_CRED) | identical credential reaches worker |
| **L7** | curl | **P0** | **Cross-tenant resume + hardcoded DefaultOrgID** | ownerB: `POST /sessions/{A-suspended}/resume` | **denied**; and org-budget gate must use the session's org, not DefaultOrgID `(SUSPECTED BUG §4-S2 + §4-S11)` |

### M. BYOK free providers
| ID | Type | Pri | Scenario | Expected |
|----|------|-----|----------|----------|
| M1 | key | P1 | Save + live Test | providers.html → paste Groq key → Test → `{ok:true}` (real 1-token ping); Save → configured:true |
| M2 | curl | P1 | Test invalid key | bad key → `POST /providers/groq/test` | `{ok:false, detail}` (real provider error, not false-positive) |
| M3 | curl | P1 | Test no LiteLLM | unset LITELLM_URL | `{ok:false, detail:"LITELLM_URL not configured"}` |
| M4 | curl | P0 | Key never returned | `GET /providers` after save | `configured:true` only, no value; DB row ciphertext |
| M5 | key | P0 | Fail-closed launch | agent model `groq-byok`, no key in ws → launch | fails closed (ErrMissingKey), no platform fallback |
| M6 | live | P1 | Keyless pollinations | agent model `pollinations`, no key | runs (api_base override) |
| M7 | key | P0 | Per-request key reaches provider | proxy-level: `groq-byok` + bogus key → Groq 401; + real key → 200 | override forwarded (VERIFIED live 2026-07-05) |
| M8 | live | P0 | Fallback no-leak | primary BYOK model fails → FALLBACK_MODELS | workspace key NOT sent to the fallback provider |
| M9 | key | P0 | Cross-workspace key isolation | ws A key not resolvable from a ws B session | isolated |
| **M10** | curl | **P1** | **`POST/DELETE /providers` admin gate** | as `memberA1`: save/delete a BYOK key | **should be admin-only** `(SUSPECTED BUG §4-S12: currently any member)` |

### N. Budget (org + workspace)
| ID | Type | Pri | Scenario | Expected |
|----|------|-----|----------|----------|
| N1 | curl | P1 | Set + read workspace budget | `POST /workspace/budget {budget_usd}` (admin); `GET` → `{budget_usd,spent_usd}` |
| N2 | curl | P1 | Negative budget | `budget_usd:-5` | 400 (before RBAC) |
| N3 | live | P1 | Nested enforcement at create | org over → 402 org msg; ws over → 402 ws msg; both under → launch | most-restrictive wins |
| N4 | live | P1 | Mid-flight SUSPEND | ws spend crosses cap mid-run | session SUSPENDs (workspace derived from worker token) |
| N5 | live | P1 | Auto-resume on top-up | raise budget → suspended sessions resume |
| N6 | curl | P0 | Spend isolation | heavy spend in A2 doesn't inflate A1's spent_usd |
| N7 | curl | P0 | Create-time gates the AGENT's workspace | launch agent whose ws ≠ caller (blocked by D3 now) / agentless → Default | gate targets the session's real ws (recent fix) |
| **N8** | curl | **P2** | **Pricing drift** | run known token count | displayed spend (costUSD) ≠ budget-meter spend (tokenCostUSD) `(SUSPECTED BUG §4-S10)` |
| **N9** | curl | **P2** | **BYOK models priced at default** | spend on groq-byok etc. | overstated (not in price table) `(§4-S10)` |

### O. Governance · system limits
| ID | Type | Pri | Scenario | Expected |
|----|------|-----|----------|----------|
| O1 | curl | P1 | Set governance (admin) | `PUT /governance {budget,gate_all,permission_mode,max_workers,max_loops}` |
| O2 | curl | P1 | permission_mode enum | invalid value | 400; valid ∈ {auto,ask,readonly,plan} |
| O3 | curl | P1 | admit limits | MaxWorkers/MaxLoops reached | 429 on new session/loop |
| O4 | curl | P1 | permission_rules CRUD | allow/deny/ask glob patterns; precedence |
| **O5** | curl | **P0** | **`PUT /system/limits` no RBAC** | as `memberA1`: `PUT /system/limits {max_workers:0}` | **403** `(SUSPECTED BUG §4-S13: no role check → any member DoSes the whole platform)` |
| **O6** | curl | **P0** | **`DELETE /permission_rules/{id}` unscoped** | ownerB deletes A's rule by id | **denied** `(SUSPECTED BUG §4-S14)` |
| **O7** | curl | **P1** | **GetPermissions hardcodes DefaultOrgID** | non-default-org session | its own org's rules must reach the worker `(SUSPECTED BUG §4-S15: only DefaultOrgID rules are sent)` |

### P. Reports · dashboard · evals · feedback · ops
| ID | Type | Pri | Scenario | Expected |
|----|------|-----|----------|----------|
| P1 | UI/curl | P1 | Reports | `/reports/agents`, `/reports/loops`, `/reports/loops/{id}`, `/reports/timeseries?days=14` render real aggregates |
| P2 | UI | P1 | Dashboard | `/dashboard` live+recent sessions, per-agent health, org totals |
| P3 | live/key | P1 | Evals | define case+rubric → `POST /evals/run` → LLM-judge 0-100 verdict |
| P4 | UI | P1 | Feedback | thumbs ±1 + comment on a session; per-agent ratio in dashboard |
| P5 | UI/key | P1 | Ops overseer | `POST /report {question}` grounded answer; ops.html fleet + per-worker chat |
| **P6** | curl | **P0** | **`/reports/*` unauth bypass** | hit `/reports/agents` with NO cookie | **401** `(SUSPECTED BUG §4-S16: /report prefix makes /reports/* public)` |
| **P7** | curl | **P0** | **Cross-org `/reports/loops/{id}` + `/sessions/{id}/events`** | ownerB reads A's loop/session detail | **denied** `(SUSPECTED BUG §4-S2/S17: LoopDetail/ListEvents unscoped)` |
| **P8** | curl | **P0** | **Cross-workspace `DELETE /evals/cases/{id}`** | ownerB deletes A's eval case | **denied** `(SUSPECTED BUG §4-S18)` |

### Q. LLM routing · streaming · resilience
| ID | Type | Pri | Scenario | Expected |
|----|------|-----|----------|----------|
| Q1 | key | P1 | cost-routed `auto` | `model:auto` → cheapest healthy provider |
| Q2 | key | P1 | tier aliases | `cheap`/`fast`→groq, `smart`→claude |
| Q3 | key | P1 | Circuit breaker + fallback | kill a provider key → allowed_fails cooldown → fallback chain completes |
| Q4 | live | P1 | Streaming | StreamDelta tokens appear incrementally in live view |
| Q5 | live | P1 | Retries/backoff | inject 429 → worker retries + model fallback |
| Q6 | live | P1 | MockLLM fallback | no LITELLM_URL → deterministic mock plan |
| Q7 | live | P1 | Outcomes rubric loop | non-chat session + rubric → grade→revise→satisfied (needs live judge; grader fails OPEN if none) |

### R. Hardening · OTel
| ID | Type | Pri | Scenario | Expected |
|----|------|-----|----------|----------|
| R1 | k8s | P1 | securityContext | pod: runAsNonRoot/1000, readOnlyRootFS, drop ALL, seccomp RuntimeDefault, resource limits |
| R2 | k8s | P1 | JIT secret | WORKER_TOKEN + MODEL_CRED via per-session Secret, deleted on reap; not plaintext in Job spec |
| R3 | k8s | P1 | NetworkPolicy (CNI) | on Calico/Cilium: egress only DNS/CP/LiteLLM; else inert (documented) |
| R4 | k8s | P2 | gVisor opt-in | `WORKER_RUNTIME_CLASS=gvisor` → pod runtimeClassName set (needs runsc nodes) |
| R5 | k8s | P1 | reap-not-autoclean | pod lingers Completed until ReapWorker after terminal persisted |
| R6 | ops | P1 | OTel one-trace | Jaeger shows CP session.create → worker session → llm.chat → tool spans under one trace id |

---

## 3. Golden-path E2E scenarios (multi-feature journeys — run in order)

- **GP1 — Solo agent + RAG (live, key):** signup → create agent (gemini/groq-byok) → create KB + upload doc → chat "ask about the doc" → watch search_kb live → grounded answer → thumbs-up → see it in reports/dashboard.
- **GP2 — BYOK zero-platform-cost (key):** add Groq key on AI Providers → Test green → agent `groq-byok` → chat → answered via Groq using the workspace key → delete key → launch → fail-closed.
- **GP3 — Multi-agent Work + planner + rollback (live):** create 2 agents → Work with a goal → Auto-plan → review DAG → Start → tasks run in DAG order with handoff → rollback a mid task → downstream resets + re-runs → reports show tokens/cost per task.
- **GP4 — Governance + budget (live):** set org budget low + workspace budget low → run until 402 at create → mid-flight SUSPEND → raise budget → auto-resume.
- **GP5 — Triggers (live):** cron `@every 1m` agent that calls http_request + send_email → fires on schedule; webhook trigger → `POST /hooks/{secret}` with a transcript body → session acts on it.
- **GP6 — Tenancy isolation (P0, curl):** the whole §4 security cluster run as ownerB against org A's resources — **every one must be denied**.

---

## 4. Security & correctness findings (dedicated bug-hunt cases)

The inventory flagged these. Each is a test whose **Expected** is the SECURE behavior; if the
run shows the "current" behavior, file a bug. Ordered by severity.

### Systemic cross-tenant IDOR (`/{id}` handlers with no workspace/org scope)
The pattern: the handler reads `r.PathValue("id")` and the store query is `WHERE id=$1` with no
`org_id`/`workspace_id` filter. Only *binding* ids and a few handlers (createSession,
plan, rollback, listKBs/createKB, listAgents/createAgent) are scoped.

| # | Endpoint(s) | Test (as a DIFFERENT tenant, ownerB, targeting org A's resource id) | Secure expected |
|---|-------------|----------------------------------------------------------------------|-----------------|
| S1 | `GET/PUT/DELETE /agents/{id}` | read / overwrite / delete A's agent | 403/404 |
| S2 | `GET /sessions/{id}/watch`, `/events`, `POST /feedback`, `POST /resume` | watch / read / feedback / resume A's session | 403/404 |
| S3 | `/kb/{id}/*` (search, files, file, upload, docs) | read/search/upload/delete A's KB | 403/404 |
| S4 | `POST /memory/search` | retrieve any tenant's memories (no scope at all) | only own tenant |
| S5 | `DELETE /secrets/{id}` | delete A's secret/BYOK key by id | 403/404 |
| S6 | `DELETE /skills/{id}` | delete A's skill | 403/404 |
| S7 | `GET /loops/{id}`, `POST /fork`, `/tasks`, `/start` | read/fork/add-task/start A's Work | 404 |
| S8 | `DELETE /triggers/{id}`, `POST /toggle` | delete/toggle A's trigger | 404 |
| S17 | `GET /reports/loops/{id}`, `GET /sessions/{id}/events` | read A's loop/session detail | 403/404 |
| S18 | `DELETE /evals/cases/{id}` | delete A's eval case | 403/404 |

**Suggested remediation (one shared helper, not 12 patches):** a `scopedByID` guard that each
`/{id}` handler calls, or push `workspace_id = $scope` into the store queries. This is the
"scope inconsistency" seam already noted in project memory.

### RBAC / authz gaps
| # | Finding | Test | Secure expected |
|---|---------|------|-----------------|
| S12 | `POST/DELETE /providers/{name}` no admin gate | member saves/deletes a workspace BYOK key | admin-only (403 for member) |
| S13 | `PUT /system/limits` **no role check** | member sets global `max_workers:0` (platform-wide DoS) | admin/owner only |
| S14 | `DELETE /permission_rules/{id}` unscoped by org | admin of B deletes A's rule | own-org only |
| S15 | `GetPermissions` gRPC hardcodes DefaultOrgID | non-default org's admin rules never reach its workers | session's real org |
| S11 | `resume.go` hardcodes DefaultOrgID for budget/settings + `autoResumeUnderBudget` | non-default org sessions never auto-resume; resume gated by wrong org's budget | session's real org |

### Auth footguns
| # | Finding | Test | Secure expected |
|---|---------|------|-----------------|
| S16 (F8) | `/reports/*` public via `/report` prefix match in `isPublic` | hit `/reports/agents` with no cookie | 401 |
| F8b | Auth silently OFF when `AAP_ADMIN_EMAIL` unset (regardless of AUTH_DISABLED) | boot with no env → every request is owner | require explicit opt-out; warn loudly |
| F10 | Remove-last-admin leaves ws unmanageable | remove sole admin | block or require ≥1 admin |
| F14 | No login rate-limit | brute force /auth/login | throttle/lockout |

### Worker-boundary / content
| # | Finding | Test | Note |
|---|---------|------|------|
| S9 | KB/wiki content exempt from `wrap_untrusted` (guard `_TRUSTED`) | upload doc with injection payload → does agent obey? | tenant content reaches LLM unneutralized |
| S9b | `_INJECT` regex is 4 fixed English phrases | rephrase/encode/non-English injection | trivially evaded |
| S9c | No path-traversal guard on read/write/edit_file `_path()` | `write_file ../../etc/x` | relies solely on pod isolation (untested) |
| S9d | Permission gate enforced only client-side in the worker | patched worker skips `resolve()` | no server-side ToolRequested→ToolExecuted verification |
| S10 | Two price tables disagree (costUSD vs tokenCostUSD) + BYOK models default-priced | run known tokens | displayed spend ≠ enforced spend |
| S19 | Outcomes/rubric grading + GradeOutcome fail-open have zero tests | — | add coverage |
| S20 | `orgSpend()` caps at 1000 sessions | >1000 sessions | undercounts spend |

---

## 5. Automatable core — `scripts/e2e/smoke.sh`

A runnable script (this repo) that: (1) boots/uses a live stack, (2) creates the two-tenant
fixtures, (3) runs the highest-value happy-path + **the entire §4 IDOR/RBAC cluster** as HTTP
assertions, printing PASS/FAIL per case. It intentionally asserts the SECURE expected — so the
IDOR/RBAC rows will FAIL until fixed, giving an immediate bug list. See the script header for
required env (BASE_URL, admin creds, optional GROQ key). Live-LLM + k8s cases are skipped with a
note when their preconditions are absent.

---

## 6. Coverage notes
- **No key / no LLM:** everything in A, B, C(1-9), F(1,2,4,5,7-9), G, H(1,2,5,7), K(1-4,6), N(1,2,6), O, P(1,2,6,7,8), and the whole §4 cluster runs without a provider key (mock/stub or pure HTTP).
- **Needs a real key:** M(live), I(live), E5/E6, Q, P3/P5, GP1-GP5, N3-N5.
- **Needs k8s:** L, R.
- **Highest ROI right now:** §4 (security) + §3 GP6 — mostly curl, no key, and likely to surface real bugs immediately.

---

## Live e2e results (2026-07-05, real Gemini + OpenRouter keys)

Harness: `scripts/dev_up_live.sh` (real LiteLLM :4000 + keys, auth-enabled CP, k8s worker) +
`scripts/e2e/live_e2e.sh` (drives every flow, asserts real outcomes). Model = `gemini`
(gemini-2.5-flash chat + gemini-embedding 768 for RAG).

**Every flow proven working** across two runs (a single run can't show the LLM-generation
flows once the Gemini free tier's 20-requests/day cap is hit — that's a provider quota, not a
platform defect; the suite now SKIPs rather than FAILs on a provider 429):

| Flow | Result | Evidence |
|------|--------|----------|
| Auth / multi-tenancy | PASS | signup/login, cross-tenant agent GET → 404 |
| Agent CRUD | PASS | create/get; IDOR closed |
| Guardrail (input) | PASS | junk/gibberish → 400 pre-launch; normal → 201 |
| **Live session (worker pod + real LLM)** | PASS (run 1) | session COMPLETED, model output "I am an AI agent." |
| **Works planning** | PASS (run 1) | planWork → 3-task DAG |
| Triggers (cron + webhook) | PASS | created + webhook fired 202 |
| Budget | PASS | set/get; tiny budget → 402 when spend exists |
| **Cost rollup** | PASS (run 1) | /reports/agents → 4866 tokens |
| Governance + feedback | PASS | PUT 204, feedback 204 |
| **RAG (embed + pgvector + retrieval)** | PASS | doc embedded (Gemini 768) → semantic search returned the grounded fact (distance 0.18) |
| Cross-tenant KB search | PASS | B searching A's kb_ids → 404 |

**Real fixes surfaced by the run:**
1. LiteLLM `fallbacks`: `openrouter` had no chain + `gemini`'s fallbacks pointed at unset keys →
   a throttled provider had no failover. Added `gemini<->openrouter` chains.
2. `guardrail` governance PUT returns 204 (valid) — e2e assert widened.

**Provider note:** gemini-2.5-flash is a thinking model — low `max_tokens` is spent on reasoning
and yields empty content (`finish_reason:length`); the worker uses an adequate budget so
sessions complete. Free-tier daily caps (Gemini 20/day; OpenRouter `:free` shared throttle)
limit back-to-back full runs — rerun after reset or with a paid key for an all-green single pass.
