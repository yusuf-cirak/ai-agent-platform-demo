"""Browser tool: optional dependency, and the egress guard covers every request the page makes.
Uses a fake playwright module — no browser is launched."""

from __future__ import annotations

import os
import sys
import types

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

from worker import browser, guard, permission  # noqa: E402

PUBLIC = "https://example.com/"
SUBRESOURCES = ["https://cdn.example.com/a.js", "http://169.254.169.254/latest/meta-data",
                "http://10.0.0.5/admin", "file:///etc/passwd", "data:text/plain,hi"]


class _Route:
    def __init__(self, url, log):
        self.request = types.SimpleNamespace(url=url)
        self._log = log

    def continue_(self):
        self._log.append(("continue", self.request.url))

    def abort(self):
        self._log.append(("abort", self.request.url))


def _fake_playwright(log, ctx_kwargs):
    class Page:
        url = PUBLIC

        def __init__(self, ctx):
            self._ctx = ctx

        def goto(self, url, **kw):
            for u in [url] + SUBRESOURCES:  # the page load fans out into subrequests
                self._ctx.handler(_Route(u, log))

        def click(self, sel, **kw):
            log.append(("click", sel))

        def fill(self, sel, text, **kw):
            log.append(("fill", sel, text))

        def title(self):
            return "Example"

        def inner_text(self, sel):
            return "hello world"

    class Ctx:
        def route(self, pattern, handler):
            self.handler = handler

        def new_page(self):
            return Page(self)

    class Browser:
        def new_context(self, **kw):
            ctx_kwargs.update(kw)
            return Ctx()

        def close(self):
            log.append(("closed",))

    class PW:
        chromium = types.SimpleNamespace(launch=lambda **kw: Browser())

        def __enter__(self):
            return self

        def __exit__(self, *a):
            return False

    mod = types.ModuleType("playwright.sync_api")
    mod.sync_playwright = lambda: PW()
    return mod


def _install(monkeypatch, log, ctx_kwargs):
    monkeypatch.setattr(browser, "available", lambda: True)
    monkeypatch.setitem(sys.modules, "playwright", types.ModuleType("playwright"))
    monkeypatch.setitem(sys.modules, "playwright.sync_api", _fake_playwright(log, ctx_kwargs))
    monkeypatch.delenv("HTTP_ALLOW_PRIVATE", raising=False)
    # deterministic resolver: only the metadata / RFC1918 hosts are "internal"
    monkeypatch.setattr(guard, "egress_allowed", lambda u, env="": not ("169.254." in u or "//10." in u))


def test_not_installed_is_a_clear_error(monkeypatch):
    monkeypatch.setattr(browser, "available", lambda: False)
    assert "not installed" in browser._tool_browser({"url": PUBLIC})["error"]


def test_private_start_url_is_refused_before_launch(monkeypatch):
    log, kw = [], {}
    _install(monkeypatch, log, kw)
    for bad in ("http://10.0.0.5/", "http://169.254.169.254/", "file:///etc/passwd", "chrome://settings"):
        assert "blocked" in browser._tool_browser({"url": bad})["error"], bad
    assert log == []  # the browser was never started


def test_every_page_request_goes_through_the_egress_guard(monkeypatch):
    log, kw = [], {}
    _install(monkeypatch, log, kw)
    out = browser._tool_browser({"url": PUBLIC, "steps": [
        {"action": "fill", "selector": "#q", "text": "x"}, {"action": "click", "selector": "#go"}]})
    verdict = {u: v for v, u in [e for e in log if e[0] in ("continue", "abort")]}
    assert verdict == {PUBLIC: "continue", "https://cdn.example.com/a.js": "continue",
                       "http://169.254.169.254/latest/meta-data": "abort", "http://10.0.0.5/admin": "abort",
                       "file:///etc/passwd": "abort", "data:text/plain,hi": "continue"}
    assert out["title"] == "Example" and out["text"] == "hello world"
    assert len(out["blocked_requests"]) == 3
    assert ("fill", "#q", "x") in log and ("click", "#go") in log and log[-1] == ("closed",)
    assert kw == {"service_workers": "block", "accept_downloads": False}


def _serve_http():
    import threading
    from http.server import BaseHTTPRequestHandler, HTTPServer

    class H(BaseHTTPRequestHandler):
        def log_message(self, *a):
            pass

        def do_GET(self):
            body = f"hi {self.path} via={self.headers.get('Connection')}".encode()
            self.send_response(200)
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
    srv = HTTPServer(("127.0.0.1", 0), H)
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    return srv


def _via_proxy(proxy, request: bytes) -> bytes:
    import socket
    with socket.create_connection(("127.0.0.1", proxy.server_address[1]), 5) as s:
        s.sendall(request)
        s.settimeout(5)
        out, sent = b"", b""
        while chunk := s.recv(65536):
            out += chunk
            if out.startswith(b"HTTP/1.1 200 Connection established\r\n\r\n") and b"GET" not in sent:
                sent = b"GET /tunnel"
                s.sendall(b"GET /tunnel HTTP/1.1\r\nHost: x\r\nConnection: close\r\n\r\n")
        return out


def test_egress_proxy_checks_every_connection(monkeypatch):
    """The browser's proxy: internal targets get 403 (plain http AND CONNECT); allowed ones are
    relayed, with the connection opened by guard.connect_checked."""
    origin = _serve_http()
    port = origin.server_address[1]
    proxy = browser._EgressProxy()
    try:
        monkeypatch.delenv("HTTP_ALLOW_PRIVATE", raising=False)
        plain = f"GET http://127.0.0.1:{port}/p?q=1 HTTP/1.1\r\nHost: 127.0.0.1:{port}\r\nProxy-Connection: keep-alive\r\n\r\n".encode()
        tunnel = f"CONNECT 127.0.0.1:{port} HTTP/1.1\r\nHost: 127.0.0.1:{port}\r\n\r\n".encode()
        assert _via_proxy(proxy, plain).startswith(b"HTTP/1.1 403")
        assert _via_proxy(proxy, tunnel).startswith(b"HTTP/1.1 403")
        assert _via_proxy(proxy, b"GET file:///etc/passwd HTTP/1.1\r\n\r\n").startswith(b"HTTP/1.1 403")
        monkeypatch.setenv("HTTP_ALLOW_PRIVATE", "1")  # operator opt-in -> relayed
        out = _via_proxy(proxy, plain)
        assert b"200" in out.split(b"\r\n")[0] and b"hi /p?q=1 via=close" in out
        out = _via_proxy(proxy, tunnel)
        assert out.startswith(b"HTTP/1.1 200 Connection established") and b"hi /tunnel" in out
    finally:
        proxy.stop()
        origin.shutdown()
        origin.server_close()


def test_browser_is_launched_behind_the_egress_proxy(monkeypatch):
    log, kw = [], {}
    _install(monkeypatch, log, kw)
    launch = {}
    mod = sys.modules["playwright.sync_api"]
    pw = mod.sync_playwright()
    real = type(pw).chromium.launch
    type(pw).chromium.launch = lambda **k: launch.update(k) or real(**k)
    browser._tool_browser({"url": PUBLIC})
    assert launch["proxy"]["server"].startswith("http://127.0.0.1:") and launch["proxy"]["bypass"] == "<-loopback>"


def test_unknown_step_and_tool_class(monkeypatch):
    log, kw = [], {}
    _install(monkeypatch, log, kw)
    assert "unknown step action" in browser._tool_browser({"url": PUBLIC, "steps": [{"action": "eval"}]})["error"]
    assert not permission.is_read_only("browser")  # may click/submit -> gated in ask mode
