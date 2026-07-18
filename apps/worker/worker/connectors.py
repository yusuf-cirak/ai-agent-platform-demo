"""Declarative app-connector runtime (NO Node, no third-party code).

A connector manifest (dict, shipped from the control plane) declares actions as HTTP recipes.
This module templates the recipe with the resolved auth + the LLM's args, runs it through the
worker's guarded HTTP path, and projects the response — then registers each action as a normal
`conn_<slug>_<action>` tool in REGISTRY/SCHEMAS so it inherits the gated dispatch pipeline.

Templating is substitution-only (`{{dotted.path}}` over {auth, ...params}) — no eval.
See docs/CONNECTORS_INTEGRATION_PLAN.md. Manifests derived from Activepieces (MIT) keep attribution.
"""
from __future__ import annotations

import json
import os
import re
import urllib.error
import urllib.parse
import urllib.request
from typing import Any, Callable

# Manifest lookup: an explicit dir (prod image sets CONNECTOR_MANIFESTS_DIR), a bundled copy next
# to this package, then the repo's connectors/manifests as a dev fallback. Single source of truth
# is connectors/manifests/*.json; the worker image COPYs them in.
_MANIFEST_DIRS = [
    os.environ.get("CONNECTOR_MANIFESTS_DIR", ""),
    os.path.join(os.path.dirname(__file__), "manifests"),
    # image layout: package at /app/worker, manifests at /app/connectors/manifests (one ..)
    os.path.join(os.path.dirname(__file__), "..", "connectors", "manifests"),
    # dev layout: package at repo/worker/worker, manifests at repo/connectors/manifests (two ..)
    os.path.join(os.path.dirname(__file__), "..", "..", "connectors", "manifests"),
    # monorepo dev layout: package at repo/apps/worker/worker, manifests at
    # repo/connectors/manifests (three ..) — ponytail: connectors/ hasn't moved into apps/ yet
    # (later restructure phase); update this when it does.
    os.path.join(os.path.dirname(__file__), "..", "..", "..", "connectors", "manifests"),
]


_SLUG_RE = re.compile(r"^[a-z0-9][a-z0-9_-]{0,63}$")


def load_manifest(slug: str) -> dict | None:
    # slug is a connector name (user-controlled) — reject anything but a strict slug, then verify
    # the resolved path stays inside the manifest dir (defense-in-depth against path traversal).
    if not isinstance(slug, str) or not _SLUG_RE.match(slug):
        return None
    for d in _MANIFEST_DIRS:
        if not d:
            continue
        base = os.path.realpath(d)
        p = os.path.realpath(os.path.join(base, slug + ".json"))
        if p != os.path.join(base, slug + ".json") or not p.startswith(base + os.sep):
            continue
        if os.path.exists(p):
            with open(p, encoding="utf-8") as f:
                return json.load(f)
    return None

_TMPL = re.compile(r"\{\{\s*([^}]+?)\s*\}\}")
_WHOLE = re.compile(r"^\{\{\s*([^}]+?)\s*\}\}$")


def _lookup(ctx: dict, path: str) -> Any:
    cur: Any = ctx
    for part in path.split("."):
        if isinstance(cur, dict):
            cur = cur.get(part)
        else:
            return None
    return cur


def render(node: Any, ctx: dict, mode: str = "body") -> Any:
    """Resolve {{path}} refs. Whole-value (string is exactly one ref) preserves the raw type;
    interpolated refs stringify (and URL-encode in path/query mode)."""
    if isinstance(node, str):
        m = _WHOLE.match(node)
        if m:
            return _lookup(ctx, m.group(1).strip())

        def sub(mm: "re.Match[str]") -> str:
            v = _lookup(ctx, mm.group(1).strip())
            s = "" if v is None else str(v)
            return urllib.parse.quote(s, safe="") if mode in ("path", "query") else s

        return _TMPL.sub(sub, node)
    if isinstance(node, dict):
        return {k: render(v, ctx, mode) for k, v in node.items()}
    if isinstance(node, list):
        return [render(v, ctx, mode) for v in node]
    return node


def schema_for(action: dict) -> dict:
    """OpenAI function-calling schema from an action's params."""
    props: dict = {}
    required: list = []
    for name, p in (action.get("params") or {}).items():
        sp: dict = {"type": p.get("type", "string")}
        if p.get("description"):
            sp["description"] = p["description"]
        if p.get("enum"):
            sp["enum"] = p["enum"]
        props[name] = sp
        if p.get("required"):
            required.append(name)
    return {"type": "function", "function": {
        "name": action["name"],
        "description": action.get("description", ""),
        "parameters": {"type": "object", "properties": props, "required": required},
    }}


