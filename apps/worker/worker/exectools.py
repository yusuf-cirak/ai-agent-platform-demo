"""Sandbox terminal: bash + file tools for agents that do real work (git, build,
edit). They run in the workspace inside the hardened pod, which IS the security
boundary -- so we keep these simple (no heavy arg-wrapping). They are side-effecting
(except read_file/ls) so the permission engine still gates them when human-in-the-loop.

Offered only when the agent binds them (not always-on).
"""

from __future__ import annotations

import json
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


# Warm-pool crash-resume. A pool worker gets its session over the Register RPC, i.e. only in
# memory: if the process crashed, the restarted container would ask for a NEW session and the
# old one would stay "running" forever. So the assignment is written to the pod's /tmp
# emptyDir (it survives a container restart, not a pod replacement) and a restarted worker
# takes the same session back and resumes it from the control plane's event log.
# shortcut: a deleted/evicted pod loses the file with the pod — that session is not resumed;
# covering it needs a control-plane sweep that relaunches orphaned running sessions as Jobs.
_ASSIGNMENT_ENV = ("SESSION_ID", "TASK", "AGENT_ID", "CHAT", "GATE", "LOOP_PROMPT", "WORKER_TOKEN",
                   "TRACEPARENT", "OUTCOME_RUBRIC", "OUTCOME_MAX_ITER", "MODEL_CRED")
MAX_POOL_RESUMES = 3  # like the Job's backoffLimit


def _assignment_file() -> str:
    return os.environ.get("ASSIGNMENT_FILE", "/tmp/assignment.json")


def save_assignment(attempts: int = 0) -> None:
    data = {"env": {k: os.environ[k] for k in _ASSIGNMENT_ENV if k in os.environ}, "attempts": attempts}
    fd = os.open(_assignment_file(), os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600)  # holds the session token
    with os.fdopen(fd, "w", encoding="utf-8") as f:
        json.dump(data, f)


def restore_assignment() -> int:
    """Take back the session this pod was running when it crashed. Returns the number of the
    resume attempt (1, 2, ...) or 0 when there is nothing to take back."""
    try:
        with open(_assignment_file(), encoding="utf-8") as f:
            data = json.load(f)
        env, attempts = data["env"], int(data["attempts"]) + 1
        if not env.get("SESSION_ID"):
            return 0
    except (OSError, ValueError, KeyError, TypeError):
        return 0
    os.environ.update(env)
    save_assignment(attempts)
    return attempts


def clear_assignment() -> None:
    try:
        os.remove(_assignment_file())
    except OSError:
        pass


def reset_scratch(keep_workspace: bool = False) -> None:
    """Warm-pool pods are reused: a container restart keeps the pod's emptyDirs, so the previous
    session's workspace + local event log would leak into the next session (maybe another
    tenant). Wipe both before taking an assignment. Only explicitly configured paths are
    touched (an unset WORKSPACE means the cwd in local dev — never wipe that)."""
    import shutil
    ws = os.environ.get("WORKSPACE")
    if ws and os.path.isdir(ws) and not keep_workspace:  # kept when the SAME session resumes here
        for name in os.listdir(ws):
            p = os.path.join(ws, name)
            if os.path.isdir(p) and not os.path.islink(p):
                shutil.rmtree(p, ignore_errors=True)
            else:
                try:
                    os.remove(p)
                except OSError:
                    pass
    db = os.environ.get("LOCAL_DB")
    if db:
        for p in (db, db + "-wal", db + "-shm"):
            try:
                os.remove(p)
            except OSError:
                pass


def spill(text: str, name: str) -> str | None:
    """Save a full tool output under WORKSPACE/.tool-outputs/ so the model can get a short
    excerpt now and read the rest on demand. Returns the workspace-relative path (None if the
    workspace isn't writable)."""
    rel = ".tool-outputs/" + re.sub(r"[^A-Za-z0-9_.-]", "_", name)[:80] + ".txt"
    try:
        materialize_file(rel, text)
        return rel
    except Exception:  # noqa: BLE001
        return None


_BASH_HEAD = 8000


def _bash(args: dict[str, Any]) -> Any:
    cmd = str(args.get("command", ""))
    try:
        p = subprocess.run(["bash", "-lc", cmd], cwd=WORKSPACE, capture_output=True,
                            text=True, timeout=_TIMEOUT)  # noqa: S603,S607
        out = p.stdout + (("\n" + p.stderr) if p.stderr else "")
        res: dict[str, Any] = {"exit_code": p.returncode, "output": out[:_BASH_HEAD]}
        if len(out) > _BASH_HEAD:  # keep the full output on disk instead of dropping the tail
            rid = str(args.get("_idempotency_key", "")).rsplit(":", 1)[-1] or "out"
            res.update(truncated=True, total_chars=len(out), output_file=spill(out, f"bash-{rid}"))
        return res
    except subprocess.TimeoutExpired:
        return {"error": f"timeout ({_TIMEOUT}s)"}
    except Exception as e:  # noqa: BLE001
        return {"error": str(e)}


def _read_file(args: dict[str, Any]) -> Any:
    try:
        off = max(0, int(args.get("offset") or 0))
        with open(_path(args["path"]), encoding="utf-8", errors="replace") as f:
            text = f.read()
        res = {"content": text[off:off + 20000]}
        if len(text) > off + 20000:
            res.update(truncated=True, next_offset=off + 20000, total_chars=len(text))
        return res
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
        "name": "read_file", "description": "Read a file from the workspace (20000 chars per call; pass offset to continue).",
        "parameters": {"type": "object", "properties": {
            "path": {"type": "string"}, "offset": {"type": "integer", "description": "start at this character"}},
            "required": ["path"]}}},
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
