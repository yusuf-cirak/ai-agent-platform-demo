"""Tool dispatch + approval-gate seam.

This is THE interception point: every tool call emits ToolRequested before and
ToolExecuted after, and (when the gate is on) blocks for a human approve/reject
command. Network-level capture can't see local tool edits — this seam can.
"""

from __future__ import annotations

import ast
import itertools
import json
import operator
import os
import time
import urllib.error
import urllib.request
from typing import Any, Callable

from . import guard, otel, permission
from .control import Command, CommandType, ControlChannel, CancelledError
from .events import Emitter, EventType

ToolFn = Callable[[dict[str, Any]], Any]


def _tool_search(args: dict[str, Any]) -> Any:
    return {"query": args.get("query"), "hits": [f"result for {args.get('query')!r}"]}


_BINOPS = {ast.Add: operator.add, ast.Sub: operator.sub, ast.Mult: operator.mul, ast.Div: operator.truediv}


def _safe_arith(node: ast.AST) -> float:
    """Evaluate +,-,*,/ over numbers only. No eval(), no ** (DoS), no names/calls."""
    if isinstance(node, ast.Expression):
        return _safe_arith(node.body)
    if isinstance(node, ast.Constant) and isinstance(node.value, (int, float)):
        return node.value
    if isinstance(node, ast.UnaryOp) and isinstance(node.op, (ast.UAdd, ast.USub)):
        v = _safe_arith(node.operand)
        return v if isinstance(node.op, ast.UAdd) else -v
    if isinstance(node, ast.BinOp) and type(node.op) in _BINOPS:
        return _BINOPS[type(node.op)](_safe_arith(node.left), _safe_arith(node.right))
    raise ValueError("unsupported expression")


def _tool_calc(args: dict[str, Any]) -> Any:
    expr = str(args.get("expr", ""))
    return {"expr": expr, "value": _safe_arith(ast.parse(expr, mode="eval"))}


# RAG retrieval goes through the control plane (worker has no DB) over the SAME
# gRPC channel. __main__ injects a search function bound to the agent's kb_ids.
_kb_search: Callable[[str, int], list[dict]] | None = None


def set_kb_search(fn: Callable[[str, int], list[dict]] | None) -> None:
    global _kb_search
    _kb_search = fn


def _tool_search_kb(args: dict[str, Any]) -> Any:
    if _kb_search is None:
        return {"hits": [], "note": "no knowledge base bound"}
    return {"hits": _kb_search(args.get("query", ""), int(args.get("k", 4)))}


# Knowledge wiki navigation: browse the file tree + read markdown files (agentic RAG).
_kb_list: Callable[[], list[dict]] | None = None
_kb_read: Callable[[str], str] | None = None


def set_kb_browse(list_fn, read_fn) -> None:
    global _kb_list, _kb_read
    _kb_list, _kb_read = list_fn, read_fn


def _tool_kb_list(args: dict[str, Any]) -> Any:
    return {"files": _kb_list()} if _kb_list else {"files": [], "note": "no knowledge base bound"}


def _tool_kb_read(args: dict[str, Any]) -> Any:
    if _kb_read is None:
        return {"content": "", "note": "no knowledge base bound"}
    p = args.get("path", "")
    return {"path": p, "content": _kb_read(p)}


def _tool_kb_index(args: dict[str, Any]) -> Any:
    return {"content": _kb_read("index.md")} if _kb_read else {"content": "", "note": "no knowledge base bound"}


# kb_write saves a markdown note into the agent's OWN AI-managed KB (created on first write,
# CP-side). Injected by __main__ bound to the agent id + gRPC session. Side-effecting.
_kb_write: Callable[[str, str], dict] | None = None


def set_kb_write(fn: Callable[[str, str], dict] | None) -> None:
    global _kb_write
    _kb_write = fn


