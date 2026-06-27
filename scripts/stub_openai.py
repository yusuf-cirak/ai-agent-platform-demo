"""Stub OpenAI-compatible chat server for keyless A4 verification.

First turn -> emits a search_kb tool_call. After a tool result comes back ->
returns a final answer that quotes the retrieved content. Lets us exercise the
whole agentic chain (agent config -> tool-calling loop -> search_kb -> control
plane knowledge) without a real LLM key.

Run: py scripts/stub_openai.py [port]
"""

from __future__ import annotations

import json
import sys
from http.server import BaseHTTPRequestHandler, HTTPServer


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *a):
        pass

    def do_POST(self):
        n = int(self.headers.get("Content-Length", 0))
        req = json.loads(self.rfile.read(n) or b"{}")
        msgs = req.get("messages", [])
        tool_results = [m for m in msgs if m.get("role") == "tool"]
        if tool_results:
            retrieved = tool_results[-1].get("content", "")
            msg = {"role": "assistant", "content": "Based on the knowledge base: " + retrieved[:200]}
        else:
            user = next((m["content"] for m in reversed(msgs) if m.get("role") == "user"), "")
            msg = {"role": "assistant", "content": None, "tool_calls": [
                {"id": "call_1", "type": "function",
                 "function": {"name": "search_kb", "arguments": json.dumps({"query": user})}}]}
        body = {"id": "x", "object": "chat.completion", "created": 0, "model": req.get("model"),
                "choices": [{"index": 0, "message": msg, "finish_reason": "stop"}],
                "usage": {"prompt_tokens": 20, "completion_tokens": 8, "total_tokens": 28}}
        data = json.dumps(body).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)


if __name__ == "__main__":
    port = int(sys.argv[1]) if len(sys.argv) > 1 else 4010
    print(f"stub openai on :{port}", flush=True)
    HTTPServer(("0.0.0.0", port), Handler).serve_forever()  # 0.0.0.0 so k8s pods can reach it
