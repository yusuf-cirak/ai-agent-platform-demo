"""Container entrypoint. Reads the task from env, runs one session, exits.

Fully gRPC to the control plane: the bidi event stream AND the unary data calls
(agent config, knowledge search) go over one channel. The only HTTP the worker
speaks is to the LLM via the OpenAI SDK -> LiteLLM proxy (an external service).
"""

from __future__ import annotations

import json
import os
import sys

from . import exectools, tools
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
    if a.await_attachments:
        os.environ["AWAIT_ATTACHMENTS"] = "1"
    if a.token:  # per-pod auth token for all subsequent session calls
        os.environ["WORKER_TOKEN"] = a.token
    if a.traceparent:  # join the control-plane trace
        os.environ["TRACEPARENT"] = a.traceparent
    if a.rubric:  # outcome mode
        os.environ["OUTCOME_RUBRIC"] = a.rubric
        os.environ["OUTCOME_MAX_ITER"] = str(a.max_iter or 3)
    mc = getattr(a, "model_cred", None)
    if mc is not None and (mc.model or mc.api_key):
        os.environ["MODEL_CRED"] = json.dumps({"model": mc.model, "api_key": mc.api_key, "api_base": mc.api_base})


def main() -> int:
    pool_resume = 0  # >0: a warm-pool worker restarted mid-session (the attempt number)
    if os.environ.get("WAIT_FOR_ASSIGNMENT", "").lower() in ("1", "true", "yes"):
        pool_resume = exectools.restore_assignment()
        # fresh local event log either way (a new pod has one too); the workspace is wiped
        # between sessions but kept for the same session
        exectools.reset_scratch(keep_workspace=pool_resume > 0)
        if not pool_resume:
            _await_assignment()  # blocks until the pool hands us a session
            exectools.save_assignment()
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
            from .llm import set_reasoning_effort
            set_reasoning_effort(cfg.reasoning_effort)
            # Every server agent gets the sandbox terminal automatically (no per-agent tool
            # binding). cfg.tools is ignored; skills + knowledge add capability on top.
            tool_names = ["bash", "read_file", "write_file", "edit_file", "http_request", "send_email", "web_fetch"]
            if cfg.web_search:  # the CP holds the search backend + key; offered only when it has one
                tools.set_web_search(session.web_search)
                tool_names.append("search")
            if tools.browser.available():  # optional dependency (playwright)
                tool_names.append("browser")
            kb_ids = list(cfg.knowledge)
            tools.set_kb_search(lambda q, k: session.search_knowledge(kb_ids, q, k))
            tools.set_kb_browse(lambda: session.list_kb_files(kb_ids), lambda p: session.get_kb_file(kb_ids, p))
            # kb_write: the agent persists notes into its OWN AI-managed KB (created on first
            # write, CP-side). Always available so it can build memory across sessions.
            tools.set_kb_write(lambda path, content: session.upsert_kb_file(agent_id, path, content))
            tools.set_delegate(session.delegate)
            tool_names += ["kb_write", "delegate"]
            system_prompt = (system_prompt or "") + (
                "\n\nUse kb_write(path, content) to save markdown notes into your own knowledge "
                "base — findings worth remembering across sessions. Read them back with search_kb / kb_read.")
            if kb_ids:  # knowledge wiki: semantic search + agentic navigation
                tool_names += ["search_kb", "kb_index", "kb_list", "kb_read"]
                hint = ("\n\nYou have a knowledge wiki. Start with kb_index for the map, "
                        "kb_read(path) to read a file, kb_search for semantic lookup, and "
                        "follow [[wikilinks]] / [text](path.md) links by reading those paths.")
                system_prompt = (system_prompt or "") + hint
            # Bound connectors: app (declarative) or remote MCP-protocol server; expose each
            # connector's actions/tools as agent tools.
            from .remote import RemoteConnector, StdioConnector
            from . import connectors as conn_rt
            from . import guard
            for m in cfg.connectors:
                try:
                    if m.transport == "app":
                        # declarative app connector: load the bundled manifest by slug (m.name),
                        # auth = the resolved credential dict (m.headers, e.g. {access_token: …}),
                        # enabled actions = m.args ([] = all). No remote handshake, no Node.
                        manifest = conn_rt.load_manifest(m.name)
                        if not manifest:
                            print(f"app connector {m.name}: manifest not found", file=sys.stderr)
                            continue
                        keys = conn_rt.register_connector(
                            manifest, dict(m.headers), tools.REGISTRY, tools.SCHEMAS,
                            egress_ok=guard.egress_allowed,
                            enabled=list(m.args) or None)
                        tool_names.extend(keys)
                        continue
                    if m.transport == "stdio":
                        mc = StdioConnector(m.name, m.command, list(m.args), env=dict(m.env))
                    else:
                        mc = RemoteConnector(m.name, m.url, headers=dict(m.headers))
                    mc.initialize()
                    for t in mc.list_tools():
                        key = f"conn_{m.name}_{t['name']}"
                        tools.register_connector_tool(key, mc, t["name"], t.get("inputSchema", {}), t.get("description", ""))
                        tool_names.append(key)
                except Exception as exc:  # noqa: BLE001
                    print(f"connector {m.name} unavailable: {exc}", file=sys.stderr)
            # Bound skills: append each skill's prompt + materialize its starter files into the workspace.
            for sk in cfg.skills:
                if sk.prompt:
                    system_prompt = (system_prompt + "\n\n" if system_prompt else "") + sk.prompt
                for path, content in sk.files.items():
                    try:
                        # resumed session on a persistent workspace: keep the agent's edits
                        if os.path.exists(exectools._path(path)):
                            continue
                        exectools.materialize_file(path, content)
                    except Exception as exc:  # noqa: BLE001
                        print(f"skill {sk.name}: skip file {path!r}: {exc}", file=sys.stderr)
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

    from .llm import model_cred_from_env, set_model_cred
    cred = model_cred_from_env()
    set_model_cred(cred)
    if cred.model:  # CP resolved the key for this exact model -> authoritative
        model = cred.model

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
                    exectools.clear_assignment()
                    session.close()
                    store.close()
                    return 0
                if pool_resume > exectools.MAX_POOL_RESUMES:  # crash loop: end the session instead of retrying forever
                    from .events import Emitter, EventType
                    Emitter(session_id, work_id, sink, seq_start=rs.last_seq).emit(
                        EventType.TASK_FAILED, {"error": "worker crashed repeatedly; giving up", "step": "resume"})
                    exectools.clear_assignment()
                    session.close()
                    store.close()
                    return 0
                resume = rs
                print(f"resuming from seq {rs.last_seq}", file=sys.stderr)
        except Exception as exc:  # noqa: BLE001
            print(f"history fetch failed: {exc}", file=sys.stderr)
            if pool_resume:
                # Never re-run a taken-back session blind (it would redo finished work). A revoked
                # token means the session already ended or was suspended -> drop it; anything else
                # (control plane unreachable) -> exit non-zero and retry on the next restart.
                import grpc
                ended = getattr(exc, "code", lambda: None)() == grpc.StatusCode.UNAUTHENTICATED
                if ended or pool_resume > exectools.MAX_POOL_RESUMES:
                    exectools.clear_assignment()
                session.close()
                store.close()
                return 0 if ended else 1
    elif pool_resume:  # mock-plan sessions keep no resumable state: back to the pool
        exectools.clear_assignment()
        if session:
            session.close()
        store.close()
        return 0

    from .context import context_budget
    task_str = os.environ.get("TASK", "demo task")
    # Outcome mode: grade each final answer against a rubric via the CP judge + iterate.
    rubric = os.environ.get("OUTCOME_RUBRIC", "")
    max_iter = int(os.environ.get("OUTCOME_MAX_ITER", "1") or "1")
    outcome_grade = None
    if rubric and session:
        outcome_grade = lambda answer: session.grade_outcome(task_str, rubric, answer)  # noqa: E731
    try:
        status = run(
            task_str,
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
            first_attachments=os.environ.get("AWAIT_ATTACHMENTS") == "1",
            max_turns=None if os.environ.get("CHAT", "").lower() in ("1", "true", "yes")
            else int(os.environ.get("MAX_TURNS") or 50),
            stuck_repeat=int(os.environ.get("STUCK_REPEAT") or 4),
            token_budget=int(os.environ.get("TOKEN_BUDGET") or 2_000_000),
            tool_search_threshold=int(os.environ.get("TOOL_SEARCH_THRESHOLD") or 30),
            context_tokens=context_budget(model),
            perm=perm,
            resume=resume,
            outcome_grade=outcome_grade,
            outcome_rubric=rubric,
            max_iterations=max_iter,
        )
    finally:
        if session:
            session.close()
        store.close()
    exectools.clear_assignment()  # the session ended in an event (not a crash): the next start takes a new one
    # Graceful terminals (completed/failed/cancelled) all emitted a terminal event ->
    # return 0 so the k8s Job's backoffLimit only retries on a TRUE crash (non-zero exit).
    _ = status
    return 0


if __name__ == "__main__":
    sys.exit(main())
