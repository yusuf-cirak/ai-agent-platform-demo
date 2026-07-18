import os
import sys

sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), ".."))
from worker import connectors as C  # noqa: E402

SLACK = {
    "slug": "slack",
    "base_url": "https://slack.com/api",
    "auth": {"kind": "oauth2", "provider": "slack"},
    "actions": [{
        "name": "send_message",
        "description": "Post a message to a channel.",
        "params": {
            "channel": {"type": "string", "required": True, "description": "Channel id"},
            "text": {"type": "string", "required": True},
        },
        "http": {
            "method": "POST",
            "path": "/chat.postMessage",
            "headers": {"Authorization": "Bearer {{auth.access_token}}"},
            "body": {"channel": "{{channel}}", "text": "{{text}}"},
        },
        "returns": {"path": "$.message.ts"},
        "write": True,
    }],
}

GENERIC = {
    "slug": "http", "base_url": "",
    "auth": {"kind": "none"},
    "actions": [{
        "name": "request", "description": "Arbitrary HTTP.",
        "params": {"url": {"type": "string", "required": True}, "method": {"type": "string"}},
        "http": {"method": "{{method}}", "url": "{{url}}", "headers": "{{headers}}", "body": "{{body}}"},
    }],
}


def test_schema():
    s = C.schema_for(SLACK["actions"][0])
    fn = s["function"]
    assert s["type"] == "function"
    assert fn["parameters"]["required"] == ["channel", "text"]
    assert fn["parameters"]["properties"]["channel"]["type"] == "string"


def test_render_whole_and_interpolate():
    ctx = {"auth": {"access_token": "xoxb-1"}, "n": 5, "text": "hi"}
    assert C.render("{{auth.access_token}}", ctx) == "xoxb-1"      # interpolation → str
    assert C.render("{{n}}", ctx) == 5                              # whole-value → raw type
    assert C.render("Bearer {{auth.access_token}}", ctx) == "Bearer xoxb-1"
    assert C.render({"channel": "{{text}}"}, ctx) == {"channel": "hi"}


def test_build_request_slack():
    req = C.build_request(SLACK["actions"][0], SLACK["base_url"],
                          {"access_token": "xoxb-1"}, {"channel": "C1", "text": "yo"})
    assert req["method"] == "POST"
    assert req["url"] == "https://slack.com/api/chat.postMessage"
    assert req["headers"]["Authorization"] == "Bearer xoxb-1"
    assert req["body"] == {"channel": "C1", "text": "yo"}


def test_build_request_generic_url():
    req = C.build_request(GENERIC["actions"][0], "", {}, {"url": "https://api.x.com/v1/ping", "method": "GET"})
    assert req["url"] == "https://api.x.com/v1/ping" and req["method"] == "GET"


def test_missing_required():
    out = C.call_action(SLACK["actions"][0], SLACK["base_url"], {"access_token": "t"},
                        {"channel": "C1"}, http_fn=lambda r: {}, egress_ok=lambda u: True)
    assert "missing required" in out["error"]


def test_call_action_projects_and_guards():
    calls = {}

    def fake_http(req):
        calls["req"] = req
        return {"status": 200, "body": '{"ok":true,"message":{"ts":"123.45"}}'}

    out = C.call_action(SLACK["actions"][0], SLACK["base_url"], {"access_token": "t"},
                        {"channel": "C1", "text": "yo"}, http_fn=fake_http, egress_ok=lambda u: True)
    assert out["status"] == 200 and out["data"] == "123.45"       # returns.path projection
    assert calls["req"]["url"].endswith("/chat.postMessage")

    blocked = C.call_action(SLACK["actions"][0], SLACK["base_url"], {"access_token": "t"},
                            {"channel": "C1", "text": "yo"}, http_fn=fake_http, egress_ok=lambda u: False)
    assert "blocked" in blocked["error"]


def test_register_connector():
    reg, sch = {}, {}
    names = C.register_connector(SLACK, {"access_token": "t"}, reg, sch,
                                 http_fn=lambda r: {"status": 200, "body": "{}"}, egress_ok=lambda u: True)
    assert names == ["conn_slack_send_message"]
    assert "conn_slack_send_message" in reg and callable(reg["conn_slack_send_message"])
    assert sch["conn_slack_send_message"]["function"]["name"] == "conn_slack_send_message"


def test_load_manifest_rejects_traversal():
    assert C.load_manifest("slack") is not None                # valid slug loads
    for bad in ["../../../etc/passwd", "../secrets", "a/b", "..", "SLACK", "x;rm", ""]:
        assert C.load_manifest(bad) is None, bad               # traversal / bad slug → None


if __name__ == "__main__":
    for name, fn in list(globals().items()):
        if name.startswith("test_") and callable(fn):
            fn()
    print("ok")