def _tool_kb_write(args: dict[str, Any]) -> Any:
    if _kb_write is None:
        return {"ok": False, "note": "knowledge write not available"}
    path = str(args.get("path", "")).strip()
    if not path:
        return {"ok": False, "error": "path required (e.g. notes/finding.md)"}
    r = _kb_write(path, str(args.get("content", "")))
    return {"ok": True, "path": path, **r}


# update_task closes the agent's own work_task (outcome). Wired to the gRPC session.
_task_updater: Callable[[str, str], bool] | None = None


def set_task_updater(fn: Callable[[str, str], bool] | None) -> None:
    global _task_updater
    _task_updater = fn


def _tool_update_task(args: dict[str, Any]) -> Any:
    if _task_updater is None:
        return {"ok": False, "note": "no task bound to this session"}
    return {"ok": _task_updater(args.get("status", "completed"), args.get("result", ""))}


def _egress_allowed(url: str) -> bool:
    """SSRF guard for http_request (HTTP_ALLOW_PRIVATE opt-in). Shared impl in guard.py."""
    return guard.egress_allowed(url, "HTTP_ALLOW_PRIVATE")


class _NoRedirect(urllib.request.HTTPRedirectHandler):
    # Don't follow redirects: a 3xx Location could point at an internal host (SSRF bypass).
    def redirect_request(self, *a, **k):  # noqa: D102
        return None


def _tool_http_request(args: dict) -> dict:
    """Call an external HTTP endpoint (poll an API, post to a webhook). Side-effecting."""
    method = str(args.get("method", "GET")).upper()
    url = str(args.get("url", ""))
    if not url.startswith(("http://", "https://")):
        return {"error": "url must be http(s)"}
    if not _egress_allowed(url):
        return {"error": "blocked: target resolves to an internal/private address (set HTTP_ALLOW_PRIVATE=1 to permit)"}
    raw = args.get("body")
    data = None
    if raw is not None:
        data = raw.encode() if isinstance(raw, str) else json.dumps(raw).encode()
    req = urllib.request.Request(url, data=data, method=method)
    for k, v in (args.get("headers") or {}).items():
        req.add_header(str(k), str(v))
    opener = urllib.request.build_opener(_NoRedirect())
    try:
        with opener.open(req, timeout=20) as resp:  # noqa: S310 (egress guarded above + redirects blocked)
            return {"status": resp.status, "body": resp.read(65536).decode("utf-8", "replace")}
    except urllib.error.HTTPError as e:
        return {"status": e.code, "body": e.read(8192).decode("utf-8", "replace")}
    except Exception as e:  # noqa: BLE001
        return {"error": str(e)}


def _tool_send_email(args: dict) -> dict:
    """Send an email (an agent's outbound action). PII is redacted on egress. Side-effecting."""
    import smtplib
    from email.message import EmailMessage

    host = os.environ.get("SMTP_HOST")
    if not host:
        return {"ok": False, "note": "email disabled (no SMTP_HOST)"}
    msg = EmailMessage()
    msg["From"] = os.environ.get("SMTP_FROM", "agent@aaop.local")
    msg["To"] = str(args.get("to", ""))
    msg["Subject"] = str(args.get("subject", ""))
    msg.set_content(guard.redact(str(args.get("body", ""))))
    try:
        with smtplib.SMTP(host, int(os.environ.get("SMTP_PORT", "25")), timeout=20) as s:
            if os.environ.get("SMTP_USER"):
                s.starttls()
                s.login(os.environ["SMTP_USER"], os.environ.get("SMTP_PASS", ""))
            s.send_message(msg)
        return {"ok": True, "to": msg["To"]}
    except Exception as e:  # noqa: BLE001
        return {"ok": False, "error": str(e)}


REGISTRY: dict[str, ToolFn] = {"search": _tool_search, "calc": _tool_calc,
                               "search_kb": _tool_search_kb, "update_task": _tool_update_task,
                               "kb_list": _tool_kb_list, "kb_read": _tool_kb_read, "kb_index": _tool_kb_index,
                               "kb_write": _tool_kb_write,
                               "http_request": _tool_http_request, "send_email": _tool_send_email}

