"""Warm-pool scratch reset: no workspace/event-log carry-over between sessions."""

from __future__ import annotations

import os
import sys

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

from worker.exectools import reset_scratch as _reset_scratch  # noqa: E402


def test_reset_wipes_workspace_and_local_db(tmp_path, monkeypatch):
    ws = tmp_path / "ws"
    (ws / "sub").mkdir(parents=True)
    (ws / "secret.txt").write_text("tenant A data")
    (ws / "sub" / "x").write_text("x")
    db = tmp_path / "session.db"
    db.write_text("old events")
    monkeypatch.setenv("WORKSPACE", str(ws))
    monkeypatch.setenv("LOCAL_DB", str(db))
    _reset_scratch()
    assert ws.is_dir() and list(ws.iterdir()) == []
    assert not db.exists()


def test_resumed_session_keeps_its_workspace_but_gets_a_fresh_event_log(tmp_path, monkeypatch):
    ws = tmp_path / "ws"
    ws.mkdir()
    (ws / "work.txt").write_text("in progress")
    db = tmp_path / "session.db"
    db.write_text("old events")
    monkeypatch.setenv("WORKSPACE", str(ws))
    monkeypatch.setenv("LOCAL_DB", str(db))
    _reset_scratch(keep_workspace=True)
    assert (ws / "work.txt").exists() and not db.exists()


def test_pool_assignment_survives_a_container_restart(tmp_path, monkeypatch):
    """A crashed pool worker takes its session back (same id, token, model credential) instead
    of registering for a new one; a session that ended cleanly leaves nothing behind."""
    from worker import exectools as m
    monkeypatch.setenv("ASSIGNMENT_FILE", str(tmp_path / "assignment.json"))
    assert m.restore_assignment() == 0  # first start: nothing to take back
    for k, v in {"SESSION_ID": "s-1", "TASK": "do it", "WORKER_TOKEN": "tok", "CHAT": "1",
                 "MODEL_CRED": '{"model": "m"}'}.items():
        monkeypatch.setenv(k, v)
    monkeypatch.delenv("AGENT_ID", raising=False)
    m.save_assignment()
    for k in ("SESSION_ID", "TASK", "WORKER_TOKEN", "CHAT", "MODEL_CRED"):  # the container restarts
        monkeypatch.delenv(k)
    assert m.restore_assignment() == 1
    assert (os.environ["SESSION_ID"], os.environ["WORKER_TOKEN"], os.environ["CHAT"]) == ("s-1", "tok", "1")
    assert os.environ["MODEL_CRED"] == '{"model": "m"}' and "AGENT_ID" not in os.environ
    assert m.restore_assignment() == 2  # every restart counts, so a crash loop can be cut off
    m.clear_assignment()
    assert m.restore_assignment() == 0
    (tmp_path / "assignment.json").write_text("not json")
    assert m.restore_assignment() == 0


def test_reset_never_touches_unconfigured_paths(tmp_path, monkeypatch):
    monkeypatch.delenv("WORKSPACE", raising=False)
    monkeypatch.delenv("LOCAL_DB", raising=False)
    monkeypatch.chdir(tmp_path)
    (tmp_path / "keep.txt").write_text("keep")
    _reset_scratch()
    assert (tmp_path / "keep.txt").exists()
