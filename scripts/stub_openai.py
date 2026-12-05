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


def _text(content) -> str:
    """Message content as plain text: the worker sends strings or a list of content parts
    (prompt-cache markers on the system message, image/PDF attachments on user messages)."""
    if isinstance(content, list):
        return " ".join(p.get("text", "") for p in content if isinstance(p, dict))
    return content or ""


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *a):
        pass

    def do_POST(self):
        n = int(self.headers.get("Content-Length", 0))
        req = json.loads(self.rfile.read(n) or b"{}")

        if self.path.endswith("/embeddings"):
            text = req.get("input", "")
            if isinstance(text, list):
                text = " ".join(map(str, text))
            vec = [0.0] * 16  # 16-dim to match EMBED_DIM default (mock) in the test stack
            for i, ch in enumerate(text):
                vec[i % 16] += (ord(ch) % 17) / 17.0
            self._json({"data": [{"embedding": vec, "index": 0}], "model": req.get("model")})
            return

        msgs = req.get("messages", [])
        tools = req.get("tools", [])
        user = next((_text(m["content"]) for m in reversed(msgs) if m.get("role") == "user"), "")
        system = next((_text(m["content"]) for m in msgs if m.get("role") == "system"), "")
        tool_results = [m for m in msgs if m.get("role") == "tool"]
        if "project planner" in (system or "").lower():
            # Loop planner (no tools; expects {"tasks":[...]}). Parse the AGENTS/GOAL user
            # prompt and emit a minimal valid DAG so keyless dev can plan loops.
            agent = "agent"
            for ln in (user or "").splitlines():
                ln = ln.strip()
                if ln.startswith("- "):  # "- <name>: <soul>"
                    agent = ln[2:].split(":", 1)[0].strip() or agent
                    break
            goal = user.split("GOAL:", 1)[-1].strip() or "Complete the task"
            plan = {"tasks": [{"key": "t1", "title": goal[:120], "agent": agent, "depends_on": []}]}
            self._reply(req, {"role": "assistant", "content": json.dumps(plan)})
            return
        if tool_results or not tools:
            # answer using the latest tool result (if any)
            ctx = _text(tool_results[-1].get("content", ""))[:200] if tool_results else ""
            msg = {"role": "assistant", "content": (("Based on tool output: " + ctx) if ctx else f"Answer to: {user[:80]}")}
        else:
            names = [t["function"]["name"] for t in tools]
            if "ask_user" in names and "ask" in user.lower():
                # demo the ask_user flow when the task mentions "ask"
                args = {"question": user or "Pick one", "options": ["Option A", "Option B", "Option C"], "multi": "multi" in user.lower()}
                fn_name = "ask_user"
            else:
                # call the FIRST offered NON-ask tool with synthesized args
                fn = next((t["function"] for t in tools if t["function"]["name"] != "ask_user"), tools[0]["function"])
                fn_name = fn["name"]
                props = fn.get("parameters", {}).get("properties", {})
                args = {}
                for k, spec in props.items():
                    if k == "expr":
                        args[k] = "6*7"
                    elif k == "command":
                        args[k] = "echo durable-exec && pwd && git --version | head -1"
                    elif k == "query":
                        args[k] = user
                    else:
                        args[k] = "test" if spec.get("type") == "string" else 1
            msg = {"role": "assistant", "content": None, "tool_calls": [
                {"id": "call_1", "type": "function", "function": {"name": fn_name, "arguments": json.dumps(args)}}]}
        self._reply(req, msg)

    def _reply(self, req, msg):
        """One assistant message, as a plain completion or (stream=true) as SSE chunks."""
        base = {"id": "x", "created": 0, "model": req.get("model")}
        usage = {"prompt_tokens": 20, "completion_tokens": 8, "total_tokens": 28}
        if not req.get("stream"):
            self._json({**base, "object": "chat.completion", "usage": usage,
                        "choices": [{"index": 0, "message": msg, "finish_reason": "stop"}]})
            return
        delta = dict(msg)
        if delta.get("tool_calls"):  # streamed tool calls carry their position
            delta["tool_calls"] = [{**tc, "index": i} for i, tc in enumerate(delta["tool_calls"])]
        finish = "tool_calls" if msg.get("tool_calls") else "stop"
        chunks = [
            {**base, "object": "chat.completion.chunk", "choices": [{"index": 0, "delta": delta, "finish_reason": None}]},
            {**base, "object": "chat.completion.chunk", "choices": [{"index": 0, "delta": {}, "finish_reason": finish}]},
            {**base, "object": "chat.completion.chunk", "choices": [], "usage": usage},
        ]
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.send_header("Connection", "close")  # no Content-Length: the body ends with the connection
        self.end_headers()
        for c in chunks:
            self.wfile.write(b"data: " + json.dumps(c).encode() + b"\n\n")
        self.wfile.write(b"data: [DONE]\n\n")
        self.close_connection = True

    def _json(self, body):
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
