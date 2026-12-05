"""Permission engine — Claude-Code-style tool gating.

A tool call resolves to allow | ask | deny based on:
  - the permission MODE (auto = no human, run free; ask = human-in-the-loop;
    readonly = auto-allow read-only tools, ask for the rest; plan = deny execution),
  - ordered RULES (glob on tool name; deny > allow > ask on match),
  - tool RISK (read-only tools auto-allow under ask/readonly),
  - the session allow-list ("approve & don't ask again").

Decision precedence: deny rule (always wins, in every mode and over the session
allow-list) → session-allow → auto/plan short-circuit → allow rule → ask rule →
mode+risk default.
"""

from __future__ import annotations

from dataclasses import dataclass, field
from fnmatch import fnmatch

# Built-in read-only tools. Connector tools (conn_*) are treated side-effecting by default.
READ_ONLY: set[str] = {"search", "calc", "search_kb"}


def is_read_only(tool: str) -> bool:
    return tool in READ_ONLY


@dataclass
class Rule:
    effect: str   # allow | deny | ask
    pattern: str  # glob on tool name, e.g. "calc", "conn_*", "*"


@dataclass
class PermissionConfig:
    mode: str = "auto"                       # auto | ask | readonly | plan
    rules: list[Rule] = field(default_factory=list)

    @classmethod
    def from_dict(cls, d: dict | None) -> "PermissionConfig":
        d = d or {}
        rules = [Rule(r.get("effect", "ask"), r.get("pattern", "*")) for r in d.get("rules", [])]
        return cls(mode=d.get("mode", "auto"), rules=rules)


def resolve(tool: str, perm: PermissionConfig, session_allow: set[str]) -> str:
    """Return 'allow' | 'ask' | 'deny' for this tool."""
    matched = [r.effect for r in perm.rules if fnmatch(tool, r.pattern)]
    if "deny" in matched:  # a deny rule is absolute: no mode or prior approval overrides it
        return "deny"
    if tool in session_allow:
        return "allow"
    if perm.mode == "auto":
        return "allow"
    if perm.mode == "plan":
        return "deny"
    if "allow" in matched:
        return "allow"
    if "ask" in matched:
        return "ask"

    # no rule matched -> default by mode + risk (ask and readonly both auto-allow read-only)
    if perm.mode in ("ask", "readonly"):
        return "allow" if is_read_only(tool) else "ask"
    return "allow"
