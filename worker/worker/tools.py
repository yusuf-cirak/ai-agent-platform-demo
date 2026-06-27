"""Tool dispatch + approval-gate seam.

This is THE interception point: every tool call emits ToolRequested before and
ToolExecuted after, and (when the gate is on) blocks for a human approve/reject
command. Network-level capture can't see local tool edits — this seam can.
"""

from __future__ import annotations

import ast
import itertools
import operator
import time
from typing import Any, Callable

from . import otel, permission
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


REGISTRY: dict[str, ToolFn] = {"search": _tool_search, "calc": _tool_calc, "search_kb": _tool_search_kb}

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
}


def schemas_for(names: list[str]) -> list[dict]:
    return [SCHEMAS[n] for n in names if n in SCHEMAS]


def register_mcp_tool(key: str, client, remote_name: str, input_schema: dict, description: str) -> None:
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
) -> Any:
    # session_allow is the per-session "approve & don't ask again" set, owned by the
    # caller (run/_run_agentic). Per-session by construction -> no cross-session leak.
    if session_allow is None:
        session_allow = set()
    if perm is None:  # back-compat: gate=True means "ask for everything"
        perm = (permission.PermissionConfig(mode="ask", rules=[permission.Rule("ask", "*")])
                if gate else permission.PermissionConfig(mode="auto"))

    request_id = next(_ids)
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

    with otel.span(f"tool.{tool}", **{"tool.name": tool, "tool.request_id": request_id, "tool.gated": gate}):
        result = fn(args)
    emitter.emit(EventType.TOOL_EXECUTED, {"request_id": request_id, "tool": tool, "result": result})
    return result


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
