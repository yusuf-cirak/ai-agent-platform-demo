"""scripts/stub_openai.py must speak what the worker's LLM client actually sends: streaming
requests, a system message made of content parts (prompt-cache marker), list user content."""

from __future__ import annotations

import os
import sys

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..", "..", "scripts"))

import json  # noqa: E402
import threading  # noqa: E402
from http.server import HTTPServer  # noqa: E402

import pytest  # noqa: E402

pytest.importorskip("openai")
import stub_openai  # noqa: E402

from worker import llm, tools  # noqa: E402


@pytest.fixture()
def client(monkeypatch):
    srv = HTTPServer(("127.0.0.1", 0), stub_openai.Handler)
    threading.Thread(target=srv.serve_forever, daemon=True).start()
    monkeypatch.setenv("LITELLM_URL", f"http://127.0.0.1:{srv.server_port}")
    yield llm.openai_client()
    srv.shutdown()
    srv.server_close()


def test_worker_llm_client_runs_a_tool_turn_against_the_stub(client):
    msgs = [{"role": "system", "content": "You are an agent"},  # complete() turns this into parts
            {"role": "user", "content": [{"type": "text", "text": "compute it"}]}]
    out = llm.complete(client, "stub", msgs, tools.schemas_for(["calc"]))
    assert out["tool_calls"][0]["name"] == "calc"
    assert json.loads(out["tool_calls"][0]["arguments"]) == {"expr": "6*7"}
    msgs += [{"role": "assistant", "content": "", "tool_calls": [
                {"id": "call_1", "type": "function", "function": {"name": "calc", "arguments": "{}"}}]},
             {"role": "tool", "tool_call_id": "call_1", "content": '{"value": 42}'}]
    out = llm.complete(client, "stub", msgs, tools.schemas_for(["calc"]))
    assert "42" in out["content"] and not out["tool_calls"]
    assert out["usage"]["total_tokens"] == 28


def test_planner_prompt_as_content_parts(client):
    out = llm.complete(client, "stub", [
        {"role": "system", "content": "You are a project planner"},
        {"role": "user", "content": "AGENTS:\n- bob: helper\nGOAL: ship it"}], None)
    assert json.loads(out["content"])["tasks"][0]["agent"] == "bob"
