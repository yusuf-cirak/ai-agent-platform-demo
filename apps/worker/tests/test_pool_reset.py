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


def test_reset_never_touches_unconfigured_paths(tmp_path, monkeypatch):
    monkeypatch.delenv("WORKSPACE", raising=False)
    monkeypatch.delenv("LOCAL_DB", raising=False)
    monkeypatch.chdir(tmp_path)
    (tmp_path / "keep.txt").write_text("keep")
    _reset_scratch()
    assert (tmp_path / "keep.txt").exists()
