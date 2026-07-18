"""Outcome mode: the agent's final answer is graded against a rubric each iteration; if not
satisfied and under max_iterations, feedback is fed back and it retries. Stub chat always
returns a final answer (no tools); a fake grader is unsatisfied on iter 1, satisfied on iter 2.
Run: py worker/tests/test_outcomes.py
"""

from __future__ import annotations

import json
import os
import sys
import threading
from http.server import BaseHTTPRequestHandler, HTTPServer

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

from openai import OpenAI  # noqa: E402

from worker.events import CallbackSink, Event, EventType  # noqa: E402
from worker.loop import run  # noqa: E402


class StubFinal(BaseHTTPRequestHandler):
    def log_message(self, *a):
        pass

    def do_POST(self):
        n = int(self.headers.get("Content-Length", 0))
        req = json.loads(self.rfile.read(n) or b"{}")
        usage = {"prompt_tokens": 5, "completion_tokens": 3, "total_tokens": 8}
        # always a final answer (no tool calls) -> exercises the outcome grade+iterate branch
        chunks = [
            {"choices": [{"index": 0, "delta": {"role": "assistant", "content": "draft answer"}}]},
            {"choices": [{"index": 0, "delta": {}, "finish_reason": "stop"}], "usage": usage},
        ]
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()
        for c in chunks:
            c.update({"id": "x", "object": "chat.completion.chunk", "model": req.get("model")})
            self.wfile.write(f"data: {json.dumps(c)}\n\n".encode())
        self.wfile.write(b"data: [DONE]\n\n")


def test_outcome_iterates_until_satisfied():
    srv = HTTPServer(("127.0.0.1", 0), StubFinal)
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    client = OpenAI(base_url=f"http://127.0.0.1:{srv.server_address[1]}", api_key="sk-test")

    calls = {"n": 0}

    def fake_grade(answer):
        calls["n"] += 1
        if calls["n"] == 1:
            return (0, False, "add more detail")   # unsatisfied -> should iterate
        return (100, True, "")                      # satisfied -> stop

    evs: list[Event] = []
    status = run("write something", session_id="s1", work_id="w1", sink=CallbackSink(evs.append),
                 model="claude", tool_names=[], client=client,
                 outcome_grade=fake_grade, outcome_rubric="be detailed", max_iterations=3)
    srv.shutdown()

    assert status == "completed", status
    oe = [e for e in evs if e.type == EventType.OUTCOME_EVALUATION]
    assert len(oe) == 2, [e.payload for e in oe]           # graded twice (iter1 fail, iter2 pass)
    assert oe[0].payload["satisfied"] is False and oe[0].payload["score"] == 0
    assert oe[1].payload["satisfied"] is True
    assert calls["n"] == 2                                  # grader called exactly twice


def test_outcome_stops_at_max_iterations():
    srv = HTTPServer(("127.0.0.1", 0), StubFinal)
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    client = OpenAI(base_url=f"http://127.0.0.1:{srv.server_address[1]}", api_key="sk-test")

    calls = {"n": 0}

    def never_satisfied(answer):
        calls["n"] += 1
        return (10, False, "still not enough")

    evs: list[Event] = []
    status = run("write something", session_id="s2", work_id="w1", sink=CallbackSink(evs.append),
                 model="claude", tool_names=[], client=client,
                 outcome_grade=never_satisfied, outcome_rubric="impossible", max_iterations=2)
    srv.shutdown()

    # bounded by max_iterations: exactly 2 grades, then it stops (doesn't loop forever)
    assert calls["n"] == 2, calls["n"]
    assert status in ("completed", "failed"), status


if __name__ == "__main__":
    test_outcome_iterates_until_satisfied()
    test_outcome_stops_at_max_iterations()
    print("ok")
