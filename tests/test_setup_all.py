from backend.setup_all import (
    _write_env_key,
    env_has_key,
    find_umi_engines,
    looks_like_vosk_model,
)


def test_env_key_detection_and_update(tmp_path):
    path = tmp_path / ".env"
    path.write_text(
        "ANTHROPIC_AUTH_TOKEN=sk-your-deepseek-key\n", encoding="utf-8"
    )
    assert env_has_key(path) is False

    _write_env_key(path, "sk-real-test")
    assert env_has_key(path) is True
    assert "sk-real-test" in path.read_text(encoding="utf-8")
    assert "sk-your-deepseek-key" not in path.read_text(encoding="utf-8")


def test_find_umi_engine_plugin(tmp_path):
    plugin = (
        tmp_path
        / "Umi-OCR_Paddle"
        / "UmiOCR-data"
        / "plugins"
        / "win7_x64_PaddleOCR-json"
    )
    plugin.mkdir(parents=True)
    (plugin / "PaddleOCR-json.exe").write_bytes(b"")

    found = find_umi_engines([tmp_path])

    assert found["paddle"] == plugin


def test_vosk_model_structure_detection(tmp_path):
    model = tmp_path / "vosk-model-small-cn-0.22"
    (model / "am").mkdir(parents=True)
    (model / "conf").mkdir()

    assert looks_like_vosk_model(model) is True
    assert looks_like_vosk_model(tmp_path / "missing") is False
