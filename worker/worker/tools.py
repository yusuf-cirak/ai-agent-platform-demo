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

from . import otel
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


REGISTRY: dict[str, ToolFn] = {"search": _tool_search, "calc": _tool_calc}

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
    poll_interval: float = 0.05,
) -> Any:
    request_id = next(_ids)
    emitter.emit(EventType.TOOL_REQUESTED, {"request_id": request_id, "tool": tool, "args": args, "gated": gate})

    if gate:
        _await_decision(emitter, control, request_id, tool, poll_interval)

    fn = REGISTRY.get(tool)
    if fn is None:
        emitter.emit(EventType.TOOL_EXECUTED, {"request_id": request_id, "tool": tool, "error": "unknown tool"})
        raise KeyError(f"unknown tool: {tool}")

    with otel.span(f"tool.{tool}", **{"tool.name": tool, "tool.request_id": request_id, "tool.gated": gate}):
        result = fn(args)
    emitter.emit(EventType.TOOL_EXECUTED, {"request_id": request_id, "tool": tool, "result": result})
    return result


def _await_decision(emitter: Emitter, control: ControlChannel, request_id: int, tool: str, poll_interval: float) -> None:
    """Block until approve_tool / reject_tool / cancel arrives for this request.

    ponytail: during the wait only these three commands are honoured; pause/inject
    are not meaningful while already blocked on a human. Revisit if the demo needs it.
    """
    while True:
        for cmd in control.poll():
            if cmd.type == CommandType.CANCEL:
                raise CancelledError()
            if cmd.payload.get("request_id") not in (None, request_id):
                continue
            if cmd.type == CommandType.APPROVE_TOOL:
                emitter.emit(EventType.HUMAN_INTERVENTION, {"action": "approve_tool", "request_id": request_id, "tool": tool})
                return
            if cmd.type == CommandType.REJECT_TOOL:
                emitter.emit(EventType.HUMAN_INTERVENTION, {"action": "reject_tool", "request_id": request_id, "tool": tool})
                raise ToolRejected(f"{tool} rejected by human")
        time.sleep(poll_interval)
