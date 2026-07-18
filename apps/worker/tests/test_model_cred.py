import os, sys, json
sys.path.insert(0, os.path.join(os.path.dirname(__file__), ".."))
from worker.llm import model_cred_from_env, cred_extra_body, ModelCredential


def test_cred_with_key():
    os.environ["MODEL_CRED"] = json.dumps({"model": "cerebras", "api_key": "k1", "api_base": ""})
    c = model_cred_from_env()
    assert c.model == "cerebras" and c.api_key == "k1"
    eb = cred_extra_body(c)
    assert eb["api_key"] == "k1" and "api_base" not in eb


def test_cred_keyless_with_base():
    os.environ["MODEL_CRED"] = json.dumps({"model": "pollinations", "api_key": "", "api_base": "https://text.pollinations.ai/openai"})
    c = model_cred_from_env()
    eb = cred_extra_body(c)
    assert "api_key" not in eb and eb["api_base"].endswith("/openai")


def test_cred_absent():
    os.environ.pop("MODEL_CRED", None)
    c = model_cred_from_env()
    assert c.model == "" and c.api_key == ""
    assert cred_extra_body(c) == {}


if __name__ == "__main__":
    test_cred_with_key(); test_cred_keyless_with_base(); test_cred_absent()
    print("ok")
