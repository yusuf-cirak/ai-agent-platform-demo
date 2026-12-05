"""LLM access via the LiteLLM proxy (OpenAI-compatible), with a mock fallback.

All LLM + embedding traffic goes through the LiteLLM proxy in production so
token/cost/latency are logged centrally and prompts can be gated. Faz 1 runs
with MockLLM (deterministic, no key) so the loop/event schema can be proven.
"""

from __future__ import annotations

import json
import os
import urllib.request
from dataclasses import dataclass, field
from typing import Any, Protocol


@dataclass
class ModelCredential:
    model: str = ""
    api_key: str = ""
    api_base: str = ""


_MODEL_CRED = ModelCredential()


def model_cred_from_env() -> "ModelCredential":
    """Parse the structured MODEL_CRED env (JSON) into the one credential used for every LLM call."""
    raw = os.environ.get("MODEL_CRED", "")
    if not raw:
        return ModelCredential()
    try:
        d = json.loads(raw)
        return ModelCredential(model=d.get("model", ""), api_key=d.get("api_key", ""), api_base=d.get("api_base", ""))
    except Exception:  # noqa: BLE001
        return ModelCredential()


def set_model_cred(cred: "ModelCredential") -> None:
    global _MODEL_CRED
    _MODEL_CRED = cred


# Per-agent reasoning effort ("" = provider default), applied to every LLM call of the session.
_REASONING_EFFORT = ""


def set_reasoning_effort(effort: str) -> None:
    global _REASONING_EFFORT
    _REASONING_EFFORT = effort or ""


def cred_extra_body(cred: "ModelCredential") -> dict:
    """Per-request overrides LiteLLM reads from the body: provider api_key / api_base.
    Empty when platform-default (worker keeps today's behavior)."""
    eb: dict = {}
    if cred.api_key:
        eb["api_key"] = cred.api_key
    if cred.api_base:
        eb["api_base"] = cred.api_base
    return eb


@dataclass
class Step:
    description: str
    tool: str | None = None
    args: dict[str, Any] = field(default_factory=dict)


@dataclass
class Plan:
    steps: list[Step]


class LLM(Protocol):
    def make_plan(self, task: str) -> Plan: ...
    def embed(self, text: str) -> list[float]: ...


class MockLLM:
    """Deterministic plan — no network, no key. ponytail: enough to drive the loop."""

    def make_plan(self, task: str) -> Plan:
        return Plan(steps=[
            Step(description=f"Understand task: {task}"),
            Step(description="Look up relevant context", tool="search", args={"query": task}),
            Step(description="Compute an answer", tool="calc", args={"expr": "1+1"}),
            Step(description="Summarize result"),
        ])

    def embed(self, text: str) -> list[float]:
        # ponytail: cheap deterministic pseudo-embedding for Faz1; real vectors via proxy in Faz6.
        h = [0.0] * 16
        for i, ch in enumerate(text):
            h[i % 16] += (ord(ch) % 17) / 17.0
        return h


class ProxyLLM:
    """Talks to the LiteLLM proxy. Used once a key/proxy is wired (Faz 6+)."""

    def __init__(self, base_url: str | None = None, model: str | None = None) -> None:
        self.base_url = (base_url or os.environ["LITELLM_URL"]).rstrip("/")
        self.model = model or os.environ.get("LLM_MODEL", "gpt-4o-mini")
        self.api_key = os.environ.get("LITELLM_API_KEY", "sk-noauth")

    def _post(self, path: str, body: dict[str, Any]) -> dict[str, Any]:
        req = urllib.request.Request(
            f"{self.base_url}{path}",
            data=json.dumps(body).encode(),
            headers={"Content-Type": "application/json", "Authorization": f"Bearer {self.api_key}"},
            method="POST",
        )
        with urllib.request.urlopen(req, timeout=60) as r:  # noqa: S310 (trusted proxy URL)
            return json.loads(r.read())

    def make_plan(self, task: str) -> Plan:
        resp = self._post("/chat/completions", {
            "model": self.model,
            "response_format": {"type": "json_object"},
            "messages": [
                {"role": "system", "content": (
                    "Return ONLY JSON: {\"steps\":[{\"description\":str,"
                    "\"tool\":str|null,\"args\":object}]}. Tools: search, calc."
                )},
                {"role": "user", "content": task},
            ],
        })
        data = json.loads(resp["choices"][0]["message"]["content"])
        return Plan(steps=[Step(**s) for s in data["steps"]])

    def embed(self, text: str) -> list[float]:
        body = {"model": os.environ.get("EMBED_MODEL", "text-embedding-3-small"), "input": text}
        dim = os.environ.get("EMBED_DIM")
        if dim:  # pin output dims (Gemini defaults to 3072; must match the pgvector column)
            body["dimensions"] = int(dim)
        resp = self._post("/embeddings", body)
        return resp["data"][0]["embedding"]


def default_llm() -> LLM:
    return ProxyLLM() if os.environ.get("LITELLM_URL") else MockLLM()


