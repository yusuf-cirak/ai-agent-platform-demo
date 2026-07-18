"""MCP client + dynamic tool registration. Spins up the stub MCP server in-process,
connects, lists tools, and dispatches an MCP tool through the gated dispatch.
Run: py worker/tests/test_mcp.py
"""

from __future__ import annotations

import json
import os
import sys
import threading
from http.server import BaseHTTPRequestHandler, HTTPServer

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

from worker import tools  # noqa: E402
from worker.control import NullChannel  # noqa: E402
from worker.events import CallbackSink, Event, EventType  # noqa: E402
from worker.remote import RemoteConnector  # noqa: E402
from worker.events import Emitter  # noqa: E402

_TOOLS = [{"name": "get_time", "description": "Return a fixed timestamp.",
           "inputSchema": {"type": "object", "properties": {}}}]


class Stub(BaseHTTPRequestHandler):
    def log_message(self, *a):
        pass

    def do_POST(self):
        n = int(self.headers.get("Content-Length", 0))
        req = json.loads(self.rfile.read(n) or b"{}")
        rid = req.get("id")
        if rid is None:
            self.send_response(202); self.end_headers(); return
        m = req.get("method")
        result = {"tools": _TOOLS} if m == "tools/list" else \
            {"content": [{"type": "text", "text": "2026-06-27T12:00:00Z"}]} if m == "tools/call" else \
            {"protocolVersion": "2024-11-05", "capabilities": {"tools": {}}, "serverInfo": {"name": "stub"}}
        body = json.dumps({"jsonrpc": "2.0", "id": rid, "result": result}).encode()
        self.send_response(200); self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body))); self.end_headers()
        self.wfile.write(body)


def test_remote_connector_and_dispatch():
    os.environ["CONNECTOR_ALLOW_PRIVATE"] = "1"  # the stub is on loopback (an "internal MCP" -> opt in)
    srv = HTTPServer(("127.0.0.1", 0), Stub)
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    url = f"http://127.0.0.1:{srv.server_address[1]}"

    mc = RemoteConnector("clock", url)
    mc.initialize()
    listed = mc.list_tools()
    assert [t["name"] for t in listed] == ["get_time"]

    # register as an agent tool + dispatch through the gated path (emits events)
    tools.register_connector_tool("conn_clock_get_time", mc, "get_time", {}, "clock")
    assert "conn_clock_get_time" in tools.schemas_for(["conn_clock_get_time"])[0]["function"]["name"]

    evs: list[Event] = []
    em = Emitter("s1", "w1", CallbackSink(evs.append))
    result = tools.dispatch(em, NullChannel(), "conn_clock_get_time", {})
    srv.shutdown()

    assert result["text"] == "2026-06-27T12:00:00Z"
    assert any(e.type == EventType.TOOL_EXECUTED and e.payload["tool"] == "conn_clock_get_time" for e in evs)


if __name__ == "__main__":
    test_remote_connector_and_dispatch()
    print("ok  test_remote_connector_and_dispatch\n\n1 passed")