def build_request(action: dict, base_url: str, auth: dict, args: dict) -> dict:
    """Template the action's HTTP recipe into a concrete {method, url, headers, body}."""
    ctx = {"auth": auth or {}, **(args or {})}
    http = action["http"]
    method = str(render(http.get("method", "GET"), ctx)).upper()
    if http.get("url"):  # full-URL recipe (generic HTTP connector) — no path-encoding
        url = render(http["url"], ctx)
    else:
        path = render(http.get("path", ""), ctx, "path")
        url = base_url.rstrip("/") + "/" + str(path).lstrip("/") if path else base_url
    query = render(http.get("query") or {}, ctx, "query")
    if isinstance(query, dict) and query:
        qs = urllib.parse.urlencode({k: v for k, v in query.items() if v not in (None, "")})
        if qs:
            url = url + ("&" if "?" in url else "?") + qs
    hdrs = render(http.get("headers") or {}, ctx)
    headers = {str(k): str(v) for k, v in (hdrs or {}).items()} if isinstance(hdrs, dict) else {}
    body = render(http["body"], ctx) if http.get("body") is not None else None
    return {"method": method, "url": url, "headers": headers, "body": body}


def _missing_required(action: dict, args: dict) -> str | None:
    for name, p in (action.get("params") or {}).items():
        if p.get("required") and (args or {}).get(name) in (None, ""):
            return name
    return None


def _project(result: Any, returns: dict | None) -> Any:
    if not returns:
        return result
    path = returns.get("path")
    if not path or path == "$":
        return result
    cur = result
    for part in path.lstrip("$.").split("."):
        if isinstance(cur, dict):
            cur = cur.get(part)
        else:
            return None
    return cur


def _default_http(req: dict) -> dict:
    """Guarded urllib request (redirects blocked; egress checked by the caller)."""
    body = req.get("body")
    ct = next((v for k, v in (req.get("headers") or {}).items() if k.lower() == "content-type"), "")
    data = None
    if body is not None:
        if isinstance(body, str):
            data = body.encode()
        elif "x-www-form-urlencoded" in ct.lower() and isinstance(body, dict):
            data = urllib.parse.urlencode({k: v for k, v in body.items() if v not in (None, "")}).encode()
        else:
            data = json.dumps(body).encode()
    r = urllib.request.Request(req["url"], data=data, method=req["method"])
    for k, v in (req.get("headers") or {}).items():
        r.add_header(str(k), str(v))
    if data is not None and "Content-Type" not in (req.get("headers") or {}):
        r.add_header("Content-Type", "application/json")
    try:
        with urllib.request.urlopen(r, timeout=20) as resp:  # noqa: S310 (egress-guarded by caller)
            return {"status": resp.status, "body": resp.read(65536).decode("utf-8", "replace")}
    except urllib.error.HTTPError as e:
        return {"status": e.code, "body": e.read(8192).decode("utf-8", "replace")}
    except Exception as e:  # noqa: BLE001
        return {"error": str(e)}


def call_action(action: dict, base_url: str, auth: dict, args: dict,
                http_fn: Callable[[dict], dict] = _default_http,
                egress_ok: Callable[[str], bool] | None = None) -> dict:
    miss = _missing_required(action, args)
    if miss:
        return {"error": f"missing required parameter: {miss}"}
    req = build_request(action, base_url, auth, args)
    if not str(req["url"]).startswith(("http://", "https://")):
        return {"error": "url must be http(s)"}
    if egress_ok is not None and not egress_ok(req["url"]):
        return {"error": "blocked: target resolves to an internal/private address"}
    res = http_fn(req)
    if "error" in res:
        return res
    body = res.get("body")
    if isinstance(body, (bytes, bytearray)):
        body = body.decode("utf-8", "replace")
    parsed: Any = body
    if isinstance(body, str):
        try:
            parsed = json.loads(body)
        except Exception:  # noqa: BLE001
            parsed = body
    return {"status": res.get("status"), "data": _project(parsed, action.get("returns"))}


def register_connector(manifest: dict, auth: dict, registry: dict, schemas: dict,
                       http_fn: Callable[[dict], dict] = _default_http,
                       egress_ok: Callable[[str], bool] | None = None,
                       enabled: list | None = None, prefix: str = "conn") -> list:
    """Register each (enabled) action of a manifest as a conn_<slug>_<action> tool.
    Returns the tool keys registered (to append to the offered tool set)."""
    slug = manifest["slug"]
    base = manifest.get("base_url", "")
    keys: list = []
    for action in manifest.get("actions") or []:
        if enabled is not None and action["name"] not in enabled:
            continue
        key = f"{prefix}_{slug}_{action['name']}"
        sch = schema_for(action)
        sch["function"]["name"] = key  # the tool the LLM calls IS the namespaced key
        schemas[key] = sch

        def _make(a: dict) -> Callable[[dict], dict]:
            return lambda args: call_action(a, base, auth, args, http_fn, egress_ok)

        registry[key] = _make(action)
        keys.append(key)
    return keys
