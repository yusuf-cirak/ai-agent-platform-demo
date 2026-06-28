"""Suspend & resume: an LLM error holds the session for human input then suspends
resumably; a suspended session is NOT terminal (replay continues).
Run: py worker/tests/test_suspend.py
"""

from __future__ import annotations

import os
import sys

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

from worker.control import CancelledError, Command, CommandType, SuspendRequested  # noqa: E402
from worker.events import CallbackSink, Emitter, EventType  # noqa: E402
from worker.loop import _suspend_wait  # noqa: E402
from worker.resume import rebuild_agentic  # noqa: E402


class FakeControl:
    def __init__(self, cmds):
        self._cmds = cmds

    def poll(self):
        return self._cmds.pop(0) if self._cmds else []


def test_suspend_wait_inject_continues():
    em = Emitter("s", "w", CallbackSink([].append))
    injected = []
    ctrl = FakeControl([[Command(CommandType.INJECT_MESSAGE, {"message": "try the other model"})]])
    assert _suspend_wait(em, ctrl, injected, "429", poll_interval=0.01) == "continue"
    assert injected == ["try the other model"]


def test_suspend_wait_suspend_cmd():
    em = Emitter("s", "w", CallbackSink([].append))
    ctrl = FakeControl([[Command(CommandType.SUSPEND, {})]])
    assert _suspend_wait(em, ctrl, [], "429", poll_interval=0.01) == "suspend"


def test_suspend_wait_timeout():
    em = Emitter("s", "w", CallbackSink([].append))
    assert _suspend_wait(em, FakeControl([]), [], "429", timeout=0.05, poll_interval=0.01) == "suspend"


def test_suspended_session_is_resumable():
    # a session whose last event is TaskSuspended must NOT be terminal -> replay continues
    events = [
        {"seq": 1, "type": "TaskStarted", "payload": {}, "ts": 1.0},
        {"seq": 2, "type": "TaskSuspended", "payload": {"reason": "429"}, "ts": 2.0},
    ]
    rs = rebuild_agentic(events, None, "q")
    assert not rs.terminal


if __name__ == "__main__":
    test_suspend_wait_inject_continues()
    test_suspend_wait_suspend_cmd()
    test_suspend_wait_timeout()
    test_suspended_session_is_resumable()
    print("ok  suspend\n\npassed")
