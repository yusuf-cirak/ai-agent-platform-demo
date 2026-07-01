"""Minimal MCP (Model Context Protocol) client over Streamable HTTP / JSON-RPC.

An agent's bound MCP servers become agent tools: connect, list_tools, and route
tool calls through the existing gated dispatch. Covers the common JSON-RPC-over-
HTTP case (direct JSON or a single SSE data frame). ponytail: no full SSE
streaming / stdio transport yet — add when a server needs it.
"""

from __future__ import annotations

import json
import urllib.request
from typing import Any

from . import guard


class _NoRedirect(urllib.request.HTTPRedirectHandler):
    """SSRF hardening: a stored-safe MCP URL must not be able to 302 the worker
    into the internal network (e.g. cloud metadata). Block all redirects."""

    def redirect_request(self, *a, **k):
        return None


_opener = urllib.request.build_opener(_NoRedirect())


def _parse(body: str, ctype: str) -> dict:
    if "event-stream" in ctype:  # take the first SSE data frame
        for line in body.splitlines():
            if line.startswith("data:"):
                return json.loads(line[5:].strip())
        return {}
    return json.loads(body or "{}")


class MCPClient:
    def __init__(self, name: str, url: str, headers: dict | None = None) -> None:
        self.name = name
        self.url = url
        self._auth = dict(headers or {})  # resolved auth headers (e.g. Authorization)
        self.session_id: str | None = None
        self._id = 0

    def _rpc(self, method: str, params: Any = None, notify: bool = False) -> Any:
        self._id += 1
        payload: dict[str, Any] = {"jsonrpc": "2.0", "method": method}
        if not notify:
            payload["id"] = self._id
        if params is not None:
            payload["params"] = params
        headers = {"Content-Type": "application/json", "Accept": "application/json, text/event-stream"}
        headers.update(self._auth)  # resolved auth (Authorization etc.)
        if self.session_id:
            headers["Mcp-Session-Id"] = self.session_id
        # SSRF: a stored MCP URL must not reach internal/loopback/metadata targets by default.
        # Internal MCP servers (localhost demo, in-cluster) opt in with MCP_ALLOW_PRIVATE=1.
        if not guard.egress_allowed(self.url, "MCP_ALLOW_PRIVATE"):
            raise RuntimeError(f"mcp blocked: {self.url} resolves to an internal/private address")
        req = urllib.request.Request(self.url, data=json.dumps(payload).encode(), headers=headers, method="POST")
        with _opener.open(req, timeout=20) as r:  # noqa: S310 (redirects disabled above)
            sid = r.headers.get("Mcp-Session-Id")
            if sid:
                self.session_id = sid
            body = r.read().decode()
            ctype = r.headers.get("Content-Type", "")
        if notify:
            return None
        data = _parse(body, ctype)
        if data.get("error"):
            raise RuntimeError(f"mcp error: {data['error']}")
        return data.get("result")

    def initialize(self) -> None:
        self._rpc("initialize", {"protocolVersion": "2024-11-05", "capabilities": {},
                                 "clientInfo": {"name": "aap-worker", "version": "0.1"}})
        self._rpc("notifications/initialized", notify=True)

    def list_tools(self) -> list[dict]:
        res = self._rpc("tools/list", {})
        return res.get("tools", []) if res else []

    def call_tool(self, name: str, args: dict) -> Any:
        res = self._rpc("tools/call", {"name": name, "arguments": args})
        # MCP returns content blocks; surface text directly, else the raw result
        if isinstance(res, dict) and isinstance(res.get("content"), list):
            texts = [c.get("text") for c in res["content"] if c.get("type") == "text"]
            if texts:
                return {"text": "\n".join(texts)}
        return res
