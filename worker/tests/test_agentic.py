"""Verify the real OpenAI/LiteLLM tool-calling loop with a stub server (no key).
The stub returns a calc tool_call, then a final answer. Run: py worker/tests/test_agentic.py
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


class StubChat(BaseHTTPRequestHandler):
    def log_message(self, *a):  # silence
        pass

    def do_POST(self):
        n = int(self.headers.get("Content-Length", 0))
        req = json.loads(self.rfile.read(n) or b"{}")
        has_tool_result = any(m.get("role") == "tool" for m in req.get("messages", []))
        if has_tool_result:
            msg = {"role": "assistant", "content": "The answer is 42."}
        else:
            msg = {"role": "assistant", "content": None, "tool_calls": [
                {"id": "call_1", "type": "function",
                 "function": {"name": "calc", "arguments": json.dumps({"expr": "6*7"})}}]}
        body = {"id": "x", "object": "chat.completion", "created": 0, "model": req.get("model"),
                "choices": [{"index": 0, "message": msg, "finish_reason": "stop"}],
                "usage": {"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15}}
        data = json.dumps(body).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)


def test_agentic_tool_calling():
    srv = HTTPServer(("127.0.0.1", 0), StubChat)
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    base = f"http://127.0.0.1:{srv.server_address[1]}"
    client = OpenAI(base_url=base, api_key="sk-test")

    evs: list[Event] = []
    status = run("what is 6*7?", session_id="ag1", work_id="w1", sink=CallbackSink(evs.append),
                 model="claude", tool_names=["calc"], client=client)
    srv.shutdown()

    assert status == "completed", status
    types = [e.type for e in evs]
    assert EventType.PLAN_CREATED in types
    # calc tool actually ran via the gated dispatch
    execd = [e for e in evs if e.type == EventType.TOOL_EXECUTED and e.payload["tool"] == "calc"]
    assert execd and execd[0].payload["result"]["value"] == 42
    # final answer + token usage captured
    done = [e for e in evs if e.type == EventType.TASK_COMPLETED][0]
    assert "42" in done.payload["summary"]
    assert done.payload["usage"]["total_tokens"] == 15


if __name__ == "__main__":
    test_agentic_tool_calling()
    print("ok  test_agentic_tool_calling\n\n1 passed")