# OpenAI function-calling schemas, exposed to the LLM per the agent's bound tools.
SCHEMAS: dict[str, dict] = {
    "search": {"type": "function", "function": {
        "name": "search", "description": "Search notes/web for a query.",
        "parameters": {"type": "object", "properties": {"query": {"type": "string"}}, "required": ["query"]}}},
    "calc": {"type": "function", "function": {
        "name": "calc", "description": "Evaluate a basic arithmetic expression (+,-,*,/).",
        "parameters": {"type": "object", "properties": {"expr": {"type": "string"}}, "required": ["expr"]}}},
    "search_kb": {"type": "function", "function": {
        "name": "search_kb", "description": "Search the agent's knowledge base for relevant passages.",
        "parameters": {"type": "object", "properties": {
            "query": {"type": "string"}, "k": {"type": "integer", "description": "max results"}},
            "required": ["query"]}}},
    "http_request": {"type": "function", "function": {
        "name": "http_request",
        "description": "Call an external HTTP endpoint (poll an API/logs, post to a webhook). Side-effecting.",
        "parameters": {"type": "object", "properties": {
            "method": {"type": "string", "enum": ["GET", "POST", "PUT", "DELETE"]},
            "url": {"type": "string"},
            "headers": {"type": "object"},
            "body": {"type": "string"}},
            "required": ["url"]}}},
    "send_email": {"type": "function", "function": {
        "name": "send_email",
        "description": "Send an email (an outbound action — e.g. alert or report). Side-effecting.",
        "parameters": {"type": "object", "properties": {
            "to": {"type": "string"}, "subject": {"type": "string"}, "body": {"type": "string"}},
            "required": ["to", "subject", "body"]}}},
    "update_task": {"type": "function", "function": {
        "name": "update_task",
        "description": "Record the outcome of your task: set its status and a result summary.",
        "parameters": {"type": "object", "properties": {
            "status": {"type": "string", "enum": ["completed", "failed"]},
            "result": {"type": "string"}},
            "required": ["status", "result"]}}},
    "ask_user": {"type": "function", "function": {
        "name": "ask_user",
        "description": "Ask the human a question with choices and wait for their selection. Use when you need a decision or clarification.",
        "parameters": {"type": "object", "properties": {
            "question": {"type": "string"},
            "options": {"type": "array", "items": {"type": "string"}},
            "multi": {"type": "boolean", "description": "allow multiple selections"},
            "allow_comment": {"type": "boolean", "description": "let the human add a free-text note with their selection"}},
            "required": ["question", "options"]}}},
}


_TYPES = {"string": str, "number": (int, float), "integer": int,
          "boolean": bool, "array": list, "object": dict}


def validate_args(tool: str, args: dict[str, Any]) -> str | None:
    """Validate the model's tool args against the tool's JSON schema. Returns an error
    string (required-missing / wrong-type) or None when valid. Makes the gate reliable
    regardless of which model produced the call (the model self-repairs on the error)."""
    sch = SCHEMAS.get(tool)
    if not sch:
        return None  # unknown tool -> dispatch handles it
    params = sch["function"].get("parameters", {})
    props, required = params.get("properties", {}), params.get("required", [])
    missing = [r for r in required if r not in args or args[r] in (None, "")]
    if missing:
        return f"missing required field(s): {', '.join(missing)}"
    for k, v in args.items():
        spec = props.get(k)
        if not spec:
            continue
        py = _TYPES.get(spec.get("type"))
        if py and not isinstance(v, py):
            return f"field '{k}' must be {spec.get('type')}, got {type(v).__name__}"
    return None


# Sandbox terminal tools (bash + file ops). Read-only ones auto-allow under ask mode.
from . import exectools  # noqa: E402
REGISTRY.update(exectools.TOOLS)
SCHEMAS.update(exectools.SCHEMAS)
permission.READ_ONLY.update(exectools.READ_ONLY)
permission.READ_ONLY.update({"kb_list", "kb_read", "kb_index"})  # wiki navigation is read-only

