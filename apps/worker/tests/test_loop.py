"""Self-check for the agent loop. Run: py -m pytest, or py worker/tests/test_loop.py

Covers: happy-path event order + sequencing, cancel, inject, and the tool
approval gate (approve and reject). No framework needed — plain asserts.
"""

from __future__ import annotations

import os
import sys
import threading
import time

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

from worker.control import Command, CommandType, QueueChannel  # noqa: E402
from worker.events import CallbackSink, Event, EventType  # noqa: E402
from worker.loop import run  # noqa: E402


def _collect():
    evs: list[Event] = []
    return evs, CallbackSink(evs.append)


def test_happy_path():
    evs, sink = _collect()
    status = run("add numbers", session_id="s1", work_id="w1", sink=sink)
    assert status == "completed"
    types = [e.type for e in evs]
    assert types[0] == EventType.TASK_STARTED
    assert types[1] == EventType.PLAN_CREATED
    assert types[-1] == EventType.TASK_COMPLETED
    assert EventType.STORE_MEMORY in types
    # event sourcing: seq is dense and monotonic
    assert [e.seq for e in evs] == list(range(1, len(evs) + 1))
    # calc tool actually ran
    execd = [e for e in evs if e.type == EventType.TOOL_EXECUTED and e.payload["tool"] == "calc"]
    assert execd and execd[0].payload["result"]["value"] == 2


def test_cancel():
    evs, sink = _collect()
    ctrl = QueueChannel()
    ctrl.push(Command(CommandType.CANCEL))
    status = run("x", session_id="s2", work_id="w2", sink=sink, control=ctrl)
    assert status == "cancelled"
    assert evs[-1].type == EventType.TASK_FAILED


def test_inject():
    evs, sink = _collect()
    ctrl = QueueChannel()
    ctrl.push(Command(CommandType.INJECT_MESSAGE, {"message": "be concise"}))
    status = run("x", session_id="s3", work_id="w3", sink=sink, control=ctrl)
    assert status == "completed"
    hi = [e for e in evs if e.type == EventType.HUMAN_INTERVENTION]
    assert hi and hi[0].payload["message"] == "be concise"
    assert "be concise" in [e.payload for e in evs if e.type == EventType.TASK_COMPLETED][0]["summary"]


def test_gate_approve():
    evs, sink = _collect()
    ctrl = QueueChannel()

    def approver():
        # wait for first ToolRequested, then approve all pending tool requests
        for _ in range(200):
            reqs = [e for e in evs if e.type == EventType.TOOL_REQUESTED]
            done = [e for e in evs if e.type == EventType.TOOL_EXECUTED]
            if len(reqs) > len(done):
                ctrl.push(Command(CommandType.APPROVE_TOOL, {"request_id": reqs[-1].payload["request_id"]}))
            if any(e.type == EventType.TASK_COMPLETED for e in evs):
                return
            time.sleep(0.01)

    t = threading.Thread(target=approver, daemon=True)
    t.start()
    status = run("x", session_id="s4", work_id="w4", sink=sink, control=ctrl, gate=True)
    t.join(timeout=5)
    assert status == "completed"
    approvals = [e for e in evs if e.type == EventType.HUMAN_INTERVENTION and e.payload.get("action") == "approve_tool"]
    assert len(approvals) == 2  # search + calc both gated


def test_gate_reject():
    evs, sink = _collect()
    ctrl = QueueChannel()

    def rejecter():
        for _ in range(200):
            reqs = [e for e in evs if e.type == EventType.TOOL_REQUESTED]
            if reqs:
                ctrl.push(Command(CommandType.REJECT_TOOL, {"request_id": reqs[-1].payload["request_id"]}))
                return
            time.sleep(0.01)

    threading.Thread(target=rejecter, daemon=True).start()
    status = run("x", session_id="s5", work_id="w5", sink=sink, control=ctrl, gate=True)
    # reject with no mode = "reject & end the run" -> cancelled
    assert status == "cancelled"
    assert any(e.payload.get("action") == "reject_end" for e in evs if e.type == EventType.HUMAN_INTERVENTION)


def test_gate_approve_remember():
    """approve_tool {remember:true} -> tool approved once, then skips the gate.
    The allow-list is per-session (created in run()), so no reset needed."""
    evs, sink = _collect()
    ctrl = QueueChannel()

    def approver():
        seen: set[int] = set()
        for _ in range(400):
            reqs = [e for e in evs if e.type == EventType.TOOL_REQUESTED and e.payload.get("gated")]
            done = [e for e in evs if e.type == EventType.TOOL_EXECUTED]
            if len(reqs) > len(done):
                rid = reqs[-1].payload["request_id"]
                if rid not in seen:
                    ctrl.push(Command(CommandType.APPROVE_TOOL, {"request_id": rid, "remember": len(seen) == 0}))
                    seen.add(rid)
            if any(e.type == EventType.TASK_COMPLETED for e in evs):
                return
            time.sleep(0.01)

    threading.Thread(target=approver, daemon=True).start()
    status = run("x", session_id="s6", work_id="w6", sink=sink, control=ctrl, gate=True)
    assert status == "completed"
    assert any(e.payload.get("action") == "approve_always" for e in evs if e.type == EventType.HUMAN_INTERVENTION)


if __name__ == "__main__":
    fns = [v for k, v in sorted(globals().items()) if k.startswith("test_")]
    for fn in fns:
        fn()
        print(f"ok  {fn.__name__}")
    print(f"\n{len(fns)} passed")
