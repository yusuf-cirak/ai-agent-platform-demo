"""Headless-browser tool for pages that need JavaScript or interaction.

OPTIONAL: needs the `playwright` package and a Chromium build (`playwright install chromium`);
neither is in requirements.txt / the default image. Without them the tool is not offered and
returns a clear error if called.

Egress: the SSRF guard is applied to the start URL AND to every request the page makes
(navigations, redirects, subresources, XHR/fetch) via request interception. Service workers
are blocked and WebSockets closed, since neither goes through interception.
shortcut: the guard resolves DNS itself, so a DNS-rebinding TOCTOU window remains — pair with
the worker NetworkPolicy for hard isolation.
"""

from __future__ import annotations

import importlib.util
from typing import Any

from . import guard

_MAX_STEPS = 20


def available() -> bool:
    return importlib.util.find_spec("playwright") is not None


def _allowed(url: str, cache: dict[str, bool] | None = None) -> bool:
    """http(s) to a public address only. Inline data:/blob:/about: never touch the network."""
    if url.startswith(("data:", "blob:", "about:")):
        return True
    if not url.startswith(("http://", "https://")):
        return False  # file:, ftp:, chrome:, view-source:, ...
    if cache is None:
        return guard.egress_allowed(url, "HTTP_ALLOW_PRIVATE")
    host = url.split("/", 3)[2]
    if host not in cache:
        cache[host] = guard.egress_allowed(url, "HTTP_ALLOW_PRIVATE")
    return cache[host]


def _tool_browser(args: dict[str, Any]) -> Any:
    url = str(args.get("url", ""))
    if not available():
        return {"error": "browser tool unavailable: the optional 'playwright' package (and Chromium) is not installed"}
    if not url.startswith(("http://", "https://")) or not _allowed(url):
        return {"error": "blocked: url must be http(s) and must not resolve to an internal/private address"}
    from playwright.sync_api import sync_playwright  # lazy: optional dependency

    hosts: dict[str, bool] = {}
    blocked: list[str] = []

    def gate(route) -> None:
        u = route.request.url
        if _allowed(u, hosts):
            route.continue_()
        else:
            blocked.append(u[:200])
            route.abort()

    try:
        with sync_playwright() as p:
            browser = p.chromium.launch(headless=True)
            try:
                ctx = browser.new_context(service_workers="block", accept_downloads=False)
                ctx.route("**/*", gate)
                if hasattr(ctx, "route_web_socket"):  # playwright >= 1.48
                    ctx.route_web_socket("**/*", lambda ws: ws.close())
                page = ctx.new_page()
                page.goto(url, timeout=30_000, wait_until="domcontentloaded")
                for s in (args.get("steps") or [])[:_MAX_STEPS]:
                    action, sel = s.get("action"), str(s.get("selector", ""))
                    if action == "click":
                        page.click(sel, timeout=10_000)
                    elif action == "fill":
                        page.fill(sel, str(s.get("text", "")), timeout=10_000)
                    elif action == "press":
                        page.press(sel or "body", str(s.get("key", "Enter")), timeout=10_000)
                    elif action == "wait":
                        page.wait_for_timeout(min(int(s.get("ms", 1000)), 10_000))
                    else:
                        return {"error": f"unknown step action {action!r} (use click | fill | press | wait)"}
                out = {"url": page.url, "title": page.title(), "text": page.inner_text("body")[:100_000]}
                if blocked:
                    out["blocked_requests"] = blocked[:20]
                return out
            finally:
                browser.close()
    except Exception as e:  # noqa: BLE001
        return {"error": str(e)[:500]}


SCHEMA = {"type": "function", "function": {
    "name": "browser",
    "description": "Open a page in a headless browser (runs JavaScript), optionally interact with it, and "
                   "return the visible text. Prefer web_fetch for static pages. Side-effecting when steps "
                   "click or submit.",
    "parameters": {"type": "object", "properties": {
        "url": {"type": "string"},
        "steps": {"type": "array", "description": "optional actions after load, run in order", "items": {
            "type": "object", "properties": {
                "action": {"type": "string", "enum": ["click", "fill", "press", "wait"]},
                "selector": {"type": "string", "description": "CSS selector (click/fill/press)"},
                "text": {"type": "string", "description": "fill: text to type"},
                "key": {"type": "string", "description": "press: key name, e.g. Enter"},
                "ms": {"type": "integer", "description": "wait: milliseconds (max 10000)"}},
            "required": ["action"]}}},
        "required": ["url"]}}}
