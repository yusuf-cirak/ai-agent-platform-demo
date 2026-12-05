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
    assert rs.pending_tools == [] and rs.last_request_id == 1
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
    assert rs.pending_tools == [(7, "search_kb", {"query": "x"})]
    assert rs.last_seq == 2
    assert not rs.terminal


def test_rebuild_keeps_every_unfinished_call_of_a_parallel_batch():
    events = [
        ev(1, "TaskStarted", {"task": "q"}),
        ev(2, "ToolRequested", {"request_id": 4, "tool": "calc", "args": {"expr": "1+1"}}),
        ev(3, "ToolRequested", {"request_id": 5, "tool": "calc", "args": {"expr": "2+2"}}),
        ev(4, "ToolRequested", {"request_id": 6, "tool": "calc", "args": {"expr": "3+3"}}),
        ev(5, "ToolExecuted", {"request_id": 4, "tool": "calc", "result": {"value": 2}}),
        # crashed with 5 and 6 still running
    ]
    rs = rebuild_agentic(events, None, "q")
    assert rs.pending_tools == [(5, "calc", {"expr": "2+2"}), (6, "calc", {"expr": "3+3"})]
    assert rs.last_request_id == 6


def test_resume_reruns_all_pending_calls_under_their_original_ids(monkeypatch):
    from worker import loop, tools
    from worker.events import CallbackSink

    events = [
        ev(1, "TaskStarted", {"task": "q"}),
        ev(2, "ToolRequested", {"request_id": 4, "tool": "calc", "args": {"expr": "1+1"}}),
        ev(3, "ToolRequested", {"request_id": 5, "tool": "calc", "args": {"expr": "2+2"}}),
        ev(4, "ToolRequested", {"request_id": 6, "tool": "calc", "args": {"expr": "3+3"}}),
        ev(5, "ToolExecuted", {"request_id": 4, "tool": "calc", "result": {"value": 2}}),
    ]
    rs = rebuild_agentic(events, None, "q")
    turns = []

    def fake_complete(client, model, messages, schemas, *, on_delta=None, **_):
        turns.append(list(messages))
        if len(turns) == 1:  # one NEW call after the resume: its id must not reuse 1..6
            return {"content": "", "usage": {}, "tool_calls": [
                {"id": "c", "name": "calc", "arguments": '{"expr": "4+4"}'}]}
        return {"content": "done", "tool_calls": [], "usage": {}}

    monkeypatch.setattr(loop, "complete", fake_complete)
    evs = []
    assert loop.run("q", session_id="s", work_id="w", sink=CallbackSink(evs.append),
                    model="m", tool_names=["calc"], client=object(), resume=rs) == "completed"
    executed = {e.payload["request_id"]: e.payload["result"]["value"]
                for e in evs if e.type.value == "ToolExecuted"}
    assert executed == {5: 4, 6: 6, 7: 8}  # both unfinished calls re-ran; the new call got id 7
    tool_msgs = [m["tool_call_id"] for m in turns[0] if m.get("role") == "tool"]
    assert tool_msgs == ["call_4", "call_5", "call_6"]  # the model sees all three results
    assert evs[0].seq == 6  # numbering continues after the recorded history
    # a second crash + rebuild over old + new events finds nothing left to re-run
    again = [*events, *({"seq": e.seq, "type": e.type.value, "payload": e.payload} for e in evs)]
    assert rebuild_agentic(again, None, "q").pending_tools == []
    tools.seed_ids(0)


def test_rebuild_terminal():
    events = [ev(1, "TaskStarted", {}), ev(2, "TaskCompleted", {"summary": "done"})]
    rs = rebuild_agentic(events, None, "q")
    assert rs.terminal


if __name__ == "__main__":
    for fn in [v for k, v in sorted(globals().items()) if k.startswith("test_")]:
        fn()
        print("ok ", fn.__name__)
    print("\npassed")
