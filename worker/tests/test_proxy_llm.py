"""Verify ProxyLLM speaks the OpenAI-compatible contract LiteLLM exposes, using
a local stub (no key, no network). Proves the worker<->proxy wiring offline.
Run: py worker/tests/test_proxy_llm.py
"""

from __future__ import annotations

import json
import os
import sys
import threading
from http.server import BaseHTTPRequestHandler, HTTPServer

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

from worker.llm import ProxyLLM  # noqa: E402


class StubHandler(BaseHTTPRequestHandler):
    def log_message(self, *a):  # silence
        pass

    def do_POST(self):
        n = int(self.headers.get("Content-Length", 0))
        self.rfile.read(n)
        if self.path.endswith("/chat/completions"):
            plan = {"steps": [{"description": "do it", "tool": "calc", "args": {"expr": "6*7"}}]}
            body = {"choices": [{"message": {"content": json.dumps(plan)}}]}
        elif self.path.endswith("/embeddings"):
            body = {"data": [{"embedding": [0.1, 0.2, 0.3]}]}
        else:
            self.send_response(404); self.end_headers(); return
        data = json.dumps(body).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)


def test_proxy_llm_contract():
    srv = HTTPServer(("127.0.0.1", 0), StubHandler)
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    base = f"http://127.0.0.1:{srv.server_address[1]}"

    llm = ProxyLLM(base_url=base, model="claude")
    plan = llm.make_plan("anything")
    assert len(plan.steps) == 1
    assert plan.steps[0].tool == "calc"
    assert plan.steps[0].args["expr"] == "6*7"

    vec = llm.embed("anything")
    assert vec == [0.1, 0.2, 0.3]

    srv.shutdown()


if __name__ == "__main__":
    test_proxy_llm_contract()
    print("ok  test_proxy_llm_contract\n\n1 passed")
