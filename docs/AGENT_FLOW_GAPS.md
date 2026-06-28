# Agent flow — what we do vs Claude Code / LangGraph / SOTA

Honest end-to-end review of our agentic loop against state-of-the-art agent products,
and the gaps that would hurt in production. Goal: use the most effective known methods.

## What our loop does today (`worker/loop.py` `_run_agentic`)
- Build `messages = [system, user]`. system = loop_prompt + agent prompt + skills.
- Offered tools = sandbox terminal (bash/file) + search_kb (if KB) + ask_user + update_task + MCP.
- Loop up to `max_turns` (10 task / 100 chat): drain control (pause/resume/cancel/inject)
  → `ctxmgr.fit()` → one LLM call with tools → emit StepCompleted → if tool_calls run them
  **sequentially** (gate + idempotency + trim to 2000 chars) → else final answer →
  StoreMemory + TaskCompleted.
- Context: `fit()` = ~4-char/token heuristic, drop the middle with a placeholder note.
- LLM: OpenAI SDK → LiteLLM proxy. No streaming, no caching, no retries.

## Gaps (ranked by production impact)

### Tier 1 — cost / UX / reliability (do first)
1. **Prompt caching — MISSING.** We resend the full system+tools+history every turn with
   no `cache_control`. Anthropic/OpenAI prompt caching cuts agentic-loop cost ~up to 90%
   and latency on the cached prefix. This is the single biggest prod cost lever. (Set
   cache breakpoints on system+tools+stable history; LiteLLM passes it through.)
2. **Streaming — MISSING.** We wait for the full completion, then emit. No live token
   stream to the viewers. Claude Code/Cursor stream tokens + tool-call args as they form.
   Our "live" page shows events, not thinking. Big perceived-latency + UX gap.
3. **Retries + model fallback — MISSING.** One API error (429 rate limit, 5xx, timeout)
   → TaskFailed. SOTA: exponential backoff + retry, then fall back to another model.
   Cheap: backoff in the loop + LiteLLM `fallbacks` in config. Reliability is table-stakes.

### Tier 2 — quality / latency
4. **Parallel tool execution — MISSING.** We run tool_calls sequentially; the model often
   emits several independent calls per turn. Claude runs them in parallel. Latency win.
5. **LLM compaction — STUBBED.** `fit()` drops the middle with a placeholder; a summarizer
   hook exists but is unused. Claude Code compacts old turns into an LLM summary that keeps
   key facts. Dropping the middle loses information on long tasks.
6. **Tool-arg validation + repair — MISSING.** Malformed tool args (bad JSON / wrong shape)
   aren't validated; we pass garbage or crash. SOTA validates against the schema and returns
   a correction message so the model self-repairs. Reliability.
7. **Real tokenizer — MISSING.** 4-char heuristic mis-budgets context + cost. tiktoken /
   provider token APIs are exact. Affects context fit + the cost dashboard accuracy.
8. **Reasoning-model support — MISSING.** No `reasoning_effort` / extended-thinking / thinking
   budget passthrough (o-series, Claude thinking, Gemini thinking). Hard tasks need it.
9. **Large tool outputs — LOSSY.** We hard-trim to 2000 chars. SOTA keeps the full result,
   references by id, lets the model page/grep for more (Claude Code file reads). Trimming
   silently drops data the task may need.

### Tier 3 — capability / polish
10. **Subagents / in-session delegation** — we have multi-agent loops (DAG) but no `delegate`
    tool to spawn a child agent mid-session. (Deliberately deferred earlier.)
11. **Structured output / JSON mode** — no `response_format` enforcement for reliable extraction.
12. **Tool/system-prompt quality** — schemas + prompts are terse; SOTA invests heavily here
    (highest-ROI quality lever, cheap to improve).
13. **Dynamic stop conditions** — hard `max_turns=10` (likely too low for real work); no
    progress/stuck detection, no budget-aware stop.
14. **Steering mid-stream** — we inject only at turn boundaries; SOTA steers during streaming.
15. **Multimodal** — no image/PDF input. Lower priority for our use.

## What we already do well (keep)
Event-sourced trace + durable crash-resume + idempotency · permission gate + ask_user ·
context-budget fit (basic) · provider-agnostic via proxy · per-pod auth + mTLS · RAG.
These are infra strengths most agent libraries lack; the gaps above are loop-quality.

## Recommended order
Tier 1 (caching, streaming, retries+fallback) delivers the biggest prod felt-improvement
for the least code and aligns with "most effective known methods." Then Tier 2 quality
(parallel tools, compaction, arg-repair, tokenizer). Tier 3 as capability rounds out.
