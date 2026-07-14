# Manual test checklist (keyless)

Boots the whole stack with stub LLM + stub MCP (no API key) so every feature is
exercisable end-to-end. The stub LLM calls whatever tool the agent has, then
answers from the tool output.

## Bring it up
```bash
bash scripts/dev_up.sh
# → http://localhost:8080   (logs: /tmp/cp.log, /tmp/stub_llm.log, /tmp/stub_connector.log)
```
Tear-down stale processes between runs: dev_up.sh kills ports 4010/4020/8080/9090.

## Automated baseline (run first)
```bash
cd worker && for t in test_loop test_store test_proxy_llm test_agentic test_chat test_mcp test_context; do py tests/$t.py; done
cd control-plane && go test ./internal/inttest/
```
Expect: all green.

## Per-feature checklist

| # | Feature | Page / steps | Expect |
|---|---|---|---|
| 1 | Agent builder | `/agents.html` → New → name, model, check `calc`+`search_kb`, Save. Edit, Delete. | Agent saved; reload shows it; edit persists; delete removes. |
| 2 | Knowledge base | `/knowledge.html` → +KB → select → paste text → Ingest → Search a phrase. | `+N chunks`; search returns the relevant chunk with a distance. |
| 3 | Bind knowledge to agent | `/agents.html` → put the KB id in "Knowledge base IDs" → Save. | Agent's `search_kb` will hit that KB. |
| 4 | Chat (RAG) | `/chat.html` → pick the agent → ask about the ingested doc. | Live bubbles: 🔧 search_kb chip → answer "Based on tool output: …" |
| 5 | Chat multi-turn | send a follow-up message. | Second answer appears; conversation continues (no new session). |
| 6 | Live runtime + intervene | **First turn ON gate:** `/governance.html` → check "gate_all" → Save. Then `/` → task → +Session → **Acquire** → flow STOPS at each 🔧 ToolRequested → Approve/Reject; Pause/Inject between steps. | Run halts at each tool until you Approve; HumanIntervention events appear. (Acquire alone = lock only, doesn't pause. Without gate_all nothing blocks.) Toggle gate_all OFF for free-running features (works/dashboard). |
| 7 | Multi-viewer | open `/` in two tabs, same `?session=` → one **Acquire**. | Both see the live stream; the second tab is read-only (acquire denied). |
| 8 | Memory search | `/` → bottom-right semantic search after a few sessions. | Past sessions ranked by distance; click loads one. |
| 9 | Ephemeral pod | terminal: `kubectl get pods -l app=agent-worker -w` while a session runs. | Pod Pending→Running→(gone). `kubectl get jobs` empty after = reaped. |
| 10 | MCP tool | `/agents.html` → add MCP server name=`clock` url=`http://host.docker.internal:4020/mcp` → bind to an agent → run it. | Agent gains `mcp_clock_get_time`; a run can call it (ToolExecuted). |
| 11 | Multi-agent DAG | `/works.html` → goal → add task A (agent), add task B (agent, depends on A) → Start. | A runs first; when A completes, B starts; work → completed. |
| 12 | Execution graph | `/works.html` → "execution graph ↗" (or `/graph.html?work=<id>`). | SVG DAG with status colors; click a node → its events + time-travel slider; Fork ⑂ duplicates. |
| 13 | Dashboard | `/dashboard.html`. | Totals (sessions/running/tokens/cost), per-agent health, session table; auto-refresh. |
| 14 | Cost budget | `/governance.html` → set Budget below current spend → Save → start a new session at `/`. | Session create blocked (**402** "org budget exceeded"); bar turns red. Reset budget=0 to unblock. |
| 15 | Approval policy | `/governance.html` → toggle "gate_all" → Save → run a session. | Every tool now waits for human approval (gate), even autonomous ones. |
| 16 | Autonomous report | `/governance.html` → Generate status report. | Summary of org state (sessions/tokens/cost/agents). With a real LLM it's prose; keyless = facts. |

## Notes
- Keyless stub answers are mechanical (echo tool output) — content quality needs a real key;
  the **plumbing** of every feature is what this verifies.
- For real RAG embeddings dim, see GOTCHAS (EMBED_DIM); the keyless stack uses dim 16.
- Provider test: with a real key, drop it into `litellm/docker-compose.yml`, set `LITELLM_URL`,
  pick the model in `/agents.html` — same flows, real answers.
