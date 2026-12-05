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

import json
import os
import urllib.request
from typing import Any, Callable

DEFAULT_WINDOW = 128_000
COMPACT_AT = 0.8  # leave headroom for the reply and the heuristic's error
DEFAULT_BUDGET = int(DEFAULT_WINDOW * COMPACT_AT)


def context_budget(model: str | None) -> int:
    """Token budget for fit(): CONTEXT_TOKENS override, else 80% of the model's window
    as reported by LiteLLM, else 80% of DEFAULT_WINDOW."""
    override = os.environ.get("CONTEXT_TOKENS")
    if override:
        return int(override)
    url = os.environ.get("LITELLM_URL")
    if not (url and model):
        return DEFAULT_BUDGET
    try:
        key = os.environ.get("LITELLM_API_KEY", "sk-noauth")
        req = urllib.request.Request(url.rstrip("/") + "/model/info",
                                     headers={"Authorization": f"Bearer {key}"})
        with urllib.request.urlopen(req, timeout=5) as resp:
            for entry in json.load(resp)["data"]:
                window = (entry.get("model_info") or {}).get("max_input_tokens")
                if entry.get("model_name") == model and window:
                    return int(window * COMPACT_AT)
    except Exception:  # noqa: BLE001 -- lookup is best-effort, never block the session
        pass
    return DEFAULT_BUDGET


_MEDIA_TOKENS = 1500  # flat estimate per image / PDF part (base64 length says nothing about tokens)


def text_of(content) -> str:
    """Text of a message content that may be multimodal (list of parts)."""
    if isinstance(content, list):
        return " ".join(p.get("text", "") if p.get("type") == "text" else f"[{p.get('type')}]" for p in content)
    return content or ""


def _est(msg: dict) -> int:
    c = msg.get("content")
    n = len(text_of(c))
    if isinstance(c, list):
        n += 4 * _MEDIA_TOKENS * sum(1 for p in c if p.get("type") != "text")
    for tc in msg.get("tool_calls") or []:
        n += len(tc.get("function", {}).get("arguments", ""))
    return n // 4 + 4  # +4 per-message overhead


def est_tokens(messages: list[dict]) -> int:
    return sum(_est(m) for m in messages)


# Tool results longer than TOOL_OUTPUT_MAX_CHARS are saved to a workspace file; the model gets
# the first quarter plus the path (loop.tool_payload).
TOOL_OUTPUT_MAX = int(os.environ.get("TOOL_OUTPUT_MAX_CHARS") or 20_000)


def trim_tool_result(text: str, max_chars: int = 30_000) -> str:
    if len(text) <= max_chars:
        return text
    return text[:max_chars] + f"\n…[truncated {len(text) - max_chars} chars]"


def calibrate(scale: float, estimated: int, actual: int) -> float:
    """Fold one provider-reported prompt size into the estimate correction factor.
    The chars/4 heuristic is off by a model/language-dependent ratio (code, non-English text
    and tool JSON tokenize denser); real usage from the previous call corrects it. Smoothed
    (EMA) and clamped so one odd reading can't swing the budget."""
    if estimated <= 0 or actual <= 0:
        return scale
    return min(2.0, max(0.5, 0.5 * scale + 0.5 * actual / estimated))


def fit(messages: list[dict], max_tokens: int, keep_recent: int = 8,
        summarizer: Callable[[list[dict]], str] | None = None,
        scale: float = 1.0, overhead: int = 0) -> list[dict]:
    """Return a budget-fitting view of messages: system + (note) + recent turns.

    Never orphans a tool message (a leading role=='tool' has no matching
    assistant tool_call, which the API rejects) — leading tool messages are
    dropped after slicing.
    """
    # scale = calibrate() factor (real tokens per estimated token); overhead = estimated tokens
    # sent besides the messages (tool schemas). Both shrink the budget the estimate must fit.
    max_tokens = int(max_tokens / scale) - overhead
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
