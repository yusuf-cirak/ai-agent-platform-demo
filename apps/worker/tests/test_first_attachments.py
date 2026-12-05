"""Files attached to the FIRST chat message: the worker waits for them (an inject_message the
control plane sends as soon as the worker connects) before the first LLM turn."""

from __future__ import annotations

import os
import sys

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

import base64  # noqa: E402

from worker import loop  # noqa: E402
from worker.control import Command, CommandType  # noqa: E402
from worker.events import CallbackSink  # noqa: E402
from worker.resume import rebuild_agentic  # noqa: E402

PNG = base64.b64encode(b"\x89PNG\r\n\x1a\n" + b"0" * 16).decode()


class _Channel:
    def __init__(self, cmds):
        self._cmds = list(cmds)

    def poll(self):
        out, self._cmds = self._cmds, []
        return out


def test_first_turn_sees_the_attached_file(monkeypatch, tmp_path):
    monkeypatch.setattr(loop.exectools, "WORKSPACE", str(tmp_path))
    seen = []

    def fake_complete(client, model, messages, schemas, *, on_delta=None, **_):
        seen.append(list(messages))
        return {"content": "a picture", "tool_calls": [], "usage": {}}

    monkeypatch.setattr(loop, "complete", fake_complete)
    files = Command(CommandType.INJECT_MESSAGE, {"message": "", "attachments": [
        {"name": "shot.png", "mime": "image/png", "data": PNG}]})
    evs = []
    assert loop.run("what is this?", session_id="s", work_id="w", sink=CallbackSink(evs.append),
                    control=_Channel([files]), model="m", tool_names=[], client=object(),
                    first_attachments=True) == "completed"
    first = seen[0]
    assert [m["role"] for m in first] == ["system", "user", "user"] and first[1]["content"] == "what is this?"
    assert first[2]["content"][1]["type"] == "image_url"        # the file is in the FIRST turn
    assert (tmp_path / "uploads" / "shot.png").exists()
    # a resumed session rebuilds the same conversation from the event log + workspace
    hist = [{"seq": e.seq, "type": e.type.value, "payload": e.payload} for e in evs if e.type.value != "TaskCompleted"]
    again = rebuild_agentic(hist, None, "what is this?").messages
    assert again[2]["content"][1]["type"] == "image_url"


def test_without_the_flag_nothing_waits(monkeypatch):
    monkeypatch.setattr(loop, "complete", lambda *a, **k: {"content": "ok", "tool_calls": [], "usage": {}})
    monkeypatch.setattr(loop, "_await_user", lambda *a, **k: (_ for _ in ()).throw(AssertionError("waited")))
    assert loop.run("hi", session_id="s", work_id="w", sink=CallbackSink(lambda e: None),
                    model="m", tool_names=[], client=object()) == "completed"
