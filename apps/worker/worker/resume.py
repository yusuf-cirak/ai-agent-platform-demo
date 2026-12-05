"""Crash-resume: rebuild the agent's conversation state from the event log so a
restarted worker continues without re-doing completed work.

The control plane's event store is the durable source of truth (a restarted pod
has a fresh local fs). We reconstruct messages[] from events, find the last seq
(so the emitter keeps numbering forward), spot a tool that was requested but never
finished (re-run it with an idempotency key), and detect a terminal event (already
done -> nothing to resume).
"""

from __future__ import annotations

import json
from dataclasses import dataclass

from . import attachments
from .loop import tool_payload


@dataclass
class ResumeState:
    messages: list[dict]
    last_seq: int
    pending_tools: list[tuple]  # [(request_id, tool, args)] requested but not executed, in request order
    terminal: bool
    tokens_used: int = 0        # tokens spent before the crash (token budget carries over)
    last_request_id: int = 0    # highest tool request id in the log (new ids continue after it)


def rebuild_agentic(events: list[dict], system_prompt: str | None, task: str) -> ResumeState:
    messages: list[dict] = [
        {"role": "system", "content": system_prompt or "You are a helpful agent. Use tools when useful."},
        {"role": "user", "content": task},
    ]
    last_seq = 0
    terminal = False
    requested: dict[int, tuple] = {}  # request_id -> (tool, args)
    tokens = 0
    last_rid = 0

    for e in sorted(events, key=lambda x: x["seq"]):
        last_seq = max(last_seq, e["seq"])
        t, p = e["type"], e.get("payload", {})
        if t == "ToolRequested":
            requested[p["request_id"]] = (p.get("tool"), p.get("args", {}))
            last_rid = max(last_rid, p["request_id"])
        elif t == "ToolExecuted":
            rid = p["request_id"]
            tool, args = requested.pop(rid, (p.get("tool"), {}))
            call_id = f"call_{rid}"
            messages.append({"role": "assistant", "content": "", "tool_calls": [
                {"id": call_id, "type": "function",
                 "function": {"name": tool, "arguments": json.dumps(args, ensure_ascii=False)}}]})
            result = p.get("result", {"error": p["error"]} if "error" in p else {})
            # same shaping as the live loop: big results spilled to a file, external content
            # framed as untrusted (a resumed conversation must not lose the injection guard)
            messages.append({"role": "tool", "tool_call_id": call_id,
                             "content": tool_payload(tool or "", call_id, result, args)})
        if t == "StepCompleted":
            tokens += (p.get("usage") or {}).get("total_tokens", 0) or 0
        if t == "StepCompleted" and p.get("answer"):
            messages.append({"role": "assistant", "content": p.get("assistant", "")})
        elif t == "HumanIntervention" and p.get("action") in ("inject_message", "user_message"):
            # attachments are re-read from the workspace paths recorded in the event
            messages.append({"role": "user",
                             "content": attachments.content(p.get("message", ""), p.get("attachments"))})
        elif t in ("TaskCompleted", "TaskFailed"):
            terminal = True

    # every ToolRequested with no matching ToolExecuted is re-run on resume — a parallel
    # read-only batch requests all its calls up front, so there can be several
    pending = [(rid, tool, args) for rid, (tool, args) in requested.items()]
    return ResumeState(messages, last_seq, pending, terminal, tokens, last_rid)
