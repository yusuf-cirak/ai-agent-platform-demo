"""Headless-browser tool for pages that need JavaScript or interaction.

OPTIONAL: needs the `playwright` package and a Chromium build (`playwright install chromium`);
neither is in requirements.txt / the default image. Without them the tool is not offered and
returns a clear error if called.

Egress: the SSRF guard is applied to the start URL AND to every request the page makes
(navigations, redirects, subresources, XHR/fetch) via request interception. Service workers
are blocked and WebSockets closed, since neither goes through interception.

DNS rebinding: interception only sees URLs — Chromium resolves the name again when it
connects. So all browser traffic is sent through a local forward proxy (_EgressProxy) that
resolves once, checks the addresses and connects to a checked IP (guard.connect_checked).
HTTPS stays end-to-end inside the CONNECT tunnel, so Chromium still verifies the certificate
against the hostname.
"""

from __future__ import annotations

import importlib.util
import select
import socket
import socketserver
import threading
import urllib.parse
from typing import Any

from . import guard

_MAX_STEPS = 20


def _pipe(a: socket.socket, b: socket.socket) -> None:
    """Relay bytes both ways until either side closes or the pair is idle for 60 s."""
    while True:
        ready, _, _ = select.select([a, b], [], [], 60)
        if not ready:
            return
        for s in ready:
            data = s.recv(65536)
            if not data:
                return
            (b if s is a else a).sendall(data)


class _Relay(socketserver.BaseRequestHandler):
    """One proxied connection: a CONNECT tunnel (https) or one plain-http request."""

    def handle(self) -> None:
        c = self.request
        c.settimeout(30)
        try:
            head = b""
            while b"\r\n\r\n" not in head:
                chunk = c.recv(65536)
                if not chunk or len(head) > 65536:
                    return
                head += chunk
            hdr, _, body = head.partition(b"\r\n\r\n")
            line, _, hdr = hdr.partition(b"\r\n")
            method, target, _ = line.decode("latin-1").split(" ", 2)
            if method == "CONNECT":
                host, _, port = target.rpartition(":")
                up = guard.connect_checked(host.strip("[]"), int(port), 20)
                c.sendall(b"HTTP/1.1 200 Connection established\r\n\r\n")
                first = body
            else:
                u = urllib.parse.urlsplit(target)
                if u.scheme != "http" or not u.hostname:
                    raise ValueError("not an http URL")
                up = guard.connect_checked(u.hostname, u.port or 80, 20)
                # one request per connection: a kept-alive proxy connection may carry the next
                # request for a DIFFERENT host, which would skip the check
                keep = [h for h in hdr.split(b"\r\n")
                        if h and not h.lower().startswith((b"proxy-connection:", b"connection:"))]
                path = (u.path or "/") + ("?" + u.query if u.query else "")
                first = (f"{method} {path} HTTP/1.1\r\n".encode("latin-1")
                         + b"\r\n".join(keep + [b"Connection: close"]) + b"\r\n\r\n" + body)
        except (OSError, ValueError):  # blocked, unresolvable, unreachable or malformed
            try:
                msg = b"blocked by the egress guard: internal/private or unreachable address"
                c.sendall(b"HTTP/1.1 403 Forbidden\r\nContent-Type: text/plain\r\nContent-Length: %d\r\n"
                          b"Connection: close\r\n\r\n%s" % (len(msg), msg))
            except OSError:
                pass
            return
        with up:
            try:
                if first:
                    up.sendall(first)
                _pipe(c, up)
            except OSError:
                pass


class _EgressProxy(socketserver.ThreadingTCPServer):
    """Loopback forward proxy for the browser; every upstream connection is egress-checked."""
    daemon_threads = True
    allow_reuse_address = True

    def __init__(self) -> None:
        super().__init__(("127.0.0.1", 0), _Relay)
        threading.Thread(target=self.serve_forever, daemon=True).start()

    @property
    def url(self) -> str:
        return f"http://127.0.0.1:{self.server_address[1]}"

    def stop(self) -> None:
        self.shutdown()
        self.server_close()


