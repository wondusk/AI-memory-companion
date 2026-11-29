import pytest

from backend.llm import parse_json


def test_parses_plain_json():
    assert parse_json('{"decisions": []}') == {"decisions": []}


def test_parses_fenced_json():
    assert parse_json('```json\n{"a": 1}\n```') == {"a": 1}


def test_extracts_json_from_surrounding_prose():
    text = '好的，结果如下：\n{"candidates": [{"title": "x"}]}\n希望有帮助。'

    assert parse_json(text)["candidates"][0]["title"] == "x"


def test_handles_nested_structures_and_escaped_quotes():
    text = '{"a": [{"b": "含 \\" 引号"}]}'

    assert parse_json(text)["a"][0]["b"] == '含 " 引号'


def test_raises_when_no_json_present():
    with pytest.raises(ValueError):
        parse_json("没有 JSON")


def test_transient_network_error_is_retried(monkeypatch):
    import urllib.error

    from backend.config import LLMConfig
    from backend.llm import DeepSeekClient

    class FakeResponse:
        def __enter__(self):
            return self

        def __exit__(self, *args):
            return False

        def read(self):
            return b'{"content":[{"type":"text","text":"ok"}]}'

    calls = {"n": 0}

    def fake_urlopen(*args, **kwargs):
        calls["n"] += 1
        if calls["n"] == 1:
            raise urllib.error.URLError("SSL EOF")
        return FakeResponse()

    monkeypatch.setattr(
        "backend.llm.urllib.request.urlopen", fake_urlopen
    )
    client = DeepSeekClient(
        LLMConfig(api_key="x", base_url="https://example.invalid", model="m"),
        retries=2,
        retry_backoff=0,
    )

    assert client.complete("system", "user") == "ok"
    assert calls["n"] == 2


def test_network_error_exhausts_retries(monkeypatch):
    import urllib.error

    import pytest

    from backend.config import LLMConfig
    from backend.llm import DeepSeekClient, LLMError

    def fake_urlopen(*args, **kwargs):
        raise urllib.error.URLError("SSL EOF")

    monkeypatch.setattr(
        "backend.llm.urllib.request.urlopen", fake_urlopen
    )
    client = DeepSeekClient(
        LLMConfig(api_key="x", base_url="https://example.invalid", model="m"),
        retries=2,
        retry_backoff=0,
    )

    with pytest.raises(LLMError):
        client.complete("system", "user")
