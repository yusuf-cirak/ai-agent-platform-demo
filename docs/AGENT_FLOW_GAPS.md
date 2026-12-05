# Agent flow — what we do vs Claude Code / LangGraph / SOTA

End-to-end review of our agentic loop against state-of-the-art agent products. The first
version of this file listed 15 gaps; most are closed. This is the current state — what the
loop does, what was closed (and where), and what is still open.

## What our loop does today (`worker/loop.py` `_run_agentic`)
- Build `messages = [system, user]`. system = recalled memories + loop_prompt + agent prompt + skills.
- Offered tools = sandbox terminal (bash / read_file / write_file / edit_file) + http_request +
  send_email + web_fetch + kb_write + delegate + ask_user + update_task + todo_write; plus
  search (when the control plane has a search backend), browser (when Playwright is installed),
  search_kb / kb_index / kb_list / kb_read (when a KB is bound) and connector tools (app manifests,
  remote MCP over http / sse / stdio). Above `TOOL_SEARCH_THRESHOLD` (30) tools, connector
  schemas are deferred behind `tool_search`.
- Loop up to `max_turns` (50 task / 100 chat, `MAX_TURNS`): drain control
  (pause / resume / cancel / suspend / inject) → `ctxmgr.fit()` → one streamed LLM call with tools →
  if tool_calls: run them (read-only runs in parallel, everything else sequentially through the
  permission gate) → else final answer → optional rubric grading → StoreMemory + TaskCompleted
  (chat: wait for the next user message instead).
- Stops early on: token budget (`TOKEN_BUDGET`), the same tool call repeated `STUCK_REPEAT` (4)
  times, cancel, suspend (budget / human / LLM error that survived retries).

## Closed gaps

| # | Gap (original) | Now | Where |
|---|---|---|---|
| 1 | Prompt caching | `cache_control` breakpoint on the system message (`LLM_CACHE=0` turns it off) | `llm._mark_cache` |
| 2 | Streaming | Tokens stream; throttled `StreamDelta` events feed the live view | `llm._stream_once`, `loop._stream_emitter` |
| 3 | Retries + model fallback | Backoff on 429 / 5xx / timeout (`LLM_MAX_RETRIES`), then `FALLBACK_MODELS`; if all fail the session asks the human, then suspends (resumable) instead of failing | `llm.complete`, `loop._suspend_wait` |
| 4 | Parallel tool execution | A run of adjacent read-only, policy-allowed calls runs concurrently; events and request ids stay deterministic | `tools.dispatch_parallel`, `tools.parallel_safe` |
| 5 | LLM compaction | The dropped middle is summarized by the LLM (plain note as fallback) | `loop._make_summarizer`, `context.fit` |
| 6 | Tool-arg validation + repair | Args are checked against the tool schema; the model gets a structured error and self-repairs | `tools.validate_args` |
| 8 | Reasoning-model support | Per-agent `reasoning_effort` is sent on every call | `llm.set_reasoning_effort` |
| 9 | Large tool outputs | Full output saved to `.tool-outputs/` in the workspace; the model gets an excerpt + path and pages with read_file / grep | `loop.tool_payload`, `exectools.spill` |
| 10 | Subagents | `delegate` runs a child session (parent's tenant / agent / permissions; depth and fan-out limits; idempotent per call) | `tools._tool_delegate`, `api/delegate.go` |
| 12 | Tool search | Deferred connector schemas + `tool_search` | `tools.ToolSearch` |
| 13 | Dynamic stop conditions | max turns raised, stuck detection, token budget, rubric-graded outcome loop (`OUTCOME_RUBRIC`) | `loop._run_agentic` |
| 15 | Multimodal | Image / PDF attachments on any chat message, including the first | `attachments.py`, `ws/attachments.go` |

Also added since: `todo_write` plan tracking, web search (control-plane side, the key never
enters a pod), `web_fetch`, the optional headless `browser` tool, `kb_write` agent memory.

## Open gaps

1. **Real tokenizer (was #7) — PARTIAL.** Context is still budgeted with a ~4-chars/token
   estimate. It is now calibrated every turn against the provider's reported prompt tokens
   (`context.calibrate`), so the error stays bounded, but the first turn and the cost of
   schemas are estimates. tiktoken / provider token-count APIs would be exact.
2. **Structured output / JSON mode (was #11) — MISSING.** No `response_format` on agent
   turns; extraction tasks rely on the prompt.
3. **Steering mid-stream (was #14) — MISSING.** An injected message is applied at the next
   turn boundary; a running LLM call or tool is not interrupted (cancel is also checked only
   between steps and while waiting on a gate).
4. **Thinking budgets (rest of #8).** Only `reasoning_effort` is passed through; no explicit
   thinking-token budget and no rendering of thinking blocks.
5. **Parallelism is read-only only (rest of #4).** Side-effecting calls of one turn always
   run one after another — deliberate (approval order, audit), but slower than Claude Code for
   independent writes.
6. **Prompt caching covers the system message only (rest of #1).** Tool schemas and the
   stable history prefix carry no breakpoint.
7. **Tool / system-prompt quality (was #12).** Schemas and prompts are still terse.

## Durability — what resume does and does not cover
- Event log in Postgres is the source of truth; a restarted worker rebuilds `messages` from it.
- A Job pod crash is retried by Kubernetes (backoffLimit 3) and resumes. Every tool call that
  was requested but not finished is re-run under its original request id — all of them, for a
  parallel batch — with the same idempotency key (`session:request_id`).
- A re-run `delegate` re-attaches to the child it already started (same key → same child).
  That child was cancelled when the parent's connection dropped, so the resumed parent usually
  sees a failed child and decides again; it never gets two children for one call.
- A warm-pool worker that crashes takes its session back after the container restarts (the
  assignment is kept on the pod's `/tmp`). Not covered: the pod itself being deleted or evicted.
- Suspend → resume relaunches a Job with the same model credential. Not persisted yet: the
  chat flag and the outcome rubric, so a resumed chat session finishes as a one-shot task and
  a resumed outcome session is not graded again.
- A crash in the middle of an LLM call repeats that call (paid twice; no side effect).

## What we already do well (keep)
Event-sourced trace + durable crash-resume + idempotency · permission gate + ask_user ·
provider-agnostic via proxy · per-pod auth + mTLS · session-bound worker RPCs · RAG + agent
memory · SSRF guard with pinned connections on every outbound tool.
