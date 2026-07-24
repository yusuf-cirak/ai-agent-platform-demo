"""Sandbox terminal: bash + file tools for agents that do real work (git, build,
edit). They run in the workspace inside the hardened pod, which IS the security
boundary -- so we keep these simple (no heavy arg-wrapping). They are side-effecting
(except read_file/ls) so the permission engine still gates them when human-in-the-loop.

Offered only when the agent binds them (not always-on).
"""

from __future__ import annotations

import os
import subprocess
from typing import Any

import re

WORKSPACE = os.environ.get("WORKSPACE") or os.getcwd()
_TIMEOUT = float(os.environ.get("EXEC_TIMEOUT", "120"))

# Env-var NAME allowlist — blocks loader/interpreter hijack vars (LD_*, PATH, BASH_ENV,
# GIT_SSH_COMMAND…). Used to filter stdio-connector child env (remote.py).
_ENV_NAME = re.compile(r"^[A-Za-z_][A-Za-z0-9_]*$")
_ENV_DENY = {
    "PATH", "IFS", "ENV", "BASH_ENV", "SHELLOPTS", "BASHOPTS", "PS4", "PROMPT_COMMAND",
    "PYTHONSTARTUP", "PYTHONPATH", "PYTHONHOME", "NODE_OPTIONS", "PERL5OPT", "RUBYOPT",
    "GIT_SSH_COMMAND", "GCONV_PATH", "HOSTALIASES", "LOCALDOMAIN", "RES_OPTIONS", "NLSPATH",
    "TERMINFO", "TERMINFO_DIRS", "LD_PRELOAD", "LD_LIBRARY_PATH",
}


def env_name_ok(name: str) -> bool:
    n = str(name)
    return bool(_ENV_NAME.match(n)) and n not in _ENV_DENY and not n.startswith(("LD_", "DYLD_"))


def _path(rel: str) -> str:
    # Contain every file-tool path inside WORKSPACE. Without this, `../../etc/passwd` or an
    # absolute path escapes the sandbox dir (os.path.join drops the base on an absolute arg).
    # realpath also resolves symlinks, so a symlink planted in the workspace can't point out.
    base = os.path.realpath(WORKSPACE)
    p = os.path.realpath(os.path.join(base, rel))
    if p != base and not p.startswith(base + os.sep):
        raise ValueError(f"path escapes workspace: {rel!r}")
    return p


def materialize_file(rel: str, content: str) -> str:
    """Write a starter file (e.g. a bound skill's file) into the sandbox workspace,
    contained by _path (traversal/absolute rejected). Returns the absolute path."""
    p = _path(rel)
    os.makedirs(os.path.dirname(p) or ".", exist_ok=True)
    with open(p, "w", encoding="utf-8") as f:
        f.write(content)
    return p


def _bash(args: dict[str, Any]) -> Any:
    cmd = str(args.get("command", ""))
    try:
        p = subprocess.run(["bash", "-lc", cmd], cwd=WORKSPACE, capture_output=True,
                            text=True, timeout=_TIMEOUT)  # noqa: S603,S607
        out = p.stdout + (("\n" + p.stderr) if p.stderr else "")
        return {"exit_code": p.returncode, "output": out[:8000]}
    except subprocess.TimeoutExpired:
        return {"error": f"timeout ({_TIMEOUT}s)"}
    except Exception as e:  # noqa: BLE001
        return {"error": str(e)}


def _read_file(args: dict[str, Any]) -> Any:
    try:
        with open(_path(args["path"]), encoding="utf-8", errors="replace") as f:
            return {"content": f.read()[:20000]}
    except Exception as e:  # noqa: BLE001
        return {"error": str(e)}


def _write_file(args: dict[str, Any]) -> Any:
    try:
        p = _path(args["path"])
        os.makedirs(os.path.dirname(p) or ".", exist_ok=True)
        with open(p, "w", encoding="utf-8") as f:
            f.write(str(args.get("content", "")))
        return {"ok": True, "path": args["path"]}
    except Exception as e:  # noqa: BLE001
        return {"error": str(e)}


def _edit_file(args: dict[str, Any]) -> Any:
    try:
        p = _path(args["path"])
        with open(p, encoding="utf-8") as f:
            s = f.read()
        old, new = args.get("old", ""), args.get("new", "")
        if old not in s:
            return {"ok": False, "error": "old string not found"}
        with open(p, "w", encoding="utf-8") as f:
            f.write(s.replace(old, new, 1))
        return {"ok": True}
    except Exception as e:  # noqa: BLE001
        return {"error": str(e)}


TOOLS = {"bash": _bash, "read_file": _read_file, "write_file": _write_file, "edit_file": _edit_file}
READ_ONLY = {"read_file"}

SCHEMAS = {
    "bash": {"type": "function", "function": {
        "name": "bash", "description": "Run a shell command in the workspace and return its output.",
        "parameters": {"type": "object", "properties": {"command": {"type": "string"}}, "required": ["command"]}}},
    "read_file": {"type": "function", "function": {
        "name": "read_file", "description": "Read a file from the workspace.",
        "parameters": {"type": "object", "properties": {"path": {"type": "string"}}, "required": ["path"]}}},
    "write_file": {"type": "function", "function": {
        "name": "write_file", "description": "Write (create/overwrite) a file in the workspace.",
        "parameters": {"type": "object", "properties": {
            "path": {"type": "string"}, "content": {"type": "string"}}, "required": ["path", "content"]}}},
    "edit_file": {"type": "function", "function": {
        "name": "edit_file", "description": "Replace the first occurrence of `old` with `new` in a workspace file.",
        "parameters": {"type": "object", "properties": {
            "path": {"type": "string"}, "old": {"type": "string"}, "new": {"type": "string"}},
            "required": ["path", "old", "new"]}}},
}
