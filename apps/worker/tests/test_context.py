"""Context-window manager: budget trimming, system+recent kept, no tool orphan,
oversized tool results capped. Run: py worker/tests/test_context.py
"""

from __future__ import annotations

import os
import sys

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

from worker.context import context_budget, est_tokens, fit, trim_tool_result  # noqa: E402


def test_fit_budgets_and_keeps_system_and_recent():
    system = {"role": "system", "content": "SYS"}
    body = []
    for i in range(40):
        body.append({"role": "user", "content": ("u%d " % i) * 60})
        body.append({"role": "assistant", "content": ("a%d " % i) * 60})
    msgs = [system] + body

    fitted = fit(msgs, max_tokens=500, keep_recent=6)
    assert est_tokens(fitted) <= 500, est_tokens(fitted)
    assert fitted[0] is system                      # system always kept
    assert any("truncated" in (m.get("content") or "") for m in fitted)  # summary note present
    assert fitted[-1] is msgs[-1]                   # latest message kept
    # window starts on a clean boundary (no orphan tool right after system/note)
    after = [m for m in fitted if m is not system and "truncated" not in (m.get("content") or "")]
    assert after[0]["role"] != "tool"


def test_fit_drops_orphan_tool_lead():
    system = {"role": "system", "content": "S"}
    msgs = [
        system,
        {"role": "user", "content": "older"},
        {"role": "assistant", "content": None, "tool_calls": [{"id": "1", "function": {"name": "x", "arguments": "{}"}}]},
        {"role": "tool", "tool_call_id": "1", "content": "result"},
        {"role": "user", "content": "newer"},
        {"role": "assistant", "content": "answer"},
    ]
    # force a tight budget + keep_recent that would slice starting at the tool message
    fitted = fit(msgs, max_tokens=10, keep_recent=3)
    non_sys = [m for m in fitted if m.get("role") != "system"]
    assert non_sys[0]["role"] != "tool"  # orphan tool dropped


def test_trim_tool_result():
    out = trim_tool_result("x" * 5000, max_chars=2000)
    assert len(out) < 2100 and "truncated" in out
    assert trim_tool_result("short") == "short"


def test_context_budget_override_and_fallback(monkeypatch):
    monkeypatch.delenv("LITELLM_URL", raising=False)
    monkeypatch.delenv("CONTEXT_TOKENS", raising=False)
    assert context_budget("claude") == 102_400
    monkeypatch.setenv("LITELLM_URL", "http://127.0.0.1:1")  # unreachable -> fallback
    assert context_budget("claude") == 102_400
    monkeypatch.setenv("CONTEXT_TOKENS", "5000")
    assert context_budget("claude") == 5000


def test_context_budget_from_model_info(monkeypatch):
    import io
    import urllib.request
    monkeypatch.delenv("CONTEXT_TOKENS", raising=False)
    monkeypatch.setenv("LITELLM_URL", "http://litellm")
    body = b'{"data":[{"model_name":"claude","model_info":{"max_input_tokens":1000000}}]}'
    monkeypatch.setattr(urllib.request, "urlopen", lambda *a, **k: io.BytesIO(body))
    assert context_budget("claude") == 800_000


def test_under_budget_untouched():
    msgs = [{"role": "system", "content": "s"}, {"role": "user", "content": "hi"}]
    assert fit(msgs, max_tokens=10000) is msgs


def test_compaction_summarizes_dropped_middle():
    system = {"role": "system", "content": "SYS"}
    middle = [{"role": "user", "content": "X" * 4000} for _ in range(20)]
    last = {"role": "user", "content": "LAST question"}
    seen = {"n": 0}

    def summarize(old):
        seen["n"] = len(old)
        return "RECAP of %d msgs" % len(old)

    out = fit([system] + middle + [last], max_tokens=2000, summarizer=summarize)
    joined = " ".join(str(m.get("content")) for m in out)
    assert seen["n"] > 0                       # summarizer ran on the dropped middle
    assert "RECAP of" in joined                # its recap was injected
    assert out[0] is system                    # system kept
    assert "LAST question" in joined           # recency kept
    assert est_tokens(out) <= 2000


if __name__ == "__main__":
    for fn in [v for k, v in sorted(globals().items()) if k.startswith("test_") and not v.__code__.co_argcount]:
        fn()
        print("ok ", fn.__name__)
    print("\ndone")