def openai_client():
    """OpenAI SDK client pointed at the LiteLLM proxy (100+ models behind it).
    Returns None when no proxy is configured -> worker falls back to MockLLM."""
    url = os.environ.get("LITELLM_URL")
    if not url:
        return None
    from openai import OpenAI  # lazy: mock path needs no openai
    return OpenAI(base_url=url, api_key=os.environ.get("LITELLM_API_KEY", "sk-noauth"))


def _retryable() -> tuple:
    try:
        from openai import APIConnectionError, APITimeoutError, InternalServerError, RateLimitError
        return (RateLimitError, APITimeoutError, InternalServerError, APIConnectionError)
    except Exception:  # noqa: BLE001
        return ()


def _mark_cache(messages: list[dict]) -> list[dict]:
    """Add prompt-cache breakpoints on the stable prefix (system messages). LiteLLM
    forwards cache_control to Anthropic; OpenAI auto-caches; providers that don't
    support it ignore the marker. Off via LLM_CACHE=0."""
    if os.environ.get("LLM_CACHE", "1") != "1":
        return messages
    out = []
    for m in messages:
        if m.get("role") == "system" and isinstance(m.get("content"), str):
            out.append({"role": "system", "content": [
                {"type": "text", "text": m["content"], "cache_control": {"type": "ephemeral"}}]})
        else:
            out.append(m)
    return out


def _stream_once(client, model, messages, tools, on_delta, extra_body=None) -> dict:
    resp = client.chat.completions.create(
        model=model, messages=messages, tools=tools,
        stream=True, stream_options={"include_usage": True},
        extra_body=extra_body or {})
    content = ""
    tcs: dict[int, dict] = {}
    usage: dict = {}
    served = ""
    for chunk in resp:
        # The real model LiteLLM routed to (differs from `model` for group aliases like `auto`);
        # the CP prices budget spend by it so no static alias table can be undercounted.
        if getattr(chunk, "model", None):
            served = chunk.model
        u = getattr(chunk, "usage", None)
        if u:
            usage = {"prompt_tokens": u.prompt_tokens, "completion_tokens": u.completion_tokens,
                     "total_tokens": u.total_tokens}
        # Best-effort: LiteLLM attaches the real per-call cost to the final chunk's
        # _hidden_params. If present, the CP prefers it over its token price table (any model);
        # if absent, cost falls back to the table (no regression).
        hp = getattr(chunk, "_hidden_params", None)
        if isinstance(hp, dict) and hp.get("response_cost"):
            try:
                usage["response_cost"] = float(hp["response_cost"])
            except (TypeError, ValueError):
                pass
        if not chunk.choices:
            continue
        d = chunk.choices[0].delta
        if getattr(d, "content", None):
            content += d.content
            if on_delta:
                on_delta(d.content)
        for tc in (getattr(d, "tool_calls", None) or []):
            slot = tcs.setdefault(tc.index, {"id": "", "name": "", "arguments": ""})
            if tc.id:
                slot["id"] = tc.id
            if tc.function and tc.function.name:
                slot["name"] = tc.function.name
            if tc.function and tc.function.arguments:
                slot["arguments"] += tc.function.arguments
    if served and usage:
        usage["served_model"] = served
    return {"content": content, "tool_calls": [tcs[i] for i in sorted(tcs)], "usage": usage}


def complete(client, model: str, messages: list[dict], tools, *, on_delta=None) -> dict:
    """One LLM turn: streaming + prompt caching + retries with backoff + model fallback.
    Returns {content, tool_calls:[{id,name,arguments}], usage}. Fallback models come from
    FALLBACK_MODELS (comma-separated); retries from LLM_MAX_RETRIES (default 3)."""
    import time

    models = [model] + [m.strip() for m in os.environ.get("FALLBACK_MODELS", "").split(",") if m.strip()]
    max_retries = int(os.environ.get("LLM_MAX_RETRIES", "3"))
    msgs = _mark_cache(messages)
    transient = _retryable()
    last_err: Exception | None = None
    for m in models:
        # Apply the workspace BYOK credential ONLY to the primary model. A fallback model is
        # a different (platform-keyed) provider — never transmit the workspace's provider key
        # to it (would leak e.g. a Groq key to Gemini).
        eb = cred_extra_body(_MODEL_CRED) if m == models[0] else {}
        if _REASONING_EFFORT:  # sent in the body so it works with any OpenAI SDK version
            eb["reasoning_effort"] = _REASONING_EFFORT
        for attempt in range(max_retries + 1):
            try:
                return _stream_once(client, m, msgs, tools or None, on_delta, extra_body=eb)
            except transient as e:  # rate limit / 5xx / timeout -> backoff + retry
                last_err = e
                time.sleep(min(2 ** attempt, 8))
            except Exception as e:  # noqa: BLE001  -- non-transient -> try the next model
                last_err = e
                break
    raise last_err if last_err else RuntimeError("LLM call failed")

