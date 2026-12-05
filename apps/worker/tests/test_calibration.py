"""Provider-reported usage calibrates the chars/4 context estimate."""

from __future__ import annotations

import json
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

from worker import context as ctxmgr  # noqa: E402
from worker import loop  # noqa: E402
from worker.events import CallbackSink  # noqa: E402


def test_calibrate_moves_toward_actual_and_is_clamped():
    assert ctxmgr.calibrate(1.0, 1000, 1500) == 1.25          # EMA halfway to 1.5
    assert ctxmgr.calibrate(1.0, 1000, 0) == 1.0              # no usage reported -> unchanged
    assert ctxmgr.calibrate(1.0, 0, 500) == 1.0
    assert ctxmgr.calibrate(2.0, 10, 100000) == 2.0           # clamped high
    assert ctxmgr.calibrate(0.5, 100000, 10) == 0.5           # clamped low


def test_fit_compacts_earlier_when_estimates_run_low():
    msgs = [{"role": "system", "content": "s"}] + [
        {"role": "user" if i % 2 == 0 else "assistant", "content": "x" * 400} for i in range(20)]
    budget = ctxmgr.est_tokens(msgs) + 10
    assert ctxmgr.fit(msgs, budget) is msgs                               # fits by raw estimate
    assert len(ctxmgr.fit(msgs, budget, scale=1.5)) < len(msgs)           # real tokens are 1.5x -> compact
    assert len(ctxmgr.fit(msgs, budget, overhead=500)) < len(msgs)        # tool schemas eat budget too
    assert ctxmgr.fit(msgs, budget * 2, scale=1.5) is msgs


def test_loop_feeds_usage_back_into_fit(monkeypatch):
    scales = []
    real_fit = ctxmgr.fit

    def spy_fit(messages, max_tokens, **kw):
        scales.append(kw.get("scale"))
        return real_fit(messages, max_tokens, **kw)

    def fake_complete(client, model, messages, schemas, *, on_delta=None, **_):
        est = ctxmgr.est_tokens(messages) + len(json.dumps(schemas)) // 4
        if len(scales) < 3:  # provider reports 2x what we estimated
            return {"content": "", "usage": {"prompt_tokens": est * 2, "total_tokens": est * 2},
                    "tool_calls": [{"id": f"c{len(scales)}", "name": "calc",
                                    "arguments": json.dumps({"expr": f"{len(scales)}+1"})}]}
        return {"content": "done", "tool_calls": [], "usage": {}}

    monkeypatch.setattr(loop.ctxmgr, "fit", spy_fit)
    monkeypatch.setattr(loop, "complete", fake_complete)
    assert loop.run("t", session_id="s", work_id="w", sink=CallbackSink(lambda e: None),
                    model="m", tool_names=["calc"], client=object()) == "completed"
    assert scales == [1.0, 1.5, 1.75]
