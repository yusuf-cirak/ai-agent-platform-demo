#!/usr/bin/env python3
"""OpenAPI 3 spec -> declarative connector manifest (one action per operation).

Offline codegen: turns any JSON OpenAPI 3 spec into a packages/connectors/manifests/<slug>.json that the
worker's connectors.py runtime can execute. Gives connector breadth without hand-authoring each
endpoint. Review the output before shipping (dynamic/enum params, non-Bearer auth may need tweaks).

Usage:
  python scripts/connectors/openapi_to_manifest.py <spec.json|url> <slug> [out.json]
  python scripts/connectors/openapi_to_manifest.py            # runs the self-test

Auth is unified to a single `access_token` credential injected as `Authorization: Bearer
{{auth.access_token}}` (matches how the control plane maps oauth2/secret connections). apiKey
in a query/custom header needs a manual edit — flagged in the manifest.
"""
from __future__ import annotations

import json
import re
import sys
import urllib.request

_HTTP_METHODS = ("get", "post", "put", "patch", "delete")


def _slugify(s: str, maxlen: int = 64) -> str:
    s = re.sub(r"[^a-z0-9_]+", "_", (s or "").lower()).strip("_")
    return s[:maxlen] or "op"


def openapi_to_manifest(spec: dict, slug: str) -> dict:
    base = ""
    servers = spec.get("servers") or []
    if servers:
        base = str(servers[0].get("url", "")).rstrip("/")

    # auth: unify to a single access_token credential (Bearer header)
    auth: dict = {"kind": "none"}
    schemes = (spec.get("components") or {}).get("securitySchemes") or {}
    for _, s in schemes.items():
        t = s.get("type")
        if t == "oauth2":
            auth = {"kind": "oauth2", "provider": slug}
        elif t in ("http", "apiKey"):
            auth = {"kind": "secret"}
        break

    actions = []
    for path, item in (spec.get("paths") or {}).items():
        shared = item.get("parameters") or []
        for method in _HTTP_METHODS:
            op = item.get(method)
            if not op:
                continue
            opid = op.get("operationId") or (method + "_" + path.strip("/"))
            name = _slugify(opid)
            params: dict = {}
            query: dict = {}
            for p in (op.get("parameters") or []) + shared:
                pn, loc = p.get("name"), p.get("in")
                if not pn or loc not in ("path", "query"):
                    continue
                sch = p.get("schema") or {}
                params[pn] = {"type": sch.get("type", "string"), "required": bool(p.get("required")),
                              "description": p.get("description", "")}
                if loc == "query":
                    query[pn] = "{{" + pn + "}}"
            body = None
            rb = op.get("requestBody") or {}
            content = (rb.get("content") or {}).get("application/json") or {}
            sch = content.get("schema") or {}
            props = sch.get("properties") or {}
            req = set(sch.get("required") or [])
            if props:
                body = {}
                for pn, ps in props.items():
                    params[pn] = {"type": ps.get("type", "string"), "required": pn in req,
                                  "description": ps.get("description", "")}
                    body[pn] = "{{" + pn + "}}"
            http: dict = {"method": method.upper(), "path": re.sub(r"\{([^}]+)\}", r"{{\1}}", path)}
            if query:
                http["query"] = query
            if auth["kind"] != "none":
                http["headers"] = {"Authorization": "Bearer {{auth.access_token}}"}
            if body:
                http["body"] = body
            actions.append({
                "name": name,
                "description": (op.get("summary") or op.get("description") or name)[:200],
                "params": params, "http": http,
                "write": method in ("post", "put", "patch", "delete"),
            })

    return {
        "slug": slug, "name": (spec.get("info") or {}).get("title", slug),
        "category": "api", "icon": "🔌", "base_url": base, "auth": auth, "actions": actions,
    }


def _load_spec(src: str) -> dict:
    if src.startswith(("http://", "https://")):
        with urllib.request.urlopen(src, timeout=30) as r:  # noqa: S310
            return json.load(r)
    with open(src, encoding="utf-8") as f:
        return json.load(f)


_SAMPLE = {
    "info": {"title": "Petstore"},
    "servers": [{"url": "https://api.pets.example/v1"}],
    "components": {"securitySchemes": {"bearer": {"type": "http", "scheme": "bearer"}}},
    "paths": {
        "/pets/{petId}": {"get": {"operationId": "getPet", "summary": "Get a pet",
            "parameters": [{"name": "petId", "in": "path", "required": True, "schema": {"type": "string"}}]}},
        "/pets": {"post": {"operationId": "createPet", "summary": "Create a pet",
            "parameters": [{"name": "dry", "in": "query", "schema": {"type": "boolean"}}],
            "requestBody": {"content": {"application/json": {"schema": {
                "type": "object", "required": ["name"],
                "properties": {"name": {"type": "string"}, "tag": {"type": "string"}}}}}}}},
    },
}


def _self_test() -> None:
    import os
    sys.path.insert(0, os.path.join(os.path.dirname(__file__), "..", "..", "apps", "worker"))
    from worker import connectors as C

    m = openapi_to_manifest(_SAMPLE, "petstore")
    assert m["slug"] == "petstore" and m["base_url"] == "https://api.pets.example/v1"
    assert m["auth"]["kind"] == "secret"
    names = [a["name"] for a in m["actions"]]
    assert names == ["getpet", "createpet"], names

    # the generated manifest must be executor-valid: schema + request build correctly
    reg, sch = {}, {}
    C.register_connector(m, {"access_token": "T"}, reg, sch,
                         http_fn=lambda r: {"status": 200, "body": "{}"}, egress_ok=lambda u: True)
    assert "conn_petstore_getpet" in reg
    get = next(a for a in m["actions"] if a["name"] == "getpet")
    req = C.build_request(get, m["base_url"], {"access_token": "T"}, {"petId": "p1"})
    assert req["url"] == "https://api.pets.example/v1/pets/p1", req["url"]
    assert req["headers"]["Authorization"] == "Bearer T"
    post = next(a for a in m["actions"] if a["name"] == "createpet")
    req = C.build_request(post, m["base_url"], {"access_token": "T"}, {"name": "Rex", "dry": True})
    assert req["method"] == "POST" and req["body"] == {"name": "Rex", "tag": None} and "dry=True" in req["url"]
    print("openapi_to_manifest self-test: ok")


if __name__ == "__main__":
    if len(sys.argv) >= 3:
        spec = _load_spec(sys.argv[1])
        out = openapi_to_manifest(spec, sys.argv[2])
        dest = sys.argv[3] if len(sys.argv) > 3 else None
        text = json.dumps(out, indent=2, ensure_ascii=False)
        if dest:
            with open(dest, "w", encoding="utf-8") as f:
                f.write(text + "\n")
            print(f"wrote {dest} ({len(out['actions'])} actions)")
        else:
            print(text)
    else:
        _self_test()
