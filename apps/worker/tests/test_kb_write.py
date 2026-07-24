import os, sys
sys.path.insert(0, os.path.join(os.path.dirname(__file__), ".."))
from worker import tools, permission


def test_kb_write_dispatch_and_gating():
    seen = {}

    def stub(path, content):
        seen["path"], seen["content"] = path, content
        return {"kb_id": "kb-1", "chunks": 3}

    tools.set_kb_write(stub)

    # happy path -> forwards to the injected fn, echoes kb_id/chunks
    r = tools._tool_kb_write({"path": "notes/x.md", "content": "# hi"})
    assert r["ok"] and r["path"] == "notes/x.md" and r["kb_id"] == "kb-1" and r["chunks"] == 3
    assert seen == {"path": "notes/x.md", "content": "# hi"}

    # missing path -> refused, not forwarded
    assert tools._tool_kb_write({"content": "x"})["ok"] is False

    # not wired -> graceful
    tools.set_kb_write(None)
    assert tools._tool_kb_write({"path": "a.md", "content": "x"})["ok"] is False

    # SECURITY: kb_write is side-effecting -> must be gated (NOT in READ_ONLY auto-allow set)
    assert "kb_write" not in permission.READ_ONLY
    assert "kb_write" in tools.REGISTRY and "kb_write" in tools.SCHEMAS


def test_kb_write_gating_by_mode():
    """AI-KB writes proceed automatically OR require approval, driven by permission mode/rules."""
    P = permission.PermissionConfig
    R = permission.Rule
    empty: set[str] = set()

    # auto -> automatic (no human)
    assert permission.resolve("kb_write", P(mode="auto"), empty) == "allow"
    # ask / readonly -> human approves (side-effecting, not read-only)
    assert permission.resolve("kb_write", P(mode="ask"), empty) == "ask"
    assert permission.resolve("kb_write", P(mode="readonly"), empty) == "ask"
    # explicit allow rule -> automatic even under ask
    assert permission.resolve("kb_write", P(mode="ask", rules=[R("allow", "kb_write")]), empty) == "allow"
    # explicit deny rule (under a human-gated mode) -> blocked. NOTE: auto mode short-circuits
    # before rules, so denies only bite under ask/readonly/plan — auto means "run free".
    assert permission.resolve("kb_write", P(mode="ask", rules=[R("deny", "kb_write")]), empty) == "deny"
    # once approved-always, subsequent writes auto-run
    assert permission.resolve("kb_write", P(mode="ask"), {"kb_write"}) == "allow"


if __name__ == "__main__":
    test_kb_write_dispatch_and_gating()
    test_kb_write_gating_by_mode()
    print("ok")
