"""Tool-arg validation + repair: malformed model output is rejected with a structured
error (the model self-repairs) — the model-agnostic guarantee for the gate.
Run: py worker/tests/test_validation.py
"""

from __future__ import annotations

import os
import sys

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

from worker import tools  # noqa: E402
from worker.control import NullChannel  # noqa: E402
from worker.events import CallbackSink, Emitter  # noqa: E402


def test_validate_args():
    assert tools.validate_args("ask_user", {"question": "q", "options": ["a", "b"]}) is None
    assert "missing" in tools.validate_args("ask_user", {"question": "q"})           # options required
    assert "must be array" in tools.validate_args("ask_user", {"question": "q", "options": "a,b"})  # wrong type
    assert "must be boolean" in tools.validate_args("ask_user", {"question": "q", "options": ["a"], "multi": "yes"})
    assert tools.validate_args("unknown_tool_xyz", {}) is None  # unknown -> skip


def test_dispatch_invalid_args_does_not_execute_or_block():
    evs = []
    em = Emitter("s1", "w1", CallbackSink(evs.append))
    # options as a string (a common weak-model mistake) -> structured error, no human prompt
    res = tools.dispatch(em, NullChannel(), "ask_user", {"question": "pick", "options": "a,b"})
    assert res["error"] == "invalid_arguments"
    assert "expected" in res  # the schema is handed back so the model can self-repair
    # traced as requested+executed(error), not actually run
    types = [e.type.value if hasattr(e.type, "value") else e.type for e in evs]
    assert "ToolRequested" in types and "ToolExecuted" in types


if __name__ == "__main__":
    test_validate_args()
    test_dispatch_invalid_args_does_not_execute_or_block()
    print("ok  validation\n\npassed")
