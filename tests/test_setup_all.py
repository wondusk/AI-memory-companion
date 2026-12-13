from backend.setup_all import (
    _verify_vosk_zip,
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


def test_vosk_zip_rejects_wrong_hash(tmp_path):
    """模型包必须固定哈希：一条被投毒的下载不能被静默接受。"""
    fake = tmp_path / "vosk.zip"
    fake.write_bytes(b"not the official model")
    assert _verify_vosk_zip(fake) is False


def test_extract_rejects_prefix_sibling_escape(tmp_path, monkeypatch):
    """`models-evil/` 这类同前缀兄弟目录不算「在 models/ 之内」。"""
    import zipfile

    from backend import setup_all

    models = tmp_path / "models"
    models.mkdir()
    monkeypatch.setattr(setup_all, "MODELS_DIR", models)
    monkeypatch.setattr(
        setup_all, "VOSK_MODEL_DIR", models / "vosk-model-small-cn-0.22"
    )

    evil = tmp_path / "evil.zip"
    with zipfile.ZipFile(evil, "w") as archive:
        archive.writestr("../models-evil/evil.txt", "pwned")

    assert setup_all._extract_vosk_zip(evil) is False
    assert not (tmp_path / "models-evil").exists()
