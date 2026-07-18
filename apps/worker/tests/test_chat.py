"""Verify interactive chat mode: agent answers, waits for a follow-up user message,
answers again, then ends on idle. Stub LLM, no key. Run: py worker/tests/test_chat.py
"""

from __future__ import annotations

import json
import os
import sys
import threading
import time
from http.server import BaseHTTPRequestHandler, HTTPServer

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

from openai import OpenAI  # noqa: E402

from worker.control import Command, CommandType, QueueChannel  # noqa: E402
from worker.events import CallbackSink, Event, EventType  # noqa: E402
from worker.loop import run  # noqa: E402


class StubChat(BaseHTTPRequestHandler):
    def log_message(self, *a):
        pass

    def do_POST(self):
        n = int(self.headers.get("Content-Length", 0))
        req = json.loads(self.rfile.read(n) or b"{}")
        last_user = next((m["content"] for m in reversed(req["messages"]) if m.get("role") == "user"), "")
        chunks = [
            {"choices": [{"index": 0, "delta": {"role": "assistant", "content": f"answer to: {last_user}"}}]},
            {"choices": [{"index": 0, "delta": {}, "finish_reason": "stop"}],
             "usage": {"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2}},
        ]
        self.send_response(200); self.send_header("Content-Type", "text/event-stream"); self.end_headers()
        for c in chunks:
            c.update({"id": "x", "object": "chat.completion.chunk", "model": req.get("model")})
            self.wfile.write(f"data: {json.dumps(c)}\n\n".encode())
        self.wfile.write(b"data: [DONE]\n\n")


def test_chat_multi_turn():
    srv = HTTPServer(("127.0.0.1", 0), StubChat)
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    client = OpenAI(base_url=f"http://127.0.0.1:{srv.server_address[1]}", api_key="sk-test")

    evs: list[Event] = []
    ctrl = QueueChannel()

    def follow_up():
        # after the first answer, send one follow-up, then let it idle out
        for _ in range(300):
            answers = [e for e in evs if e.type == EventType.STEP_COMPLETED and e.payload.get("answer")]
            if answers:
                ctrl.push(Command(CommandType.INJECT_MESSAGE, {"message": "second question"}))
                return
            time.sleep(0.01)

    threading.Thread(target=follow_up, daemon=True).start()
    status = run("first question", session_id="c1", work_id="w1", sink=CallbackSink(evs.append),
                 control=ctrl, model="claude", tool_names=[], client=client,
                 chat=True, idle_timeout=0.4)
    srv.shutdown()

    assert status == "completed", status
    answers = [e for e in evs if e.type == EventType.STEP_COMPLETED and e.payload.get("answer")]
    assert len(answers) == 2, f"expected 2 answers, got {len(answers)}"
    assert "first question" in answers[0].payload["assistant"]
    assert "second question" in answers[1].payload["assistant"]
    # the follow-up was recorded as a user message intervention
    ums = [e for e in evs if e.type == EventType.HUMAN_INTERVENTION and e.payload.get("action") == "user_message"]
    assert ums and ums[0].payload["message"] == "second question"


if __name__ == "__main__":
    test_chat_multi_turn()
    print("ok  test_chat_multi_turn\n\n1 passed")
