"""Crash-resume rebuild: reconstruct messages[] from the event log, detect the
last seq, a pending (unfinished) tool, and a terminal event.
Run: py worker/tests/test_resume.py
"""

from __future__ import annotations

import os
import sys

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

from worker.resume import rebuild_agentic  # noqa: E402


def ev(seq, type, payload):
    return {"seq": seq, "type": type, "payload": payload, "ts": float(seq)}


def test_rebuild_completed_tool_turn():
    events = [
        ev(1, "TaskStarted", {"task": "q"}),
        ev(2, "PlanCreated", {"model": "claude"}),
        ev(3, "ToolRequested", {"request_id": 1, "tool": "calc", "args": {"expr": "6*7"}}),
        ev(4, "ToolExecuted", {"request_id": 1, "tool": "calc", "result": {"value": 42}}),
        ev(5, "StepCompleted", {"turn": 0, "assistant": "It's 42.", "answer": True}),
    ]
    rs = rebuild_agentic(events, "be helpful", "what is 6*7?")
    assert rs.last_seq == 5
    assert rs.pending_tool is None
    assert not rs.terminal
    roles = [m["role"] for m in rs.messages]
    assert roles == ["system", "user", "assistant", "tool", "assistant"]
    assert rs.messages[2]["tool_calls"][0]["function"]["name"] == "calc"
    assert "42" in rs.messages[3]["content"]
    assert rs.messages[4]["content"] == "It's 42."


def test_rebuild_pending_tool():
    events = [
        ev(1, "TaskStarted", {"task": "q"}),
        ev(2, "ToolRequested", {"request_id": 7, "tool": "search_kb", "args": {"query": "x"}}),
        # crashed before ToolExecuted
    ]
    rs = rebuild_agentic(events, None, "q")
    assert rs.pending_tool == (7, "search_kb", {"query": "x"})
    assert rs.last_seq == 2
    assert not rs.terminal


def test_rebuild_terminal():
    events = [ev(1, "TaskStarted", {}), ev(2, "TaskCompleted", {"summary": "done"})]
    rs = rebuild_agentic(events, None, "q")
    assert rs.terminal


if __name__ == "__main__":
    for fn in [v for k, v in sorted(globals().items()) if k.startswith("test_")]:
        fn()
        print("ok ", fn.__name__)
    print("\npassed")
