"""Permission engine: modes, rules (deny>allow>ask), risk, session-allow.
Run: py worker/tests/test_permission.py
"""

from __future__ import annotations

import os
import sys

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

from worker.permission import PermissionConfig, Rule, resolve  # noqa: E402

EMPTY: set[str] = set()


def test_auto_allows_all():
    p = PermissionConfig(mode="auto")
    assert resolve("calc", p, EMPTY) == "allow"
    assert resolve("mcp_x_deploy", p, EMPTY) == "allow"


def test_plan_denies_all():
    p = PermissionConfig(mode="plan")
    assert resolve("calc", p, EMPTY) == "deny"


def test_ask_uses_risk():
    p = PermissionConfig(mode="ask")
    assert resolve("calc", p, EMPTY) == "allow"          # read-only auto
    assert resolve("search_kb", p, EMPTY) == "allow"
    assert resolve("mcp_x_deploy", p, EMPTY) == "ask"    # side-effecting -> ask


def test_readonly_mode():
    p = PermissionConfig(mode="readonly")
    assert resolve("calc", p, EMPTY) == "allow"
    assert resolve("mcp_x_write", p, EMPTY) == "ask"


def test_rules_precedence():
    p = PermissionConfig(mode="ask", rules=[
        Rule("deny", "mcp_*_delete"),
        Rule("allow", "mcp_*"),
        Rule("ask", "*"),
    ])
    assert resolve("mcp_db_delete", p, EMPTY) == "deny"   # deny wins
    assert resolve("mcp_db_read", p, EMPTY) == "allow"    # allow before ask
    assert resolve("calc", p, EMPTY) == "ask"             # only matches ask:* rule


def test_deny_rule_wins_in_every_mode():
    rules = [Rule("deny", "send_email"), Rule("allow", "*")]
    for mode in ("auto", "ask", "readonly", "plan"):
        assert resolve("send_email", PermissionConfig(mode=mode, rules=rules), EMPTY) == "deny", mode
    # ...and over the session "don't ask again" allow-list
    assert resolve("send_email", PermissionConfig(mode="auto", rules=rules), {"send_email"}) == "deny"
    assert resolve("calc", PermissionConfig(mode="auto", rules=rules), EMPTY) == "allow"


def test_ask_star_gates_everything():
    p = PermissionConfig(mode="ask", rules=[Rule("ask", "*")])
    assert resolve("calc", p, EMPTY) == "ask"             # even read-only, rule forces ask
    assert resolve("calc", p, {"calc"}) == "allow"        # unless session-approved


if __name__ == "__main__":
    for fn in [v for k, v in sorted(globals().items()) if k.startswith("test_")]:
        fn()
        print("ok ", fn.__name__)
    print("\npassed")
