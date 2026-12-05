"""SSRF guard: http_request must reject internal/private targets.
Run: py worker/tests/test_egress.py
"""

import os
import sys

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

from worker import tools  # noqa: E402


def test_blocks_internal():
    os.environ.pop("HTTP_ALLOW_PRIVATE", None)
    assert not tools._egress_allowed("http://169.254.169.254/latest/meta-data/")  # cloud metadata
    assert not tools._egress_allowed("http://127.0.0.1:8080/")                     # loopback
    assert not tools._egress_allowed("http://localhost/")                          # loopback by name
    assert not tools._egress_allowed("http://10.0.0.5/")                           # RFC1918
    assert not tools._egress_allowed("http://192.168.1.1/")                        # RFC1918
    assert not tools._egress_allowed("http://100.64.0.1/")                         # CGNAT
    assert not tools._egress_allowed("")                                            # empty host


def test_opt_in_allows_private():
    os.environ["HTTP_ALLOW_PRIVATE"] = "1"
    try:
        assert tools._egress_allowed("http://localhost/")
    finally:
        os.environ.pop("HTTP_ALLOW_PRIVATE", None)


def test_http_request_rejects_internal():
    os.environ.pop("HTTP_ALLOW_PRIVATE", None)
    out = tools._tool_http_request({"url": "http://169.254.169.254/"})
    assert "error" in out and "blocked" in out["error"], out


def test_connect_goes_to_the_checked_ip_not_the_name(monkeypatch):
    """DNS rebinding: the name is resolved ONCE; the socket is opened to that checked address."""
    import socket

    from worker import guard
    os.environ.pop("HTTP_ALLOW_PRIVATE", None)
    answers = [[(socket.AF_INET, socket.SOCK_STREAM, 6, "", ("93.184.216.34", 0))],   # the check
               [(socket.AF_INET, socket.SOCK_STREAM, 6, "", ("127.0.0.1", 0))]]       # a rebound 2nd lookup
    lookups, dialed = [], []
    monkeypatch.setattr(guard.socket, "getaddrinfo", lambda h, *a, **k: lookups.append(h) or answers[len(lookups) - 1])
    monkeypatch.setattr(guard.socket, "create_connection", lambda addr, timeout=None: dialed.append(addr) or "sock")
    assert guard.connect_checked("rebind.test", 443, 5) == "sock"
    assert lookups == ["rebind.test"] and dialed == [("93.184.216.34", 443)]
    # the next connection resolves again -> now internal -> refused, nothing dialed
    try:
        guard.connect_checked("rebind.test", 443, 5)
        assert False, "expected block"
    except OSError as e:
        assert "blocked" in str(e)
    assert dialed == [("93.184.216.34", 443)]


def test_mixed_and_mapped_addresses_are_refused(monkeypatch):
    import socket

    from worker import guard
    os.environ.pop("HTTP_ALLOW_PRIVATE", None)
    for addrs in (["93.184.216.34", "10.0.0.5"], ["::ffff:169.254.169.254"], ["::1"]):
        monkeypatch.setattr(guard.socket, "getaddrinfo", lambda h, *a, _x=addrs, **k: [
            (socket.AF_INET, socket.SOCK_STREAM, 6, "", (ip, 0)) for ip in _x])
        assert guard._public_ips("x.test") == [], addrs


def test_web_fetch_and_http_request_connect_through_the_guard(monkeypatch):
    """Both tools must open their sockets via connect_checked (incl. https, with the hostname
    kept for TLS) — a plain urllib opener would re-resolve the name unchecked."""
    from worker import guard
    monkeypatch.setattr(guard, "egress_allowed", lambda *a, **k: True)  # pass the early URL check
    dialed = []

    def refuse(host, port, timeout=None, allow_env=""):
        dialed.append((host, port))
        raise OSError("blocked: test")
    monkeypatch.setattr(guard, "connect_checked", refuse)
    assert "blocked" in tools._tool_web_fetch({"url": "https://a.test/x"})["error"]
    assert "blocked" in tools._tool_http_request({"url": "http://b.test:8080/y"})["error"]
    assert dialed == [("a.test", 443), ("b.test", 8080)]
    # app connectors and remote MCP servers use the same pinned connections
    from worker import connectors, remote
    assert "blocked" in connectors._default_http({"url": "https://c.test/z", "method": "GET"})["error"]
    try:
        remote._opener.open("http://d.test/mcp", timeout=1)
        assert False, "expected block"
    except OSError as e:
        assert "blocked" in str(e)
    assert dialed[2:] == [("c.test", 443), ("d.test", 80)]


def test_app_connector_requests_do_not_follow_redirects(monkeypatch):
    """A connector API answering 302 -> internal host must not be followed."""
    import threading
    from http.server import BaseHTTPRequestHandler, HTTPServer

    from worker import connectors
    hits = []

    class H(BaseHTTPRequestHandler):
        def log_message(self, *a):
            pass

        def do_GET(self):
            hits.append(self.path)
            self.send_response(302)
            self.send_header("Location", f"http://127.0.0.1:{srv.server_port}/internal")
            self.send_header("Content-Length", "0")
            self.end_headers()
    srv = HTTPServer(("127.0.0.1", 0), H)
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    monkeypatch.setenv("HTTP_ALLOW_PRIVATE", "1")  # reach the local stub; redirects stay refused
    try:
        out = connectors._default_http({"url": f"http://127.0.0.1:{srv.server_port}/api", "method": "GET"})
    finally:
        srv.shutdown()
        srv.server_close()
    assert out["status"] == 302 and hits == ["/api"]


def test_pinned_https_verifies_the_certificate_against_the_hostname(monkeypatch):
    from worker import guard
    seen = {}

    class Ctx:
        def wrap_socket(self, sock, server_hostname=None):
            seen["sni"] = server_hostname
            return sock
    monkeypatch.setattr(guard, "connect_checked", lambda h, p, t=None, e="": "raw")
    conn = guard._PinnedHTTPSConnection("secure.test", 443, context=Ctx())
    conn.connect()
    assert seen == {"sni": "secure.test"} and conn.sock == "raw"
    import ssl
    default = guard._PinnedHTTPSConnection("secure.test")._context  # what urllib uses
    assert default.check_hostname and default.verify_mode == ssl.CERT_REQUIRED


def test_mcp_egress_guard():
    from worker import guard
    from worker.remote import RemoteConnector
    os.environ.pop("CONNECTOR_ALLOW_PRIVATE", None)
    assert not guard.egress_allowed("http://127.0.0.1:9000/mcp", "CONNECTOR_ALLOW_PRIVATE")
    # a stored MCP URL pointing at loopback is refused before any request goes out
    try:
        RemoteConnector("evil", "http://127.0.0.1:9000/mcp").list_tools()
        assert False, "expected MCP egress block"
    except RuntimeError as e:
        assert "blocked" in str(e), e
    os.environ["CONNECTOR_ALLOW_PRIVATE"] = "1"
    try:
        assert guard.egress_allowed("http://127.0.0.1:9000/mcp", "CONNECTOR_ALLOW_PRIVATE")
    finally:
        os.environ.pop("CONNECTOR_ALLOW_PRIVATE", None)


if __name__ == "__main__":
    test_blocks_internal()
    test_opt_in_allows_private()
    test_http_request_rejects_internal()
    test_mcp_egress_guard()  # the monkeypatch-based tests above run under pytest
    print("ok  egress\n\npassed")
