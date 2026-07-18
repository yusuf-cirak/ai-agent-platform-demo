"""aap CLI argument wiring. Run: py worker/tests/test_aapcli.py"""

from __future__ import annotations

import os
import sys

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

from worker import aapcli  # noqa: E402


def test_parser_routes():
    p = aapcli.build_parser()
    a = p.parse_args(["kb", "search", "what is X", "-k", "2"])
    assert a.fn is aapcli.cmd_kb_search and a.query == "what is X" and a.k == 2

    a = p.parse_args(["task", "update", "--status", "failed", "--result", "blocked"])
    assert a.fn is aapcli.cmd_task_update and a.status == "failed" and a.result == "blocked"

    a = p.parse_args(["context"])
    assert a.fn is aapcli.cmd_context


if __name__ == "__main__":
    test_parser_routes()
    print("ok  aapcli\n\npassed")
