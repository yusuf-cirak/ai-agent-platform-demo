"""StdioRemoteConnector against a stub MCP server (subprocess, newline-delimited JSON-RPC)."""

from __future__ import annotations

import os
import sys

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

STUB = r"""
import json, sys, os
for line in sys.stdin:
    m = json.loads(line)
    if "id" not in m:
        continue  # notification
    rid = m["id"]; method = m["method"]
    if method == "initialize":
        r = {"protocolVersion": "2024-11-05", "capabilities": {}}
    elif method == "tools/list":
        r = {"tools": [{"name": "echo", "description": "echo", "inputSchema": {"type": "object"}}]}
    elif method == "tools/call":
        args = m["params"]["arguments"]
        r = {"content": [{"type": "text", "text": "echo:" + args.get("msg", "") + " env:" + os.environ.get("STUB_TOKEN", "-") + " ld:" + os.environ.get("LD_PRELOAD", "-")}]}
    else:
        r = {}
    sys.stdout.write(json.dumps({"jsonrpc": "2.0", "id": rid, "result": r}) + "\n")
    sys.stdout.flush()
"""


def main() -> None:
    from worker.remote import StdioConnector

    c = StdioRemoteConnector("stub", sys.executable, ["-c", STUB],
                       env={"STUB_TOKEN": "sekret9", "LD_PRELOAD": "/evil.so"}, timeout=10)
    try:
        c.initialize()
        tools = c.list_tools()
        assert [t["name"] for t in tools] == ["echo"], tools

        out = c.call_tool("echo", {"msg": "hi"})
        # STUB_TOKEN passed through (allowlisted); LD_PRELOAD dropped by the name filter
        assert out == {"text": "echo:hi env:sekret9 ld:-"}, out
    finally:
        c.close()
    print("test_mcp_stdio OK")


if __name__ == "__main__":
    main()