SCHEMAS.update({
    "kb_list": {"type": "function", "function": {
        "name": "kb_list", "description": "List the files (paths) in the knowledge wiki.",
        "parameters": {"type": "object", "properties": {}}}},
    "kb_read": {"type": "function", "function": {
        "name": "kb_read", "description": "Read a markdown file from the knowledge wiki by its path. Follow [[wikilinks]] / [text](path.md) links by reading those paths.",
        "parameters": {"type": "object", "properties": {"path": {"type": "string"}}, "required": ["path"]}}},
    "kb_index": {"type": "function", "function": {
        "name": "kb_index", "description": "Read the knowledge wiki's index.md (the map / table of contents). Start here.",
        "parameters": {"type": "object", "properties": {}}}},
    "kb_write": {"type": "function", "function": {
        "name": "kb_write",
        "description": "Save a markdown note into your own knowledge base so you remember it across sessions. Side-effecting.",
        "parameters": {"type": "object", "properties": {
            "path": {"type": "string", "description": "file path, e.g. notes/finding.md"},
            "content": {"type": "string", "description": "markdown content"}},
            "required": ["path", "content"]}}},
})


def schemas_for(names: list[str]) -> list[dict]:
    return [SCHEMAS[n] for n in names if n in SCHEMAS]


def register_connector_tool(key: str, client, remote_name: str, input_schema: dict, description: str) -> None:
    """Expose a remote MCP tool as a local agent tool. Routed through the normal
    gated dispatch, so approval + audit + events apply to MCP calls too."""
    REGISTRY[key] = lambda args: client.call_tool(remote_name, args)
    params = input_schema if input_schema else {"type": "object", "properties": {}}
    SCHEMAS[key] = {"type": "function", "function": {
        "name": key, "description": description or f"MCP tool {remote_name}", "parameters": params}}

_ids = itertools.count(1)


class ToolRejected(Exception):
    pass


def dispatch(
    emitter: Emitter,
    control: ControlChannel,
    tool: str,
    args: dict[str, Any],
    *,
    gate: bool = False,
    perm: "permission.PermissionConfig | None" = None,
    poll_interval: float = 0.05,
    session_allow: set[str] | None = None,
    idem_key: str | None = None,
) -> Any:
    # session_allow is the per-session "approve & don't ask again" set, owned by the
    # caller (run/_run_agentic). Per-session by construction -> no cross-session leak.
    if session_allow is None:
        session_allow = set()
    if perm is None:  # back-compat: gate=True means "ask for everything"
        perm = (permission.PermissionConfig(mode="ask", rules=[permission.Rule("ask", "*")])
                if gate else permission.PermissionConfig(mode="auto"))

    request_id = next(_ids)

    # Validate the model's args against the tool schema first. On malformed args, don't
    # execute or prompt the human — return a structured error so the model self-repairs.
    verr = validate_args(tool, args)
    if verr:
        emitter.emit(EventType.TOOL_REQUESTED,
                     {"request_id": request_id, "tool": tool, "args": args, "gated": False, "invalid": True})
        result = {"error": "invalid_arguments", "detail": verr,
                  "expected": SCHEMAS.get(tool, {}).get("function", {}).get("parameters", {})}
        emitter.emit(EventType.TOOL_EXECUTED, {"request_id": request_id, "tool": tool, "result": result})
        return result

    if tool == "ask_user":  # human-interaction primitive, not permission-gated
        emitter.emit(EventType.TOOL_REQUESTED,
                     {"request_id": request_id, "tool": tool, "args": args, "ask_user": True, "gated": True})
        result = _await_answer(emitter, control, request_id, args, poll_interval)
        emitter.emit(EventType.TOOL_EXECUTED, {"request_id": request_id, "tool": tool, "result": result})
        return result

    decision = permission.resolve(tool, perm, session_allow)
    emitter.emit(EventType.TOOL_REQUESTED,
                 {"request_id": request_id, "tool": tool, "args": args,
                  "gated": decision == "ask", "decision": decision, "read_only": permission.is_read_only(tool)})

    if decision == "deny":
        emitter.emit(EventType.TOOL_EXECUTED, {"request_id": request_id, "tool": tool, "error": "denied by policy"})
        raise ToolRejected(f"'{tool}' denied by permission policy")
    if decision == "ask":
        _await_decision(emitter, control, request_id, tool, poll_interval, session_allow)

    fn = REGISTRY.get(tool)
    if fn is None:
        emitter.emit(EventType.TOOL_EXECUTED, {"request_id": request_id, "tool": tool, "error": "unknown tool"})
        raise KeyError(f"unknown tool: {tool}")

    # Deterministic idempotency key: a re-run after a crash carries the same key so
    # side-effecting tools / MCP servers can dedupe (at-least-once delivery).
    call_args = {**args, "_idempotency_key": idem_key or f"{emitter.session_id}:{request_id}"}
    with otel.span(f"tool.{tool}", **{"tool.name": tool, "tool.request_id": request_id, "tool.gated": gate}):
        result = fn(call_args)
    emitter.emit(EventType.TOOL_EXECUTED, {"request_id": request_id, "tool": tool, "result": result})
    return result


