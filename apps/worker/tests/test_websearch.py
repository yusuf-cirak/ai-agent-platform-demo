"""Web search + page reading: real backends only (no invented hits), SSRF-guarded fetch,
results framed as untrusted. Uses local stub servers; no external calls."""

from __future__ import annotations

import os
import sys
import threading
from http.server import BaseHTTPRequestHandler, HTTPServer

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

from worker import guard, permission, tools  # noqa: E402


class _Stub(BaseHTTPRequestHandler):
    def log_message(self, *a):
        pass

    def do_GET(self):
        if self.path == "/redir":
            self.send_response(302)
            self.send_header("Location", "http://169.254.169.254/latest/meta-data")
            self.end_headers()
            return
        else:
            body, ctype = ("<html><head><title>Hi</title><script>evil()</script></head>"
                           "<body><p>Hello</p><p>World</p></body></html>"), "text/html; charset=utf-8"
        self.send_response(200)
        self.send_header("Content-Type", ctype)
        self.end_headers()
        self.wfile.write(body.encode())


def _serve():
    srv = HTTPServer(("127.0.0.1", 0), _Stub)
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    return srv, f"http://127.0.0.1:{srv.server_address[1]}"


def test_search_unavailable_is_an_error_not_fake_hits(monkeypatch):
    monkeypatch.setattr(tools, "_web_search", None)  # control plane reported no search backend
    out = tools._tool_search({"query": "x"})
    assert "error" in out and "hits" not in out


def test_search_goes_through_the_control_plane(monkeypatch):
    seen = []
    hit = {"title": "T1", "url": "https://example.com/a", "snippet": "snippet one"}
    monkeypatch.setattr(tools, "_web_search", lambda q, n: seen.append((q, n)) or [hit])
    assert tools._tool_search({"query": " q ", "max_results": 99}) == {"query": "q", "hits": [hit]}
    assert seen == [("q", 10)]                                    # trimmed, max_results clamped
    assert "error" in tools._tool_search({"query": "a" * 401})    # oversized query never leaves the pod
    assert "error" in tools._tool_search({"query": "  "}) and len(seen) == 1

    def boom(q, n):
        raise RuntimeError("UNAVAILABLE")
    monkeypatch.setattr(tools, "_web_search", boom)
    assert "error" in tools._tool_search({"query": "q"})


def test_no_search_credentials_in_the_worker():
    # the pod runs untrusted bash: the backend key / URL must never be read here
    root = os.path.join(os.path.dirname(os.path.dirname(os.path.abspath(__file__))), "worker")
    for name in os.listdir(root):
        if name.endswith(".py"):
            with open(os.path.join(root, name), encoding="utf-8") as f:
                src = f.read()
            assert 'environ.get("TAVILY' not in src and 'environ["TAVILY' not in src, name
            assert 'environ.get("SEARXNG' not in src and 'environ["SEARXNG' not in src, name


def test_web_fetch_blocks_private_and_redirect_to_private(monkeypatch):
    srv, base = _serve()
    monkeypatch.delenv("HTTP_ALLOW_PRIVATE", raising=False)
    assert "blocked" in tools._tool_web_fetch({"url": base + "/page"})["error"]  # loopback target
    assert "error" in tools._tool_web_fetch({"url": "file:///etc/passwd"})
    # first hop allowed, redirect hop to the metadata IP must still be refused
    monkeypatch.setattr(tools, "_egress_allowed", lambda u: "169.254" not in u)
    out = tools._tool_web_fetch({"url": base + "/redir"})
    srv.shutdown()
    assert "blocked" in out["error"], out


def test_web_fetch_extracts_text(monkeypatch):
    srv, base = _serve()
    monkeypatch.setenv("HTTP_ALLOW_PRIVATE", "1")
    out = tools._tool_web_fetch({"url": base + "/page"})
    srv.shutdown()
    assert out["title"] == "Hi" and out["text"] == "Hello\nWorld"


def test_web_tools_are_untrusted_and_web_fetch_is_gated():
    assert guard.is_untrusted("search") and guard.is_untrusted("web_fetch")
    assert permission.is_read_only("search")
    # web_fetch can exfiltrate through the URL -> gated exactly like http_request
    assert not permission.is_read_only("web_fetch")
    for mode in ("ask", "readonly"):
        perm = permission.PermissionConfig(mode=mode)
        assert permission.resolve("web_fetch", perm, set()) == permission.resolve("http_request", perm, set()) == "ask"
        assert not tools.parallel_safe("web_fetch", {"url": "https://example.com"}, perm, set())
    assert not tools.parallel_safe("web_fetch", {"url": "https://example.com"}, None, set())  # never batched


def test_generated_stubs_match_the_pinned_runtime():
    # gencode newer than the runtime pinned in requirements.txt fails at import inside the pod
    import re
    base = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
    req = open(os.path.join(base, "requirements.txt"), encoding="utf-8").read()
    pb2 = open(os.path.join(base, "worker", "pb", "runtime_pb2.py"), encoding="utf-8").read()
    stub = open(os.path.join(base, "worker", "pb", "runtime_pb2_grpc.py"), encoding="utf-8").read()
    ver = lambda s: tuple(int(x) for x in s.split("."))  # noqa: E731
    lo, hi = re.search(r"protobuf>=([\d.]+),<(\d+)", req).groups()
    gen = ver(re.search(r"Protobuf Python Version: ([\d.]+)", pb2).group(1))
    # protobuf refuses gencode newer than the runtime, so even the LOWEST allowed runtime must cover it
    assert gen <= (ver(lo) + (0, 0))[:3], f"gencode {gen} is newer than the protobuf>={lo} floor"
    assert gen[0] >= int(hi) - 2, f"gencode {gen} is too old for protobuf<{hi}"
    grpc_pin = re.search(r"grpcio==([\d.]+)", req).group(1)
    grpc_gen = re.search(r"GRPC_GENERATED_VERSION = '([\d.]+)'", stub).group(1)
    assert ver(grpc_gen) <= ver(grpc_pin), f"stubs need grpcio>={grpc_gen}, pinned {grpc_pin}"
