"""Minimal MCP (Model Context Protocol) client over Streamable HTTP / JSON-RPC.

An agent's bound MCP servers become agent tools: connect, list_tools, and route
tool calls through the existing gated dispatch. Covers the common JSON-RPC-over-
HTTP case (direct JSON or a single SSE data frame). ponytail: no full SSE
streaming / stdio transport yet — add when a server needs it.
"""

from __future__ import annotations

import json
import os
import time
import urllib.request
from typing import Any

from . import guard


class _NoRedirect(urllib.request.HTTPRedirectHandler):
    """SSRF hardening: a stored-safe MCP URL must not be able to 302 the worker
    into the internal network (e.g. cloud metadata). Block all redirects."""

    def redirect_request(self, *a, **k):
        return None


# connects to the IP the egress guard checked (no DNS-rebinding window)
_opener = guard.pinned_opener(_NoRedirect(), allow_env="CONNECTOR_ALLOW_PRIVATE")


def _parse(body: str, ctype: str) -> dict:
    if "event-stream" in ctype:  # take the first SSE data frame
        for line in body.splitlines():
            if line.startswith("data:"):
                return json.loads(line[5:].strip())
        return {}
    return json.loads(body or "{}")


class RemoteConnector:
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
        # Internal MCP servers (localhost demo, in-cluster) opt in with CONNECTOR_ALLOW_PRIVATE=1.
        if not guard.egress_allowed(self.url, "CONNECTOR_ALLOW_PRIVATE"):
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
        return _surface(res)


def _surface(res: Any) -> Any:
    """MCP returns content blocks; surface text directly, else the raw result."""
    if isinstance(res, dict) and isinstance(res.get("content"), list):
        texts = [c.get("text") for c in res["content"] if c.get("type") == "text"]
        if texts:
            return {"text": "\n".join(texts)}
    return res


class StdioConnector:
    """Local MCP server: spawn `command args...` and speak newline-delimited JSON-RPC
    over stdin/stdout (the MCP stdio transport). Same duck-typed surface as RemoteConnector.

    env is EXTRA env for the child only (secrets resolved CP-side); names are filtered
    through the same allowlist as skill env so a server spec can't hijack the loader.
    """

    def __init__(self, name: str, command: str, args: list[str] | None = None,
                 env: dict | None = None, timeout: float = 30.0) -> None:
        import subprocess

        from .exectools import env_name_ok

        self.name = name
        self.timeout = timeout
        self._id = 0
        child_env = dict(os.environ)
        for k, v in (env or {}).items():
            if v and env_name_ok(k):
                child_env[str(k)] = str(v)
        self._proc = subprocess.Popen(  # noqa: S603 (admin-defined server command; hardened pod)
            [command, *(args or [])], stdin=subprocess.PIPE, stdout=subprocess.PIPE,
            stderr=subprocess.DEVNULL, env=child_env, text=True, bufsize=1)
        # reader thread + queue: portable timeouts (no select on Windows pipes)
        import queue
        import threading
        self._lines: queue.Queue[str | None] = queue.Queue()

        def _pump() -> None:
            for line in self._proc.stdout:  # type: ignore[union-attr]
                self._lines.put(line)
            self._lines.put(None)  # EOF

        threading.Thread(target=_pump, daemon=True).start()

    def _rpc(self, method: str, params: Any = None, notify: bool = False) -> Any:
        import queue

        msg: dict[str, Any] = {"jsonrpc": "2.0", "method": method}
        if params is not None:
            msg["params"] = params
        if not notify:
            self._id += 1
            msg["id"] = self._id
        assert self._proc.stdin is not None
        self._proc.stdin.write(json.dumps(msg) + "\n")
        self._proc.stdin.flush()
        if notify:
            return None
        deadline = time.monotonic() + self.timeout
        while True:
            try:
                line = self._lines.get(timeout=max(0.05, deadline - time.monotonic()))
            except queue.Empty:
                raise TimeoutError(f"mcp stdio {self.name}: no response to {method}") from None
            if line is None:
                raise RuntimeError(f"mcp stdio {self.name}: server exited")
            try:
                data = json.loads(line)
            except ValueError:
                continue  # non-JSON noise on stdout
            if data.get("id") != self._id:
                continue  # notification / stale reply
            if "error" in data:
                raise RuntimeError(f"mcp {self.name} error: {data['error']}")
            return data.get("result")

    def initialize(self) -> None:
        self._rpc("initialize", {"protocolVersion": "2024-11-05",
                                 "capabilities": {}, "clientInfo": {"name": "aap-worker", "version": "1"}})
        self._rpc("notifications/initialized", notify=True)

    def list_tools(self) -> list[dict]:
        res = self._rpc("tools/list")
        return res.get("tools", []) if isinstance(res, dict) else []

    def call_tool(self, name: str, args: dict) -> Any:
        return _surface(self._rpc("tools/call", {"name": name, "arguments": args}))

    def close(self) -> None:
        try:
            self._proc.terminate()
        except Exception:  # noqa: BLE001
            pass
