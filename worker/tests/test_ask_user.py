"""ask_user: agent asks the human a question, human's selection flows back.
Run: py worker/tests/test_ask_user.py
"""

from __future__ import annotations

import os
import sys
import threading
import time

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

from worker import tools  # noqa: E402
from worker.control import Command, CommandType, QueueChannel  # noqa: E402
from worker.events import CallbackSink, Emitter, Event, EventType  # noqa: E402


def test_ask_user_roundtrip():
    evs: list[Event] = []
    em = Emitter("s1", "w1", CallbackSink(evs.append))
    ctrl = QueueChannel()

    def answer():
        for _ in range(300):
            reqs = [e for e in evs if e.type == EventType.TOOL_REQUESTED and e.payload.get("ask_user")]
            if reqs:
                ctrl.push(Command(CommandType.ANSWER, {"request_id": reqs[-1].payload["request_id"], "selected": ["Postgres"]}))
                return
            time.sleep(0.01)

    threading.Thread(target=answer, daemon=True).start()
    result = tools.dispatch(em, ctrl, "ask_user",
                            {"question": "Which DB?", "options": ["Postgres", "MySQL"], "multi": False})

    assert result["selected"] == ["Postgres"]
    assert any(e.type == EventType.TOOL_REQUESTED and e.payload.get("ask_user") for e in evs)
    assert any(e.type == EventType.HUMAN_INTERVENTION and e.payload.get("action") == "answer" for e in evs)
    assert any(e.type == EventType.TOOL_EXECUTED and e.payload["tool"] == "ask_user" for e in evs)


if __name__ == "__main__":
    test_ask_user_roundtrip()
    print("ok  test_ask_user_roundtrip\n\n1 passed")