def available() -> bool:
    return importlib.util.find_spec("playwright") is not None


def _allowed(url: str, cache: dict[str, bool] | None = None) -> bool:
    """http(s) to a public address only. Inline data:/blob:/about: never touch the network."""
    if url.startswith(("data:", "blob:", "about:")):
        return True
    if not url.startswith(("http://", "https://")):
        return False  # file:, ftp:, chrome:, view-source:, ...
    if cache is None:
        return guard.egress_allowed(url, "HTTP_ALLOW_PRIVATE")
    host = url.split("/", 3)[2]
    if host not in cache:
        cache[host] = guard.egress_allowed(url, "HTTP_ALLOW_PRIVATE")
    return cache[host]


def _tool_browser(args: dict[str, Any]) -> Any:
    url = str(args.get("url", ""))
    if not available():
        return {"error": "browser tool unavailable: the optional 'playwright' package (and Chromium) is not installed"}
    if not url.startswith(("http://", "https://")) or not _allowed(url):
        return {"error": "blocked: url must be http(s) and must not resolve to an internal/private address"}
    from playwright.sync_api import sync_playwright  # lazy: optional dependency

    hosts: dict[str, bool] = {}
    blocked: list[str] = []

    def gate(route) -> None:
        u = route.request.url
        if _allowed(u, hosts):
            route.continue_()
        else:
            blocked.append(u[:200])
            route.abort()

    proxy = _EgressProxy()
    try:
        with sync_playwright() as p:
            browser = p.chromium.launch(
                headless=True,
                # <-loopback>: no implicit bypass, so every request goes through the checked proxy
                proxy={"server": proxy.url, "bypass": "<-loopback>"},
                # WebRTC must not open UDP paths around the proxy
                args=["--force-webrtc-ip-handling-policy=disable_non_proxied_udp"])
            try:
                ctx = browser.new_context(service_workers="block", accept_downloads=False)
                ctx.route("**/*", gate)
                if hasattr(ctx, "route_web_socket"):  # playwright >= 1.48
                    ctx.route_web_socket("**/*", lambda ws: ws.close())
                page = ctx.new_page()
                page.goto(url, timeout=30_000, wait_until="domcontentloaded")
                for s in (args.get("steps") or [])[:_MAX_STEPS]:
                    action, sel = s.get("action"), str(s.get("selector", ""))
                    if action == "click":
                        page.click(sel, timeout=10_000)
                    elif action == "fill":
                        page.fill(sel, str(s.get("text", "")), timeout=10_000)
                    elif action == "press":
                        page.press(sel or "body", str(s.get("key", "Enter")), timeout=10_000)
                    elif action == "wait":
                        page.wait_for_timeout(min(int(s.get("ms", 1000)), 10_000))
                    else:
                        return {"error": f"unknown step action {action!r} (use click | fill | press | wait)"}
                out = {"url": page.url, "title": page.title(), "text": page.inner_text("body")[:100_000]}
                if blocked:
                    out["blocked_requests"] = blocked[:20]
                return out
            finally:
                browser.close()
    except Exception as e:  # noqa: BLE001
        return {"error": str(e)[:500]}
    finally:
        proxy.stop()


SCHEMA = {"type": "function", "function": {
    "name": "browser",
    "description": "Open a page in a headless browser (runs JavaScript), optionally interact with it, and "
                   "return the visible text. Prefer web_fetch for static pages. Side-effecting when steps "
                   "click or submit.",
    "parameters": {"type": "object", "properties": {
        "url": {"type": "string"},
        "steps": {"type": "array", "description": "optional actions after load, run in order", "items": {
            "type": "object", "properties": {
                "action": {"type": "string", "enum": ["click", "fill", "press", "wait"]},
                "selector": {"type": "string", "description": "CSS selector (click/fill/press)"},
                "text": {"type": "string", "description": "fill: text to type"},
                "key": {"type": "string", "description": "press: key name, e.g. Enter"},
                "ms": {"type": "integer", "description": "wait: milliseconds (max 10000)"}},
            "required": ["action"]}}},
        "required": ["url"]}}}
