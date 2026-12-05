"""Image / PDF input on chat messages: validated, saved to the workspace, sent as multimodal
content, referenced (not embedded) in events, and rebuilt on resume."""

from __future__ import annotations

import base64
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

import pytest  # noqa: E402

from worker import attachments, exectools, loop  # noqa: E402
from worker import context as ctxmgr  # noqa: E402
from worker.control import Command, CommandType, QueueChannel  # noqa: E402
from worker.events import CallbackSink, EventType  # noqa: E402
from worker.resume import rebuild_agentic  # noqa: E402

PNG = base64.b64encode(b"\x89PNG fake image bytes").decode()
PDF = base64.b64encode(b"%PDF-1.4 fake").decode()


@pytest.fixture(autouse=True)
def _ws(tmp_path, monkeypatch):
    monkeypatch.setattr(exectools, "WORKSPACE", str(tmp_path))
    return tmp_path


def test_save_validates_and_contains_paths(_ws):
    refs = attachments.save([
        {"name": "../../etc/shot.png", "mime": "image/png", "data": PNG},   # traversal in the name
        {"name": "doc.pdf", "mime": "application/pdf", "data": PDF},
        {"name": "evil.html", "mime": "text/html", "data": PNG},            # type not allowed
        {"name": "bad.png", "mime": "image/png", "data": "not base64!"},    # undecodable
    ])
    assert refs == [{"path": "uploads/shot.png", "mime": "image/png"},
                    {"path": "uploads/doc.pdf", "mime": "application/pdf"}]
    assert (_ws / "uploads" / "shot.png").read_bytes().startswith(b"\x89PNG")
    assert sorted(p.name for p in (_ws / "uploads").iterdir()) == ["doc.pdf", "shot.png"]
    # same name again never overwrites
    assert attachments.save([{"name": "shot.png", "mime": "image/png", "data": PNG}])[0]["path"] == "uploads/shot-2.png"


def test_oversized_attachment_is_dropped(monkeypatch):
    monkeypatch.setattr(attachments, "MAX_BYTES", 10)
    assert attachments.save([{"name": "big.png", "mime": "image/png", "data": PNG}]) == []


def test_content_parts_and_missing_file():
    refs = attachments.save([{"name": "a.png", "mime": "image/png", "data": PNG},
                             {"name": "b.pdf", "mime": "application/pdf", "data": PDF}])
    c = attachments.content("look", refs)
    assert c[0]["type"] == "text" and c[0]["text"].startswith("look") and "uploads/a.png" in c[0]["text"]
    assert c[1] == {"type": "image_url", "image_url": {"url": "data:image/png;base64," + PNG}}
    assert c[2]["type"] == "file" and c[2]["file"]["file_data"] == "data:application/pdf;base64," + PDF
    assert attachments.content("plain", []) == "plain"
    gone = attachments.content("x", [{"path": "uploads/nope.png", "mime": "image/png"}])
    assert len(gone) == 1 and "no longer available" in gone[0]["text"]
    # a ref can't be used to read outside the workspace or an arbitrary file type
    assert len(attachments.content("x", [{"path": "../secret.png", "mime": "image/png"}])) == 1


def test_estimate_counts_media_flat_not_base64():
    msg = {"role": "user", "content": [{"type": "text", "text": "hi"},
                                       {"type": "image_url", "image_url": {"url": "data:image/png;base64," + "A" * 400_000}}]}
    assert 1400 < ctxmgr.est_tokens([msg]) < 1700
    assert ctxmgr.text_of(msg["content"]) == "hi [image_url]"


def test_chat_message_with_image_reaches_the_llm_and_event_has_no_bytes(monkeypatch):
    seen = []

    def fake_complete(client, model, messages, schemas, *, on_delta=None, **_):
        seen.append(messages[-1])
        return {"content": "ok", "tool_calls": [], "usage": {}}

    monkeypatch.setattr(loop, "complete", fake_complete)
    ctrl = QueueChannel()
    ctrl.push(Command(CommandType.INJECT_MESSAGE, {"message": "what is this?", "attachments": [
        {"name": "shot.png", "mime": "image/png", "data": PNG}]}))
    evs = []
    status = loop.run("hello", session_id="s", work_id="w", sink=CallbackSink(evs.append), control=ctrl,
                      model="m", tool_names=[], client=object(), chat=True, idle_timeout=0.3, poll_interval=0.01)
    assert status == "completed"
    user = [m for m in seen if isinstance(m.get("content"), list)][0]
    assert user["content"][1]["image_url"]["url"].endswith(PNG)
    hi = [e for e in evs if e.type == EventType.HUMAN_INTERVENTION and e.payload.get("attachments")][0]
    assert hi.payload["attachments"] == [{"path": "uploads/shot.png", "mime": "image/png"}]
    assert PNG not in str(hi.payload)

    # resume rebuilds the same multimodal message from the saved file
    rs = rebuild_agentic([{"seq": e.seq, "type": e.type.value, "payload": e.payload} for e in evs], None, "hello")
    rebuilt = [m for m in rs.messages if isinstance(m.get("content"), list)][0]
    assert rebuilt["content"] == user["content"]
