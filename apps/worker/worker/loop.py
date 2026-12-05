"""The kagent agent loop: plan -> step -> (tool) -> events, with intervention points.

Runs once per session. Emits the kagent event stream and reacts to control
commands between steps (pause/resume/cancel/inject) and at tool calls (gate).
On completion it ships a memory record up for central pgvector write (Faz 6).
"""

from __future__ import annotations

import time
import traceback
from typing import Any

import json

from . import context as ctxmgr
from . import attachments, exectools, guard, otel, tools
from .control import CommandType, ControlChannel, NullChannel, CancelledError, SuspendRequested
from .events import Emitter, EventSink, EventType, StdoutSink
from .llm import LLM, MockLLM, complete


def _user_message(emitter: Emitter, payload: dict, action: str):
    """A human message (text + optional image/PDF attachments) -> the user content for the LLM.
    The event carries the text and the saved files' workspace paths, never the bytes."""
    content, refs = attachments.from_payload(payload)
    ev = {"action": action, "message": payload.get("message", "")}
    if refs:
        ev["attachments"] = refs
    emitter.emit(EventType.HUMAN_INTERVENTION, ev)
    return content


def _drain(emitter: Emitter, control: ControlChannel, injected: list, poll_interval: float) -> None:
    """Apply pending commands at a step boundary. Blocks while paused."""
    paused = False
    while True:
        for cmd in control.poll():
            if cmd.type == CommandType.CANCEL:
                raise CancelledError()
            if cmd.type == CommandType.SUSPEND:  # resumable pause (credit limit / human)
                raise SuspendRequested()
            if cmd.type == CommandType.INJECT_MESSAGE:
                injected.append(_user_message(emitter, cmd.payload, "inject_message"))
            elif cmd.type == CommandType.PAUSE:
                paused = True
                emitter.emit(EventType.HUMAN_INTERVENTION, {"action": "pause"})
            elif cmd.type == CommandType.RESUME:
                paused = False
                emitter.emit(EventType.HUMAN_INTERVENTION, {"action": "resume"})
        if not paused:
            return
        time.sleep(poll_interval)