def _await_answer(emitter: Emitter, control: ControlChannel, request_id: int,
                  args: dict[str, Any], poll_interval: float, timeout: float = 300.0) -> dict:
    """Block until the human answers an ask_user question (or timeout)."""
    deadline = time.time() + timeout
    while time.time() < deadline:
        for cmd in control.poll():
            if cmd.type == CommandType.CANCEL:
                raise CancelledError()
            if cmd.type == CommandType.ANSWER and cmd.payload.get("request_id") in (None, request_id):
                selected = cmd.payload.get("selected", [])
                comment = cmd.payload.get("comment", "")
                emitter.emit(EventType.HUMAN_INTERVENTION,
                             {"action": "answer", "request_id": request_id, "selected": selected, "comment": comment})
                out = {"question": args.get("question"), "selected": selected}
                if comment:
                    out["comment"] = comment
                return out
        time.sleep(poll_interval)
    return {"question": args.get("question"), "selected": [], "note": "no answer (timeout)"}


def _await_decision(emitter: Emitter, control: ControlChannel, request_id: int, tool: str,
                    poll_interval: float, session_allow: set[str]) -> None:
    """Block until the human decides on this tool. Decision options (Claude-Code-style):
      - approve_tool                         -> run once
      - approve_tool {remember:true}         -> run + don't ask again for this tool (session)
      - reject_tool {mode:"feedback", feedback} -> skip tool, hand feedback to the agent, CONTINUE
      - reject_tool {mode:"end"} / cancel    -> end the run
    """
    while True:
        for cmd in control.poll():
            if cmd.type == CommandType.CANCEL:
                raise CancelledError()
            if cmd.payload.get("request_id") not in (None, request_id):
                continue
            if cmd.type == CommandType.APPROVE_TOOL:
                if cmd.payload.get("remember"):
                    session_allow.add(tool)
                    emitter.emit(EventType.HUMAN_INTERVENTION, {"action": "approve_always", "request_id": request_id, "tool": tool})
                else:
                    emitter.emit(EventType.HUMAN_INTERVENTION, {"action": "approve_tool", "request_id": request_id, "tool": tool})
                return
            if cmd.type == CommandType.REJECT_TOOL:
                if cmd.payload.get("mode") == "feedback":
                    fb = cmd.payload.get("feedback", "")
                    emitter.emit(EventType.HUMAN_INTERVENTION,
                                 {"action": "reject_feedback", "request_id": request_id, "tool": tool, "feedback": fb})
                    raise ToolRejected(fb)
                emitter.emit(EventType.HUMAN_INTERVENTION, {"action": "reject_end", "request_id": request_id, "tool": tool})
                raise CancelledError()  # reject & end the run
        time.sleep(poll_interval)
