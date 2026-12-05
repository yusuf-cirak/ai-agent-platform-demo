"""Tool search: with many tools, connector schemas are held back and loaded on demand."""

from __future__ import annotations

import json
import os
import sys

sys.path.insert(0, os.path.dirname(os.path.dirname(os.path.abspath(__file__))))

import pytest  # noqa: E402

from worker import loop, permission, tools  # noqa: E402
from worker.events import CallbackSink  # noqa: E402

CONN = {f"conn_{svc}_{act}": f"{act.replace('_', ' ')} in {svc}"
        for svc in ("slack", "github", "jira") for act in ("list_items", "create_item", "delete_item")}


@pytest.fixture(autouse=True)
def _conn_tools(monkeypatch):
    for name, desc in CONN.items():
        monkeypatch.setitem(tools.REGISTRY, name, lambda a, n=name: {"called": n})
        monkeypatch.setitem(tools.SCHEMAS, name, {"type": "function", "function": {
            "name": name, "description": desc, "parameters": {"type": "object", "properties": {}}}})
    monkeypatch.delitem(tools.REGISTRY, "tool_search", raising=False)
    monkeypatch.delitem(tools.SCHEMAS, "tool_search", raising=False)


def test_below_threshold_everything_is_sent():
    ts = tools.ToolSearch(["calc", *CONN], threshold=30)
    assert ts.deferred == [] and "tool_search" not in ts.active and set(CONN) <= set(ts.active)


def test_above_threshold_defers_connectors_and_search_activates():
    ts = tools.ToolSearch(["calc", "bash", *CONN], threshold=5)
    assert ts.active == ["calc", "bash", "tool_search"] and len(ts.deferred) == 9
    assert "slack" in tools.SCHEMAS["tool_search"]["function"]["description"]
    out = ts.search({"query": "create github"})
    assert out["tools"][0]["name"] == "conn_github_create_item"          # best match first
    assert "conn_github_create_item" in ts.active and "conn_slack_delete_item" not in ts.active
    assert ts.search({"query": "zzz"})["tools"] == []
    assert permission.is_read_only("tool_search")


def test_loop_sends_small_schema_set_until_searched(monkeypatch):
    sent = []

    def fake_complete(client, model, messages, schemas, *, on_delta=None, **_):
        sent.append([s["function"]["name"] for s in schemas])
        call = lambda name, args: {"content": "", "usage": {}, "tool_calls": [  # noqa: E731
            {"id": f"c{len(sent)}", "name": name, "arguments": json.dumps(args)}]}
        if len(sent) == 1:
            return call("tool_search", {"query": "slack list"})
        if len(sent) == 2:
            return call("conn_jira_delete_item", {})   # deferred tool called without searching
        return {"content": "done", "tool_calls": [], "usage": {}}

    monkeypatch.setattr(loop, "complete", fake_complete)
    status = loop.run("t", session_id="s", work_id="w", sink=CallbackSink(lambda e: None), model="m",
                      tool_names=["calc", *CONN], client=object(), tool_search_threshold=5)
    assert status == "completed"
    assert not any(n.startswith("conn_") for n in sent[0]) and "tool_search" in sent[0]
    assert "conn_slack_list_items" in sent[1] and "conn_jira_delete_item" not in sent[1]
    assert "conn_jira_delete_item" in sent[2]
    assert len(sent[2]) < len(CONN) + 4   # still far from "every schema"