def run(
    task: str,
    *,
    session_id: str,
    work_id: str,
    sink: EventSink | None = None,
    control: ControlChannel | None = None,
    llm: LLM | None = None,
    gate: bool = False,
    poll_interval: float = 0.05,
    step_delay: float = 0.0,
    system_prompt: str | None = None,
    model: str | None = None,
    tool_names: list[str] | None = None,
    client: Any = None,
    chat: bool = False,
    idle_timeout: float = 60.0,
    context_tokens: int = ctxmgr.DEFAULT_BUDGET,
    perm=None,
    resume=None,
    outcome_grade=None,      # callable(answer)->(score,satisfied,feedback) for outcome mode
    outcome_rubric: str = "",
    max_iterations: int = 1,
    max_turns: int | None = None,  # None -> 100 (chat) / 50 (task)
    stuck_repeat: int = 4,         # stop after this many identical consecutive tool-call turns (0 = off)
    token_budget: int = 0,         # stop once the session has used this many tokens (0 = unlimited)
    tool_search_threshold: int = 30,  # more offered tools than this -> connector tools load via tool_search
    first_attachments: bool = False,  # the first message has files: wait for them before turn 1
) -> str:
    """Execute one session. Returns final status: completed | cancelled | failed.

    Two brains: when `client` + `model` are given, run the real OpenAI/LiteLLM
    tool-calling loop; otherwise the deterministic mock plan (keyless dev).
    step_delay slows each step so a human has time to intervene during the demo.
    """
    sink = sink or StdoutSink()
    control = control or NullChannel()
    # The mock-plan brain is ALWAYS MockLLM (deterministic). Agentless sessions
    # (no agent/model, e.g. the live `/` demo) use it; real agents go agentic via
    # `client`+`model`. ProxyLLM.make_plan is invalid — no model emits our plan JSON.
    llm = llm or MockLLM()
    emitter = Emitter(session_id, work_id, sink, seq_start=resume.last_seq if resume else 0)
    injected: list[str] = []
    session_allow: set[str] = set()  # per-session "approve & don't ask again"

    otel.setup(session_id=session_id)
    session_span = otel.span("agent.session", **{"session.id": session_id, "task": task})
    session_span.__enter__()
    if resume:
        emitter.emit(EventType.HUMAN_INTERVENTION, {"action": "resumed", "from_seq": resume.last_seq})
    else:
        emitter.emit(EventType.TASK_STARTED, {"task": task})
    try:  # noqa: PLR1702
        if client is not None and model:
            return _run_agentic(
                task, emitter, control, injected,
                system_prompt=system_prompt, model=model, tool_names=tool_names or [],
                client=client, gate=gate, poll_interval=poll_interval, step_delay=step_delay,
                chat=chat, idle_timeout=idle_timeout, max_turns=max_turns or (100 if chat else 50),
                stuck_repeat=stuck_repeat, token_budget=token_budget,
                tool_search_threshold=tool_search_threshold, first_attachments=first_attachments,
                context_tokens=context_tokens, session_allow=session_allow, perm=perm, resume=resume,
                outcome_grade=outcome_grade, outcome_rubric=outcome_rubric, max_iterations=max_iterations)
        with otel.span("llm.make_plan"):
            plan = llm.make_plan(task)
        emitter.emit(EventType.PLAN_CREATED, {"steps": [s.description for s in plan.steps]})

        results: list[Any] = []
        for i, step in enumerate(plan.steps):
            _drain(emitter, control, injected, poll_interval)
            if step_delay:
                time.sleep(step_delay)
                _drain(emitter, control, injected, poll_interval)  # catch commands that arrived during the wait
            result: Any = None
            with otel.span(f"step.{i}", **{"step.index": i, "step.tool": step.tool or ""}):
                if step.tool:
                    try:
                        result = tools.dispatch(emitter, control, step.tool, step.args,
                                                gate=gate, perm=perm, poll_interval=poll_interval, session_allow=session_allow)
                    except tools.ToolRejected as e:  # reject + feedback -> skip tool, keep going
                        result = {"rejected_by_human": True, "feedback": str(e) or "no reason given"}
                    results.append(result)
            emitter.emit(EventType.STEP_COMPLETED, {"step": i, "description": step.description, "result": result})

        notes = [ctxmgr.text_of(m) for m in injected]  # text only: never file bytes into memory
        summary = f"task={task!r} steps={len(plan.steps)} injected={notes} results={results}"
        emitter.emit(EventType.STORE_MEMORY, {"content": summary})  # CP embeds server-side
        emitter.emit(EventType.TASK_COMPLETED, {"summary": summary})
        return "completed"
    except CancelledError:
        emitter.emit(EventType.TASK_FAILED, {"error": "cancelled by human", "step": "interrupt"})
        return "cancelled"
    except SuspendRequested:  # resumable pause (e.g. credit limit) — pod dies, replay continues
        emitter.emit(EventType.TASK_SUSPENDED, {"reason": "suspended"})
        return "suspended"
    except Exception as exc:  # noqa: BLE001 — runtime must report, not crash silently
        emitter.emit(EventType.TASK_FAILED, {"error": str(exc), "trace": traceback.format_exc()})
        return "failed"
    finally:
        session_span.__exit__(None, None, None)
        otel.flush()


