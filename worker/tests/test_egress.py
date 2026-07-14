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
    test_mcp_egress_guard()
    print("ok  egress\n\npassed")
