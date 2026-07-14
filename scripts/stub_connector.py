"""Tiny stub remote connector: an MCP-protocol server (Streamable HTTP / JSON-RPC) for testing the worker's MCP
client. Exposes one tool `get_time`. Run: py scripts/stub_connector.py [port]
"""

from __future__ import annotations

import json
import sys
from http.server import BaseHTTPRequestHandler, HTTPServer

TOOLS = [{"name": "get_time", "description": "Return a fixed timestamp.",
          "inputSchema": {"type": "object", "properties": {}}}]


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *a):
        pass

    def do_POST(self):
        n = int(self.headers.get("Content-Length", 0))
        req = json.loads(self.rfile.read(n) or b"{}")
        method, rid = req.get("method"), req.get("id")
        if rid is None:  # a notification (e.g. notifications/initialized)
            self.send_response(202); self.end_headers(); return

        if method == "initialize":
            result = {"protocolVersion": "2024-11-05", "capabilities": {"tools": {}},
                      "serverInfo": {"name": "stub-mcp", "version": "0.1"}}
        elif method == "tools/list":
            result = {"tools": TOOLS}
        elif method == "tools/call":
            if req["params"]["name"] == "get_time":
                result = {"content": [{"type": "text", "text": "2026-06-27T12:00:00Z"}]}
            else:
                result = {"content": [{"type": "text", "text": "unknown tool"}], "isError": True}
        else:
            result = {}

        body = json.dumps({"jsonrpc": "2.0", "id": rid, "result": result}).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Mcp-Session-Id", "stub-session")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)


if __name__ == "__main__":
    port = int(sys.argv[1]) if len(sys.argv) > 1 else 4020
    print(f"stub mcp on :{port}", flush=True)
    HTTPServer(("0.0.0.0", port), Handler).serve_forever()
