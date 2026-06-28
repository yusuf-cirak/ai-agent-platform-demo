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

