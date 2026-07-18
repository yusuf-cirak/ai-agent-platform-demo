"""Context-window management for the agent loop.

messages[] grows every turn (user + assistant + tool results); left unbounded it
eventually blows the model's context window or the cost. fit() keeps the system
prompt + recent turns within a token budget, replacing the dropped middle with a
short note. trim_tool_result() caps oversized tool outputs.

Token counting is a provider-agnostic ~4-chars/token heuristic (no tokenizer
dependency). ponytail: heuristic is fine for budgeting; swap for a real tokenizer
if exactness matters. An LLM summarizer can be plugged into fit() later.
"""

from __future__ import annotations

from typing import Any, Callable


def _est(msg: dict) -> int:
    n = len(msg.get("content") or "")
    for tc in msg.get("tool_calls") or []:
        n += len(tc.get("function", {}).get("arguments", ""))
    return n // 4 + 4  # +4 per-message overhead


def est_tokens(messages: list[dict]) -> int:
    return sum(_est(m) for m in messages)


def trim_tool_result(text: str, max_chars: int = 2000) -> str:
    if len(text) <= max_chars:
        return text
    return text[:max_chars] + f"\n…[truncated {len(text) - max_chars} chars]"


def fit(messages: list[dict], max_tokens: int, keep_recent: int = 8,
        summarizer: Callable[[list[dict]], str] | None = None) -> list[dict]:
    """Return a budget-fitting view of messages: system + (note) + recent turns.

    Never orphans a tool message (a leading role=='tool' has no matching
    assistant tool_call, which the API rejects) — leading tool messages are
    dropped after slicing.
    """
    if est_tokens(messages) <= max_tokens:
        return messages

    has_sys = bool(messages) and messages[0].get("role") == "system"
    system = messages[:1] if has_sys else []
    body = messages[len(system):]

    recent = body[-keep_recent:] if keep_recent > 0 else []
    older = body[:len(body) - len(recent)]

    # drop leading tool messages so the window starts on a clean boundary
    while recent and recent[0].get("role") == "tool":
        older = older + recent[:1]
        recent = recent[1:]

    note: list[dict] = []
    if older:
        text = summarizer(older) if summarizer else f"[{len(older)} earlier messages truncated to fit context]"
        note = [{"role": "system", "content": text}]

    result = system + note + recent
    # still over budget -> drop oldest recent (keep >= last 2), re-clean tool leads
    while est_tokens(result) > max_tokens and len(result) > len(system) + len(note) + 2:
        idx = len(system) + len(note)
        result.pop(idx)
        while len(result) > idx and result[idx].get("role") == "tool":
            result.pop(idx)
    return result
