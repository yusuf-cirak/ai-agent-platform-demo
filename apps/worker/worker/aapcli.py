"""`aap` — the platform CLI the agent shells out to (via the bash tool) to reach
control-plane operations without bespoke gRPC tools. Reads SESSION_ID / AGENT_ID /
CONTROL_PLANE_ADDR from the container env (already set by the launcher).

  aap kb search "<query>" [-k N]   # RAG over the agent's bound knowledge bases
  aap task update --status <s> --result "<r>"   # record the loop task's outcome
  aap context                      # this agent/session's prompt, model, tools

Thin wrapper over the same unary RPCs the worker already uses (one extra channel,
unary only — no bidi stream).
"""

from __future__ import annotations

import argparse
import os
import sys

import grpc

from .pb import runtime_pb2 as rpb
from .pb import runtime_pb2_grpc as rgrpc


def _stub() -> rgrpc.RuntimeStub:
    addr = os.environ.get("CONTROL_PLANE_ADDR")
    if not addr:
        print("CONTROL_PLANE_ADDR not set", file=sys.stderr)
        sys.exit(2)
    from . import authchan
    return rgrpc.RuntimeStub(authchan.channel(addr))


def _agent_cfg():
    aid = os.environ.get("AGENT_ID", "")
    if not aid:
        return None
    return _stub().GetAgent(rpb.GetAgentRequest(agent_id=aid))


def cmd_kb_search(a: argparse.Namespace) -> int:
    cfg = _agent_cfg()
    kb_ids = list(cfg.knowledge) if cfg else []
    resp = _stub().SearchKnowledge(rpb.SearchKnowledgeRequest(kb_ids=kb_ids, query=a.query, k=a.k))
    if not resp.hits:
        print("(no results)")
        return 0
    for h in resp.hits:
        print(f"[{h.distance:.3f}] {h.content}")
    return 0


def cmd_task_update(a: argparse.Namespace) -> int:
    sid = os.environ.get("SESSION_ID", "")
    r = _stub().UpdateTask(rpb.UpdateTaskRequest(session_id=sid, status=a.status, result=a.result))
    print("ok" if r.ok else "no task bound to this session")
    return 0 if r.ok else 1


def cmd_context(_: argparse.Namespace) -> int:
    cfg = _agent_cfg()
    if not cfg:
        print("no agent bound")
        return 0
    print(f"model: {cfg.model}")
    print(f"tools: {', '.join(cfg.tools) or '(none)'}")
    print(f"prompt: {cfg.system_prompt or '(none)'}")
    return 0


def build_parser() -> argparse.ArgumentParser:
    p = argparse.ArgumentParser(prog="aap", description="AAOP platform CLI")
    sub = p.add_subparsers(dest="cmd", required=True)

    kb = sub.add_parser("kb", help="knowledge base")
    kbsub = kb.add_subparsers(dest="kbcmd", required=True)
    s = kbsub.add_parser("search", help="RAG search the agent's knowledge")
    s.add_argument("query")
    s.add_argument("-k", type=int, default=4)
    s.set_defaults(fn=cmd_kb_search)

    task = sub.add_parser("task", help="loop task")
    tsub = task.add_subparsers(dest="tcmd", required=True)
    u = tsub.add_parser("update", help="record this task's outcome")
    u.add_argument("--status", default="completed", choices=["completed", "failed"])
    u.add_argument("--result", default="")
    u.set_defaults(fn=cmd_task_update)

    ctx = sub.add_parser("context", help="this agent/session context")
    ctx.set_defaults(fn=cmd_context)
    return p


def main(argv: list[str] | None = None) -> int:
    args = build_parser().parse_args(argv)
    try:
        return args.fn(args)
    except grpc.RpcError as e:
        print(f"rpc error: {e.code()}", file=sys.stderr)
        return 1


if __name__ == "__main__":
    sys.exit(main())
