"""Per-agent reasoning_effort reaches every LLM request body; unset sends nothing."""

from __future__ import annotations

import os
import sys

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

from worker import llm  # noqa: E402


def _bodies(monkeypatch):
    seen = []

    def fake_stream(client, model, messages, tools, on_delta, extra_body=None):
        seen.append(dict(extra_body or {}))
        return {"content": "ok", "tool_calls": [], "usage": {}}

    monkeypatch.setattr(llm, "_stream_once", fake_stream)
    return seen


def test_effort_is_sent_when_set(monkeypatch):
    seen = _bodies(monkeypatch)
    monkeypatch.setattr(llm, "_REASONING_EFFORT", "")
    llm.set_reasoning_effort("high")
    llm.complete(None, "m", [{"role": "user", "content": "hi"}], None)
    assert seen == [{"reasoning_effort": "high"}]


def test_no_effort_sends_nothing(monkeypatch):
    seen = _bodies(monkeypatch)
    monkeypatch.setattr(llm, "_REASONING_EFFORT", "")
    llm.complete(None, "m", [{"role": "user", "content": "hi"}], None)
    assert seen == [{}]
