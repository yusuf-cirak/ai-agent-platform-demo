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
import threading
import time
from concurrent.futures import ThreadPoolExecutor
import urllib.error
import urllib.request
from html.parser import HTMLParser
from typing import Any, Callable

from . import guard, otel, permission
from .control import Command, CommandType, ControlChannel, CancelledError
from .events import Emitter, EventType

ToolFn = Callable[[dict[str, Any]], Any]


# Web search runs on the control plane (it holds the Tavily key / SearXNG URL; a pod runs
# untrusted bash, so no search credential may live here). __main__ injects the gRPC call only
# when the control plane reports a search backend.
_web_search: Callable[[str, int], list[dict]] | None = None


def set_web_search(fn: Callable[[str, int], list[dict]] | None) -> None:
    global _web_search
    _web_search = fn


def _tool_search(args: dict[str, Any]) -> Any:
    """Real web search via the control plane. Never invents hits."""
    if _web_search is None:
        return {"error": "web search is not available"}
    query = str(args.get("query", "")).strip()
    if not query or len(query) > 400:  # same limit the control plane enforces
        return {"error": "query must be 1-400 characters"}
    n = max(1, min(int(args.get("max_results") or 5), 10))
    try:
        return {"query": query, "hits": _web_search(query, n)}
    except Exception as e:  # noqa: BLE001
        return {"error": f"web search failed: {e}"}


class _TextExtractor(HTMLParser):
    """Visible text of an HTML page (drops script/style/noscript)."""

    def __init__(self) -> None:
        super().__init__()
        self.parts: list[str] = []
        self.title = ""
        self._skip = 0
        self._in_title = False

    def handle_starttag(self, tag, attrs):
        if tag in ("script", "style", "noscript"):
            self._skip += 1
        self._in_title = tag == "title"

    def handle_endtag(self, tag):
        if tag in ("script", "style", "noscript") and self._skip:
            self._skip -= 1
        self._in_title = False

    def handle_data(self, data):
        if self._in_title:
            self.title += data
        elif not self._skip and data.strip():
            self.parts.append(data.strip())


class _GuardedRedirect(urllib.request.HTTPRedirectHandler):
    # Follow redirects (pages move), but re-check every hop against the SSRF guard.
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        if not newurl.startswith(("http://", "https://")) or not _egress_allowed(newurl):
            raise urllib.error.URLError("blocked: redirect to an internal/private address")
        return super().redirect_request(req, fp, code, msg, headers, newurl)


def _tool_web_fetch(args: dict[str, Any]) -> Any:
    """Read a web page as text (GET only). Egress-guarded on the URL and on every redirect."""
    url = str(args.get("url", ""))
    if not url.startswith(("http://", "https://")):
        return {"error": "url must be http(s)"}
    if not _egress_allowed(url):
        return {"error": "blocked: target resolves to an internal/private address (set HTTP_ALLOW_PRIVATE=1 to permit)"}
    req = urllib.request.Request(url, headers={"User-Agent": "aap-agent/1.0", "Accept": "text/html,text/plain,*/*"})
    try:
        with guard.pinned_opener(_GuardedRedirect()).open(req, timeout=20) as resp:  # noqa: S310
            ctype = resp.headers.get("Content-Type", "")
            raw = resp.read(2_000_000).decode(resp.headers.get_content_charset() or "utf-8", "replace")
            final = resp.geturl()
    except urllib.error.HTTPError as e:
        return {"error": f"HTTP {e.code}", "url": url}
    except Exception as e:  # noqa: BLE001
        return {"error": str(e), "url": url}
    title = ""
    if "html" in ctype or raw.lstrip()[:1] == "<":
        px = _TextExtractor()
        px.feed(raw)
        title, raw = px.title.strip(), "\n".join(px.parts)
    return {"url": final, "title": title, "text": raw[:100_000]}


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


# delegate hands a self-contained sub-task to a child agent with its own fresh context.
# Wired to the gRPC session by __main__; all limits are enforced control-plane-side.
_delegate: Callable[[str, str], dict] | None = None


def set_delegate(fn: Callable[[str, str], dict] | None) -> None:
    global _delegate
    _delegate = fn


def _tool_delegate(args: dict[str, Any]) -> Any:
    if _delegate is None:
        return {"error": "delegation not available in this session"}
    try:
        # the call's idempotency key: a re-run after a crash re-attaches to the SAME child
        return _delegate(str(args.get("task", "")), str(args.get("_idempotency_key", "")))
    except Exception as e:  # noqa: BLE001 — refused (depth/budget/caps) or child failed to start
        return {"error": f"delegate failed: {getattr(e, 'details', lambda: str(e))()}"}


