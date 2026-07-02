"""Container entrypoint. Reads the task from env, runs one session, exits.

Fully gRPC to the control plane: the bidi event stream AND the unary data calls
(agent config, knowledge search) go over one channel. The only HTTP the worker
speaks is to the LLM via the OpenAI SDK -> LiteLLM proxy (an external service).
"""

from __future__ import annotations

import os
import sys

from . import tools
from .control import NullChannel
from .events import StdoutSink
from .llm import openai_client
from .loop import run
from .store import LocalFirstSink, LocalStore


def _await_assignment() -> None:
    """Warm-pool mode: block in Register until the control plane assigns a session,
    then populate the env the rest of main() reads (SESSION_ID, TASK, ...)."""
    from . import authchan
    from .pb import runtime_pb2 as rpb
    from .pb import runtime_pb2_grpc as rgrpc

    stub = rgrpc.RuntimeStub(authchan.channel(os.environ["CONTROL_PLANE_ADDR"]))
    token = os.environ.get("WORKER_TOKEN", "")
    md = [("x-worker-token", token)] if token else []
    a = stub.Register(rpb.RegisterRequest(worker_id=os.environ.get("HOSTNAME", "")), metadata=md)
    os.environ["SESSION_ID"] = a.session_id
    os.environ["TASK"] = a.task
    if a.agent_id:
        os.environ["AGENT_ID"] = a.agent_id
    if a.chat:
        os.environ["CHAT"] = "1"
    if a.gate:
        os.environ["GATE"] = "1"
    if a.loop_prompt:
        os.environ["LOOP_PROMPT"] = a.loop_prompt
    if a.token:  # per-pod auth token for all subsequent session calls
        os.environ["WORKER_TOKEN"] = a.token
    if a.traceparent:  # join the control-plane trace
        os.environ["TRACEPARENT"] = a.traceparent


