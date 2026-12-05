"""Read-only tool calls of one turn run in parallel; order, seq and request ids stay
deterministic; side-effecting / gated calls stay sequential."""

from __future__ import annotations

import json
import os
import sys
import threading
import time

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

import pytest  # noqa: E402

from worker import loop, permission, tools  # noqa: E402
from worker.events import CallbackSink, EventType  # noqa: E402
from worker.permission import PermissionConfig, Rule  # noqa: E402

LOG: list[str] = []
ACTIVE = [0, 0]  # current, max concurrent


def _slow(args):
    ACTIVE[0] += 1
    ACTIVE[1] = max(ACTIVE[1], ACTIVE[0])
    time.sleep(0.25 if args["n"] == 1 else 0.05)  # first call finishes LAST
    ACTIVE[0] -= 1
    LOG.append(f"ro{args['n']}")
    return {"n": args["n"], "thread": threading.current_thread().name}


def _write(args):
    LOG.append(f"w{args['n']}")
    return {"wrote": args["n"]}


@pytest.fixture(autouse=True)
def _tools(monkeypatch):
    LOG.clear()
    ACTIVE[:] = [0, 0]
    monkeypatch.setitem(tools.REGISTRY, "ro", _slow)
    monkeypatch.setitem(tools.REGISTRY, "wr", _write)
    monkeypatch.setattr(permission, "READ_ONLY", permission.READ_ONLY | {"ro"})


def _turn(monkeypatch, calls, **kw):
    """One LLM turn issuing `calls`, then a final answer. Returns (events, tool messages)."""
    seen = {}

    def fake_complete(client, model, messages, schemas, *, on_delta=None, **_):
        if any(m.get("role") == "tool" for m in messages):
            seen["tool_msgs"] = [m for m in messages if m.get("role") == "tool"]
            return {"content": "done", "tool_calls": [], "usage": {}}
        return {"content": "", "usage": {}, "tool_calls": [
            {"id": f"c{i}", "name": name, "arguments": json.dumps({"n": i})} for i, name in enumerate(calls, 1)]}

    monkeypatch.setattr(loop, "complete", fake_complete)
    evs = []
    status = loop.run("t", session_id="s", work_id="w", sink=CallbackSink(evs.append),
                      model="m", tool_names=[], client=object(), **kw)
    assert status == "completed"
    return evs, seen["tool_msgs"]


def test_read_only_calls_run_in_parallel_with_stable_order(monkeypatch):
    t0 = time.time()
    evs, msgs = _turn(monkeypatch, ["ro", "ro", "ro"])
    assert time.time() - t0 < 0.33 and ACTIVE[1] >= 2          # overlapped (sequential = 0.35s+)
    assert LOG[-1] == "ro1"                                    # call 1 really finished last...
    assert [m["tool_call_id"] for m in msgs] == ["c1", "c2", "c3"]   # ...but results keep call order
    assert ['"n": 1' in msgs[0]["content"], '"n": 3' in msgs[2]["content"]] == [True, True]
    seqs = [e.seq for e in evs]
    assert seqs == sorted(set(seqs)) == list(range(1, len(evs) + 1))  # dense, strictly increasing
    req = [e.payload["request_id"] for e in evs if e.type == EventType.TOOL_REQUESTED]
    exe = [e.payload["request_id"] for e in evs if e.type == EventType.TOOL_EXECUTED]
    assert len(set(req)) == 3 and req == exe == sorted(req)   # unique ids, same order both sides


def test_side_effecting_call_splits_the_batch(monkeypatch):
    _turn(monkeypatch, ["wr", "ro", "ro", "wr"])
    assert LOG[0] == "w1" and LOG[-1] == "w4" and sorted(LOG[1:3]) == ["ro2", "ro3"]


def test_gated_read_only_calls_stay_sequential():
    ask_all = PermissionConfig(mode="ask", rules=[Rule("ask", "*")])
    assert tools.parallel_safe("ro", {"n": 1}, None, set())
    assert not tools.parallel_safe("ro", {"n": 1}, ask_all, set())          # needs approval
    assert not tools.parallel_safe("ro", {"n": 1}, None, set(), gate=True)  # legacy gate flag
    assert not tools.parallel_safe("wr", {"n": 1}, None, set())             # side-effecting
    assert not tools.parallel_safe("ask_user", {"question": "q", "options": []}, None, set())
    assert not tools.parallel_safe("calc", {}, None, set())                 # invalid args
    deny = PermissionConfig(mode="auto", rules=[Rule("deny", "ro")])
    assert not tools.parallel_safe("ro", {"n": 1}, deny, set())             # denied -> normal path