_TODO_STATES = ("pending", "in_progress", "completed")


def _tool_todo_write(args: dict[str, Any]) -> Any:
    """Plan / progress list. The list itself lives in the event log (the UI renders the latest
    todo_write call) and in the model's context — the tool only validates and counts."""
    todos = args.get("todos") or []
    bad = [t for t in todos if not isinstance(t, dict) or not str(t.get("content", "")).strip()
           or t.get("status") not in _TODO_STATES]
    if bad:
        return {"ok": False, "error": "each todo needs content and status pending|in_progress|completed"}
    counts = {s: sum(1 for t in todos if t["status"] == s) for s in _TODO_STATES}
    return {"ok": True, "total": len(todos), **counts}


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
    opener = guard.pinned_opener(_NoRedirect())  # connects to the IP the guard checked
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


REGISTRY: dict[str, ToolFn] = {"search": _tool_search, "web_fetch": _tool_web_fetch, "calc": _tool_calc,
                               "search_kb": _tool_search_kb, "update_task": _tool_update_task,
                               "kb_list": _tool_kb_list, "kb_read": _tool_kb_read, "kb_index": _tool_kb_index,
                               "kb_write": _tool_kb_write, "delegate": _tool_delegate, "todo_write": _tool_todo_write,
                               "http_request": _tool_http_request, "send_email": _tool_send_email}