def main() -> int:
    if os.environ.get("WAIT_FOR_ASSIGNMENT", "").lower() in ("1", "true", "yes"):
        _await_assignment()  # blocks until the pool hands us a session
    session_id = os.environ.get("SESSION_ID", "local-session")
    work_id = os.environ.get("WORK_ID", "local-work")
    store = LocalStore(os.environ.get("LOCAL_DB", f"/tmp/{session_id}.db"))

    addr = os.environ.get("CONTROL_PLANE_ADDR")
    session = None
    if addr:
        from .grpc_client import GrpcSession  # lazy: stdout path needs no grpc
        session = GrpcSession(addr, session_id, work_id, store)
        session.start()
        sink = LocalFirstSink(store, session)
        control = session
        tools.set_task_updater(lambda status, result: session.update_task(status, result))
    else:
        sink = LocalFirstSink(store, StdoutSink())
        control = NullChannel()

    # Agentic mode: load agent config + wire RAG, all over gRPC. Falls back to the
    # mock plan when there's no agent or no LiteLLM proxy (keyless dev).
    system_prompt = model = None
    tool_names: list[str] = []
    agent_id = os.environ.get("AGENT_ID")
    if session and agent_id:
        try:
            cfg = session.get_agent(agent_id)
            system_prompt = cfg.system_prompt or None
            model = cfg.model or os.environ.get("DEFAULT_MODEL") or None
            # Every server agent gets the sandbox terminal automatically (no per-agent tool
            # binding). cfg.tools is ignored; skills + knowledge add capability on top.
            tool_names = ["bash", "read_file", "write_file", "edit_file", "http_request", "send_email"]
            kb_ids = list(cfg.knowledge)
            tools.set_kb_search(lambda q, k: session.search_knowledge(kb_ids, q, k))
            tools.set_kb_browse(lambda: session.list_kb_files(kb_ids), lambda p: session.get_kb_file(kb_ids, p))
            if kb_ids:  # knowledge wiki: semantic search + agentic navigation
                tool_names += ["search_kb", "kb_index", "kb_list", "kb_read"]
                hint = ("\n\nYou have a knowledge wiki. Start with kb_index for the map, "
                        "kb_read(path) to read a file, kb_search for semantic lookup, and "
                        "follow [[wikilinks]] / [text](path.md) links by reading those paths.")
                system_prompt = (system_prompt or "") + hint
            # Bound MCP servers: connect, list tools, expose each as an agent tool.
            from .mcp import MCPClient, StdioMCPClient
            for m in cfg.mcp_servers:
                try:
                    if m.transport == "stdio":
                        mc = StdioMCPClient(m.name, m.command, list(m.args), env=dict(m.env))
                    else:
                        mc = MCPClient(m.name, m.url, headers=dict(m.headers))
                    mc.initialize()
                    for t in mc.list_tools():
                        key = f"mcp_{m.name}_{t['name']}"
                        tools.register_mcp_tool(key, mc, t["name"], t.get("inputSchema", {}), t.get("description", ""))
                        tool_names.append(key)
                except Exception as exc:  # noqa: BLE001
                    print(f"mcp server {m.name} unavailable: {exc}", file=sys.stderr)
            # Bound skills: append each skill's prompt + materialize its scripts into the workspace.
            from . import exectools
            ws_root = os.path.realpath(exectools.WORKSPACE)
            skill_env: dict[str, str] = {}
            for sk in cfg.skills:
                if sk.prompt:
                    system_prompt = (system_prompt + "\n\n" if system_prompt else "") + sk.prompt
                skill_env.update(dict(sk.env))  # secrets already resolved CP-side
            if skill_env:
                # scoped for the bash tool ONLY (name-allowlisted) — never mutate our os.environ.
                from .exectools import set_skill_env
                set_skill_env(skill_env)
                for path, content in sk.scripts.items():
                    try:
                        # Reject absolute paths / .. escapes, then confirm containment.
                        parts = path.replace("\\", "/").split("/")
                        if os.path.isabs(path) or ".." in parts:
                            raise ValueError("unsafe skill path")
                        dest = os.path.realpath(os.path.join(ws_root, path))
                        if dest != ws_root and not dest.startswith(ws_root + os.sep):
                            raise ValueError("skill path escapes workspace")
                        os.makedirs(os.path.dirname(dest) or ".", exist_ok=True)
                        with open(dest, "w", encoding="utf-8") as f:
                            f.write(content)
                    except Exception as exc:  # noqa: BLE001
                        print(f"skill {sk.name} file {path}: {exc}", file=sys.stderr)
        except Exception as exc:  # noqa: BLE001
            print(f"agent config fetch failed: {exc}", file=sys.stderr)
    # Base loop system prompt, injected as LOOP_PROMPT env by the launcher (configurable,
    # stored in the system). It's the foundation; the agent's own prompt builds on it.
    loop_prompt = os.environ.get("LOOP_PROMPT", "")
    if loop_prompt:
        system_prompt = loop_prompt + (("\n\n" + system_prompt) if system_prompt else "")

    # Cross-session memory: recall this agent's relevant past memories and prepend them so
    # the agent "remembers" across runs. Best-effort; empty when keyless / no prior history.
    if session and agent_id:
        try:
            mems = session.recall(agent_id, os.environ.get("TASK", ""), k=5)
            if mems:
                preamble = "## What you remember from past sessions:\n" + "\n".join(f"- {m}" for m in mems)
                system_prompt = preamble + (("\n\n" + system_prompt) if system_prompt else "")
        except Exception as exc:  # noqa: BLE001
            print(f"memory recall failed: {exc}", file=sys.stderr)

    client = openai_client()  # None unless LITELLM_URL set -> stays mock

    # Permission config (mode + rules) over gRPC -> Claude-Code-style gating.
    perm = None
    if session:
        try:
            from .permission import PermissionConfig
            perm = PermissionConfig.from_dict(session.get_permissions())
        except Exception as exc:  # noqa: BLE001
            print(f"permission fetch failed: {exc}", file=sys.stderr)

    # Crash-resume: if this session already has events (a restarted pod), rebuild
    # state from the control plane's log and continue. Terminal already -> nothing to do.
    resume = None
    if session and client and model:
        try:
            hist = session.get_history()
            if hist:
                from .resume import rebuild_agentic
                rs = rebuild_agentic(hist, system_prompt, os.environ.get("TASK", ""))
                if rs.terminal:
                    print("session already complete; nothing to resume", file=sys.stderr)
                    session.close()
                    store.close()
                    return 0
                resume = rs
                print(f"resuming from seq {rs.last_seq}", file=sys.stderr)
        except Exception as exc:  # noqa: BLE001
            print(f"history fetch failed: {exc}", file=sys.stderr)

    try:
        status = run(
            os.environ.get("TASK", "demo task"),
            session_id=session_id,
            work_id=work_id,
            sink=sink,
            control=control,
            gate=os.environ.get("GATE", "").lower() in ("1", "true", "yes"),
            step_delay=float(os.environ.get("STEP_DELAY", "0") or "0"),
            system_prompt=system_prompt,
            model=model,
            tool_names=tool_names,
            client=client,
            chat=os.environ.get("CHAT", "").lower() in ("1", "true", "yes"),
            idle_timeout=float(os.environ.get("IDLE_TIMEOUT", "60") or "60"),
            context_tokens=int(os.environ.get("CONTEXT_TOKENS", "12000") or "12000"),
            perm=perm,
            resume=resume,
        )
    finally:
        if session:
            session.close()
        store.close()
    # Graceful terminals (completed/failed/cancelled) all emitted a terminal event ->
    # return 0 so the k8s Job's backoffLimit only retries on a TRUE crash (non-zero exit).
    _ = status
    return 0


if __name__ == "__main__":
    sys.exit(main())