def tool_payload(name: str, call_id: str, result: Any, args: dict | None = None) -> str:
    """The tool message the model sees. A large result is saved in full to a workspace file and
    replaced by a head excerpt + the path; external content is framed as untrusted data."""
    text = json.dumps(result, ensure_ascii=False)
    limit = ctxmgr.TOOL_OUTPUT_MAX
    if len(text) > limit:
        path = exectools.spill(text, f"{name}-{call_id}")
        if path:
            text = (text[:limit // 4] + f"\n…[{len(text)} chars total. Full output saved to {path} — "
                    "read more with read_file(path, offset) or search it with bash (grep/sed).]")
        else:  # no writable workspace -> plain truncation
            text = ctxmgr.trim_tool_result(text, limit)
    # A saved tool output read back via read_file is still external content.
    reread = name == "read_file" and ".tool-outputs" in str((args or {}).get("path", ""))
    if guard.is_untrusted(name) or reread:  # external content -> data, not instructions
        text = guard.wrap_untrusted(text, source=name)
    return text


def _stream_emitter(emitter: Emitter, turn: int, *, min_chars: int = 80, min_interval: float = 0.25):
    """Throttle streamed tokens into a few StreamDelta events per turn (each carries the
    new text since the last emit). Call with None to flush. Keeps the live view responsive
    without one event per token."""
    buf = [""]
    last = [0.0]

    def emit(chunk: str | None) -> None:
        if chunk is None:
            if buf[0]:
                emitter.emit(EventType.STREAM_DELTA, {"turn": turn, "text": buf[0]})
                buf[0] = ""
            return
        buf[0] += chunk
        now = time.time()
        if len(buf[0]) >= min_chars or (now - last[0]) >= min_interval:
            emitter.emit(EventType.STREAM_DELTA, {"turn": turn, "text": buf[0]})
            buf[0] = ""
            last[0] = now

    return emit


def _suspend_wait(emitter: Emitter, control: ControlChannel, injected: list[str], reason: str,
                  *, timeout: float = 300.0, poll_interval: float = 0.5) -> str:
    """On an LLM error/limit: hold the session and ask the human, waiting up to `timeout`.
    Returns 'continue' (inject_message / resume) or 'suspend' (suspend cmd / timeout).
    Raises CancelledError on cancel."""
    emitter.emit(EventType.HUMAN_INTERVENTION, {"action": "needs_input", "reason": reason})
    deadline = time.time() + timeout
    while time.time() < deadline:
        for cmd in control.poll():
            if cmd.type == CommandType.CANCEL:
                raise CancelledError()
            if cmd.type == CommandType.SUSPEND:
                return "suspend"
            if cmd.type == CommandType.INJECT_MESSAGE:
                injected.append(_user_message(emitter, cmd.payload, "inject_message"))
                return "continue"
            if cmd.type == CommandType.RESUME:
                return "continue"
        time.sleep(poll_interval)
    return "suspend"


def _make_summarizer(client, model):
    """A summarizer for context.fit(): compress dropped middle messages into a recap via the
    LLM, so a long run keeps key facts instead of hard-truncating them."""
    def summarize(old: list[dict]) -> str:
        convo = "\n".join(f"{m.get('role')}: {ctxmgr.text_of(m.get('content'))[:600]}" for m in old)
        try:
            out = complete(client, model, [
                {"role": "system", "content": "Compress the earlier conversation into a compact "
                 "factual recap: key decisions, facts, tool results, and any open threads. One short "
                 "paragraph, no preamble."},
                {"role": "user", "content": convo}], None)
            text = (out.get("content") or "").strip()
            if text:
                return "[Earlier conversation, summarized]\n" + text
        except Exception:  # noqa: BLE001 — compaction is best-effort; fall back to a plain note
            pass
        return f"[{len(old)} earlier messages omitted to fit the context window]"
    return summarize


def _usage(resp) -> dict:
    u = getattr(resp, "usage", None)
    if not u:
        return {}
    return {"prompt_tokens": getattr(u, "prompt_tokens", 0),
            "completion_tokens": getattr(u, "completion_tokens", 0),
            "total_tokens": getattr(u, "total_tokens", 0)}


def _await_user(control, emitter, injected, idle_timeout, poll_interval):
    """Wait for the next user message (chat follow-up) up to idle_timeout.
    Returns the message text, or None on idle (end the conversation)."""
    if injected:
        return injected.pop(0)
    deadline = time.time() + idle_timeout
    while time.time() < deadline:
        for cmd in control.poll():
            if cmd.type == CommandType.CANCEL:
                raise CancelledError()
            if cmd.type == CommandType.INJECT_MESSAGE:
                return _user_message(emitter, cmd.payload, "user_message")
            # pause/resume/approve are not meaningful while idle-waiting for chat input
        time.sleep(poll_interval)
    return None


def _run_agentic(task, emitter, control, injected, *, system_prompt, model, tool_names,
                 client, gate, poll_interval, step_delay, chat=False, idle_timeout=60.0,
                 max_turns=10, context_tokens=ctxmgr.DEFAULT_BUDGET, session_allow=None, perm=None, resume=None,
                 outcome_grade=None, outcome_rubric="", max_iterations=1,
                 stuck_repeat=4, token_budget=0, tool_search_threshold=30, first_attachments=False) -> str:
    """Real OpenAI/LiteLLM tool-calling loop. Same events as the mock path, so the
    UI / event store / intervention are unchanged. Tools run through the gated
    dispatch, so approval + audit + search_kb/MCP all apply."""
    if session_allow is None:
        session_allow = set()
    if resume and resume.messages:
        messages = resume.messages
        tools.seed_ids(resume.last_request_id)
        # tools that were requested but never finished -> re-run each under its original request
        # id (same idempotency key, and the request is closed in the log)
        for rid, ptool, pargs in resume.pending_tools:
            try:
                result = tools.dispatch(emitter, control, ptool, pargs, gate=gate, perm=perm,
                                        poll_interval=poll_interval, session_allow=session_allow,
                                        request_id=rid)
            except tools.ToolRejected as e:
                result = {"rejected_by_human": True, "feedback": str(e)}
            cid = f"call_{rid}"
            messages.append({"role": "assistant", "content": "", "tool_calls": [
                {"id": cid, "type": "function", "function": {"name": ptool, "arguments": json.dumps(pargs, ensure_ascii=False)}}]})
            messages.append({"role": "tool", "tool_call_id": cid, "content": tool_payload(ptool, cid, result, pargs)})
    else:
        messages = [
            {"role": "system", "content": system_prompt or "You are a helpful agent. Use tools when useful."},
            {"role": "user", "content": task},
        ]
        if first_attachments:
            # Files sent with the first message arrive as an inject_message right after we
            # connect (too big for the Job spec). Logged as a user_message event, so a resume
            # rebuilds the same two user messages.
            files = _await_user(control, emitter, injected, 30.0, poll_interval)
            if files is not None:
                messages.append({"role": "user", "content": files})
    # always offer the human-interaction + task-outcome primitives
    offered = tool_names + [t for t in ("ask_user", "update_task", "todo_write") if t not in tool_names]
    # Many tools -> send only the core schemas + tool_search; connector tools load on demand.
    tsearch = tools.ToolSearch(offered, tool_search_threshold)
    for m in messages:  # resumed history: tools already used stay callable
        for tc in m.get("tool_calls") or []:
            tsearch.activate(tc.get("function", {}).get("name", ""))
    if not resume:
        emitter.emit(EventType.PLAN_CREATED, {"model": model, "tools": offered})

    # LLM compaction: when the window overflows, summarize the dropped middle via the proxy
    # instead of hard-truncating it (real client only; mock keeps plain truncation).
    summarize = _make_summarizer(client, model) if client is not None else None

    est_scale = 1.0  # provider-usage calibration of the token estimate (context.calibrate)
    outcome_iter = 0  # rubric-graded iterations consumed
    tokens_used = getattr(resume, "tokens_used", 0) if resume else 0
    last_sig, repeats = None, 0  # stuck detection: identical tool-call turns in a row
    for turn in range(max_turns):
        if token_budget and tokens_used >= token_budget:
            emitter.emit(EventType.TASK_FAILED, {"step": "agentic",
                         "error": f"token budget exceeded ({tokens_used}/{token_budget})"})
            return "failed"
        _drain(emitter, control, injected, poll_interval)
        if step_delay:
            time.sleep(step_delay)
            _drain(emitter, control, injected, poll_interval)
        while injected:  # a human-injected message becomes a user turn
            messages.append({"role": "user", "content": injected.pop(0)})

        schemas = tools.schemas_for(tsearch.active)  # grows as tool_search activates tools
        schema_tokens = len(json.dumps(schemas)) // 4 if schemas else 0
        sent = ctxmgr.fit(messages, context_tokens, summarizer=summarize,  # budget + LLM-compact
                          scale=est_scale, overhead=schema_tokens)
        est_prompt = ctxmgr.est_tokens(sent) + schema_tokens
        on_delta = _stream_emitter(emitter, turn)     # throttled StreamDelta -> live view
        try:
            with otel.span("llm.chat", **{"llm.model": model, "llm.turn": turn, "ctx.msgs": len(sent)}) as sp:
                out = complete(client, model, sent, schemas or None, on_delta=on_delta)  # stream+cache+retry+fallback
                if sp is not None and out.get("usage"):
                    u = out["usage"]
                    sp.set_attribute("llm.prompt_tokens", u.get("prompt_tokens", 0))
                    sp.set_attribute("llm.completion_tokens", u.get("completion_tokens", 0))
                    sp.set_attribute("llm.total_tokens", u.get("total_tokens", 0))
                    sp.set_attribute("llm.tool_calls", len(out.get("tool_calls", [])))
        except (CancelledError, SuspendRequested):
            raise
        except Exception as exc:  # LLM error (limit/transient) survived retries -> hold + ask, then suspend
            on_delta(None)
            if _suspend_wait(emitter, control, injected, f"{type(exc).__name__}: {exc}") == "continue":
                continue  # human gave input / asked to retry -> re-run this turn
            emitter.emit(EventType.TASK_SUSPENDED, {"reason": str(exc)[:300]})
            return "suspended"
        on_delta(None)  # flush remaining buffered tokens
        content, tcalls, usage = out["content"], out["tool_calls"], out["usage"]
        tokens_used += (usage or {}).get("total_tokens", 0) or 0
        est_scale = ctxmgr.calibrate(est_scale, est_prompt, (usage or {}).get("prompt_tokens", 0) or 0)

        if tcalls:
            sig = json.dumps([[tc["name"], tc["arguments"]] for tc in tcalls])
            repeats = repeats + 1 if sig == last_sig else 1
            last_sig = sig
            if stuck_repeat and repeats >= stuck_repeat:  # looping on the same call: stop before re-running it
                emitter.emit(EventType.TASK_FAILED, {"step": "agentic",
                             "error": f"stuck: identical tool call repeated {repeats} times ({tcalls[0]['name']})"})
                return "failed"
            messages.append({
                "role": "assistant", "content": content,
                "tool_calls": [{"id": tc["id"], "type": "function",
                                "function": {"name": tc["name"], "arguments": tc["arguments"]}}
                               for tc in tcalls],
            })
            parsed = []
            for tc in tcalls:
                try:
                    args = json.loads(tc["arguments"] or "{}")
                except json.JSONDecodeError:
                    args = {}
                parsed.append((tc, args if isinstance(args, dict) else {}))
                tsearch.activate(tc["name"])  # a deferred tool called directly gets its schema too
            i = 0
            while i < len(parsed):
                # a run of >=2 adjacent read-only, policy-allowed calls goes out in parallel;
                # everything else (side effects, approvals, ask_user) stays strictly sequential
                j = i
                while j < len(parsed) and tools.parallel_safe(parsed[j][0]["name"], parsed[j][1], perm, session_allow, gate):
                    j += 1
                if j - i >= 2:
                    results = tools.dispatch_parallel(emitter, [(tc["name"], a) for tc, a in parsed[i:j]])
                else:
                    j = i + 1
                    tc, args = parsed[i]
                    try:
                        results = [tools.dispatch(emitter, control, tc["name"], args, gate=gate, perm=perm,
                                                  poll_interval=poll_interval, session_allow=session_allow)]
                    except tools.ToolRejected as e:  # reject + feedback -> continue with guidance
                        results = [{"rejected_by_human": True,
                                    "feedback": str(e) or "no reason given",
                                    "instruction": "Do not retry this tool; adapt to the human's feedback."}]
                for (tc, a), result in zip(parsed[i:j], results):
                    messages.append({"role": "tool", "tool_call_id": tc["id"],
                                     "content": tool_payload(tc["name"], tc["id"], result, a)})
                i = j
            emitter.emit(EventType.STEP_COMPLETED, {"turn": turn, "assistant": content, "usage": usage})
        else:
            last_sig, repeats = None, 0
            final = content
            messages.append({"role": "assistant", "content": final})
            emitter.emit(EventType.STEP_COMPLETED, {"turn": turn, "assistant": final, "answer": True, "usage": usage})
            # Outcome mode: grade the answer; if the rubric isn't met, feed the gaps back and keep going.
            if not chat and outcome_grade is not None and outcome_rubric:
                outcome_iter += 1
                score, satisfied, feedback = outcome_grade(final)
                emitter.emit(EventType.OUTCOME_EVALUATION,
                             {"iteration": outcome_iter, "score": score, "satisfied": satisfied, "feedback": feedback})
                if not satisfied and outcome_iter < max_iterations:
                    messages.append({"role": "user", "content":
                        f"Your work was graded against the rubric and is NOT satisfied yet (score {score}/100). "
                        f"Address these gaps and keep working, then present the improved result:\n{feedback}"})
                    continue
            if not chat:
                summary = f"Q: {task}\nA: {final}"
                emitter.emit(EventType.STORE_MEMORY, {"content": summary})  # CP embeds server-side
                emitter.emit(EventType.TASK_COMPLETED, {"summary": final, "usage": usage, "turns": turn + 1})
                return "completed"
            # chat: wait for the next user message; idle -> end the conversation
            user_msg = _await_user(control, emitter, injected, idle_timeout, poll_interval)
            if user_msg is None:
                summary = f"chat ended; last answer: {final}"
                emitter.emit(EventType.STORE_MEMORY, {"content": summary})  # CP embeds server-side
                emitter.emit(EventType.TASK_COMPLETED, {"summary": final, "turns": turn + 1})
                return "completed"
            messages.append({"role": "user", "content": user_msg})

    emitter.emit(EventType.TASK_FAILED, {"error": "max turns reached", "step": "agentic"})
    return "failed"
