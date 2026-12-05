"""delegate tool: goes through the gated dispatch, is side-effecting (asks in ask mode),
honours deny rules, and turns a control-plane refusal into a tool error."""

from __future__ import annotations

import os
import sys

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

import pytest  # noqa: E402

from worker import guard, permission, tools  # noqa: E402
from worker.control import NullChannel  # noqa: E402
from worker.events import CallbackSink, Emitter  # noqa: E402
from worker.permission import PermissionConfig, Rule  # noqa: E402


def _emitter():
    return Emitter("s", "w", CallbackSink(lambda e: None))


def test_delegate_returns_child_result():
    keys = []

    def child(task, key):
        keys.append(key)
        return {"session_id": "c1", "status": "completed", "result": f"did {task}"}
    tools.set_delegate(child)
    try:
        out = tools.dispatch(_emitter(), NullChannel(), "delegate", {"task": "X"})
        # a crash-resume re-run of the same request carries the same key -> the control plane
        # re-attaches to the first child instead of starting a second one
        tools.dispatch(_emitter(), NullChannel(), "delegate", {"task": "X"}, request_id=41)
        tools.dispatch(_emitter(), NullChannel(), "delegate", {"task": "X"}, request_id=41)
    finally:
        tools.set_delegate(None)
    assert out["result"] == "did X" and "_idempotency_key" not in out
    assert keys[0].startswith("s:") and keys[1] == keys[2] == "s:41" and keys[0] != keys[1]


def test_delegate_refusal_and_unwired_are_errors():
    assert "error" in tools._tool_delegate({"task": "x"})  # not wired

    def refuse(task, key):
        raise RuntimeError("delegation refused: depth or child limit reached")
    tools.set_delegate(refuse)
    try:
        assert "depth" in tools._tool_delegate({"task": "x"})["error"]
    finally:
        tools.set_delegate(None)


def test_todo_write_validates_and_counts():
    ok = tools._tool_todo_write({"todos": [
        {"content": "a", "status": "completed"}, {"content": "b", "status": "in_progress"},
        {"content": "c", "status": "pending"}]})
    assert ok == {"ok": True, "total": 3, "pending": 1, "in_progress": 1, "completed": 1}
    assert tools._tool_todo_write({"todos": [{"content": "a", "status": "done"}]})["ok"] is False
    assert permission.is_read_only("todo_write") and not guard.is_untrusted("todo_write")
    assert tools.validate_args("todo_write", {}) is not None


def test_delegate_is_gated_and_denyable():
    assert not permission.is_read_only("delegate") and guard.is_untrusted("delegate")
    assert permission.resolve("delegate", PermissionConfig(mode="ask"), set()) == "ask"
    deny = PermissionConfig(mode="auto", rules=[Rule("deny", "delegate")])
    with pytest.raises(tools.ToolRejected):
        tools.dispatch(_emitter(), NullChannel(), "delegate", {"task": "x"}, perm=deny)
