"""Loop safety stops: turn limit default, stuck detection, token budget."""

from __future__ import annotations

import json
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

from worker import loop  # noqa: E402
from worker.events import CallbackSink, EventType  # noqa: E402
from worker.resume import rebuild_agentic  # noqa: E402


def _run(monkeypatch, script, **kw):
    """Run the agentic loop against a scripted complete(); returns (status, events, llm_calls)."""
    calls = [0]

    def fake_complete(client, model, messages, tools, *, on_delta=None, **_):
        calls[0] += 1
        return script(calls[0])

    monkeypatch.setattr(loop, "complete", fake_complete)
    evs = []
    status = loop.run("t", session_id="s", work_id="w", sink=CallbackSink(evs.append),
                      model="m", tool_names=["calc"], client=object(), **kw)
    return status, evs, calls[0]


def _calc(expr, tokens=10):
    return {"content": "", "usage": {"total_tokens": tokens},
            "tool_calls": [{"id": "c", "name": "calc", "arguments": json.dumps({"expr": expr})}]}


def _fail_error(evs):
    return [e for e in evs if e.type == EventType.TASK_FAILED][0].payload["error"]


def test_task_mode_default_is_50_turns(monkeypatch):
    status, evs, n = _run(monkeypatch, lambda i: _calc(f"{i}+1"))  # always a different call
    assert status == "failed" and n == 50
    assert _fail_error(evs) == "max turns reached"


def test_stuck_detection_stops_identical_calls(monkeypatch):
    status, evs, n = _run(monkeypatch, lambda i: _calc("1+1"), stuck_repeat=3)
    assert status == "failed" and n == 3
    assert "stuck" in _fail_error(evs)
    # the 3rd identical call was not executed again
    assert len([e for e in evs if e.type == EventType.TOOL_EXECUTED]) == 2


def test_alternating_calls_are_not_stuck(monkeypatch):
    status, _, n = _run(monkeypatch, lambda i: _calc(f"{i % 2}+1"), stuck_repeat=3, max_turns=8)
    assert n == 8 and status == "failed"  # ran to the turn limit, never flagged stuck


def test_token_budget_stops(monkeypatch):
    status, evs, n = _run(monkeypatch, lambda i: _calc(f"{i}+1", tokens=40), token_budget=100)
    assert status == "failed" and n == 3  # 40+40+40 >= 100 -> no 4th LLM call
    assert "token budget exceeded" in _fail_error(evs)


def test_resume_carries_tokens_used():
    rs = rebuild_agentic([
        {"seq": 1, "type": "StepCompleted", "payload": {"usage": {"total_tokens": 70}}},
        {"seq": 2, "type": "StepCompleted", "payload": {"usage": {"total_tokens": 5}}},
    ], None, "t")
    assert rs.tokens_used == 75