# OpenAI function-calling schemas, exposed to the LLM per the agent's bound tools.
SCHEMAS: dict[str, dict] = {
    "search": {"type": "function", "function": {
        "name": "search", "description": "Search the web. Returns titles, URLs and snippets; read a hit with web_fetch.",
        "parameters": {"type": "object", "properties": {
            "query": {"type": "string"}, "max_results": {"type": "integer", "description": "1-10, default 5"}},
            "required": ["query"]}}},
    "web_fetch": {"type": "function", "function": {
        "name": "web_fetch", "description": "Fetch a public web page (GET) and return its readable text.",
        "parameters": {"type": "object", "properties": {"url": {"type": "string"}}, "required": ["url"]}}},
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
    "todo_write": {"type": "function", "function": {
        "name": "todo_write",
        "description": "Create or update your task plan. Send the FULL list every time. Use it for multi-step "
                       "work: plan first, keep exactly one item in_progress, mark items completed as you go.",
        "parameters": {"type": "object", "properties": {"todos": {"type": "array", "items": {
            "type": "object", "properties": {
                "content": {"type": "string"},
                "status": {"type": "string", "enum": ["pending", "in_progress", "completed"]}},
            "required": ["content", "status"]}}},
            "required": ["todos"]}}},
    "delegate": {"type": "function", "function": {
        "name": "delegate",
        "description": "Hand a self-contained sub-task to a subagent that works in its own fresh context "
                       "and returns only its final answer. It sees nothing of this conversation, so put "
                       "everything it needs in the task. Use for large independent pieces of work.",
        "parameters": {"type": "object", "properties": {"task": {"type": "string"}}, "required": ["task"]}}},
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


# Optional headless browser (side-effecting, untrusted output). Offered only when installed.
from . import browser  # noqa: E402
REGISTRY["browser"] = browser._tool_browser
SCHEMAS["browser"] = browser.SCHEMA

# Sandbox terminal tools (bash + file ops). Read-only ones auto-allow under ask mode.
from . import exectools  # noqa: E402
REGISTRY.update(exectools.TOOLS)
SCHEMAS.update(exectools.SCHEMAS)
permission.READ_ONLY.update(exectools.READ_ONLY)
permission.READ_ONLY.update({"kb_list", "kb_read", "kb_index"})  # wiki navigation is read-only
# web_fetch is NOT read-only: a GET to an arbitrary URL can carry data out -> gated like http_request.
permission.READ_ONLY.add("tool_search")  # only reveals tool schemas
permission.READ_ONLY.add("todo_write")  # no effect outside the session's own plan -> never prompts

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

class ToolSearch:
    """Deferred tool schemas. Sending every schema every turn gets expensive once an agent has
    many connector tools, so above `threshold` offered tools the connector tools (conn_*) are
    held back: the model sees the core tools plus `tool_search`, and a search (or a direct call)
    activates the matching tools for the rest of the session."""

    def __init__(self, offered: list[str], threshold: int) -> None:
        self.deferred = [n for n in offered if n.startswith("conn_")] if len(offered) > threshold else []
        self.active = [n for n in offered if n not in self.deferred]
        if self.deferred:
            groups = sorted({n.split("_")[1] for n in self.deferred if n.count("_") >= 2})
            self.active.append("tool_search")
            REGISTRY["tool_search"] = self.search
            SCHEMAS["tool_search"] = {"type": "function", "function": {
                "name": "tool_search",
                "description": f"{len(self.deferred)} more tools exist but are not listed (integrations: "
                               f"{', '.join(groups[:30])}). Search them by keyword; the matches become callable.",
                "parameters": {"type": "object", "properties": {"query": {"type": "string"}},
                               "required": ["query"]}}}

    def activate(self, name: str) -> None:
        if name in self.deferred and name not in self.active:
            self.active.append(name)

    def search(self, args: dict[str, Any]) -> Any:
        words = [w for w in str(args.get("query", "")).lower().replace("_", " ").split() if w]
        scored = []
        for name in self.deferred:
            fn = SCHEMAS.get(name, {}).get("function", {})
            hay = (name.replace("_", " ") + " " + str(fn.get("description", ""))).lower()
            score = sum(1 for w in words if w in hay)
            if score:
                scored.append((score, name, str(fn.get("description", ""))[:200]))
        hits = sorted(scored, key=lambda s: (-s[0], s[1]))[:8]
        for _, name, _ in hits:
            self.activate(name)
        if not hits:
            return {"tools": [], "note": "no tool matched; try other keywords"}
        return {"tools": [{"name": n, "description": d} for _, n, d in hits],
                "note": "these tools are now available to call"}


_ids = itertools.count(1)
_ids_lock = threading.Lock()


def _next_id() -> int:
    with _ids_lock:
        return next(_ids)


def seed_ids(last: int) -> None:
    """Resume: continue request ids after the ones already in the event log. A new process
    would restart at 1 and reuse ids — and with them idempotency keys (session:request_id)."""
    global _ids
    with _ids_lock:
        _ids = itertools.count(last + 1)


def _effective_perm(perm, gate: bool) -> "permission.PermissionConfig":
    if perm is not None:
        return perm
    # back-compat: gate=True means "ask for everything"
    return (permission.PermissionConfig(mode="ask", rules=[permission.Rule("ask", "*")])
            if gate else permission.PermissionConfig(mode="auto"))


def parallel_safe(tool: str, args: dict[str, Any], perm, session_allow: set[str], gate: bool = False) -> bool:
    """True when a call may run concurrently with its neighbours: a known read-only tool with
    valid args that the policy allows outright. Anything side-effecting, gated (ask), denied,
    invalid or interactive stays on the sequential path."""
    return (tool in REGISTRY and permission.is_read_only(tool) and validate_args(tool, args) is None
            and permission.resolve(tool, _effective_perm(perm, gate), session_allow) == "allow")


def dispatch_parallel(emitter: Emitter, calls: list[tuple[str, dict[str, Any]]]) -> list[Any]:
    """Run parallel_safe() calls concurrently. Events are emitted from the calling thread only
    — every ToolRequested (in call order), then every ToolExecuted (in call order) — so seq and
    request ids stay deterministic; only the tool functions themselves run in threads."""
    rids = [_next_id() for _ in calls]
    for rid, (tool, args) in zip(rids, calls):
        emitter.emit(EventType.TOOL_REQUESTED, {"request_id": rid, "tool": tool, "args": args,
                                                "gated": False, "decision": "allow", "read_only": True})

    def run(rid: int, tool: str, args: dict[str, Any]) -> Any:
        with otel.span(f"tool.{tool}", **{"tool.name": tool, "tool.request_id": rid, "tool.gated": False}):
            return REGISTRY[tool]({**args, "_idempotency_key": f"{emitter.session_id}:{rid}"})

    with ThreadPoolExecutor(max_workers=min(8, len(calls))) as pool:
        futures = [pool.submit(run, rid, tool, args) for rid, (tool, args) in zip(rids, calls)]
    results = []
    for rid, (tool, _), fut in zip(rids, calls, futures):
        result = fut.result()  # a tool exception propagates, as on the sequential path
        emitter.emit(EventType.TOOL_EXECUTED, {"request_id": rid, "tool": tool, "result": result})
        results.append(result)
    return results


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
    request_id: int | None = None,
) -> Any:
    # session_allow is the per-session "approve & don't ask again" set, owned by the
    # caller (run/_run_agentic). Per-session by construction -> no cross-session leak.
    if session_allow is None:
        session_allow = set()
    perm = _effective_perm(perm, gate)

    # Resume passes the ORIGINAL request id of a call that never finished: the re-run closes
    # that request in the event log and carries the same idempotency key.
    if request_id is None:
        request_id = _next_id()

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
    call_args = {**args, "_idempotency_key": f"{emitter.session_id}:{request_id}"}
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
