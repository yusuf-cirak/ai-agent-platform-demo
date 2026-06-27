"""Sandbox terminal tools: write/read/edit a file, run bash.
Run: py worker/tests/test_exectools.py
"""

from __future__ import annotations

import os
import sys
import tempfile

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

from worker import exectools  # noqa: E402


def test_file_tools():
    with tempfile.TemporaryDirectory(ignore_cleanup_errors=True) as d:
        exectools.WORKSPACE = d
        assert exectools._write_file({"path": "a.txt", "content": "hello"})["ok"]
        assert exectools._read_file({"path": "a.txt"})["content"] == "hello"
        assert exectools._edit_file({"path": "a.txt", "old": "hello", "new": "world"})["ok"]
        assert exectools._read_file({"path": "a.txt"})["content"] == "world"
        # missing old string -> ok False
        assert not exectools._edit_file({"path": "a.txt", "old": "nope", "new": "x"})["ok"]
        # nested path auto-creates dirs
        assert exectools._write_file({"path": "sub/b.txt", "content": "y"})["ok"]
        assert exectools._read_file({"path": "sub/b.txt"})["content"] == "y"


def test_bash():
    with tempfile.TemporaryDirectory(ignore_cleanup_errors=True) as d:
        exectools.WORKSPACE = d
        r = exectools._bash({"command": "echo durable && exit 3"})
        if "error" in r:  # bash not on PATH (e.g. minimal CI) -> skip
            print("(bash unavailable, skipping)", file=sys.stderr)
            return
        assert "durable" in r["output"]
        assert r["exit_code"] == 3


if __name__ == "__main__":
    test_file_tools()
    test_bash()
    print("ok  exectools\n\npassed")
