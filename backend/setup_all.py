"""一键环境配置：.env、私有 OCR 引擎、Vosk 中文模型。

`setup.bat` 会先安装 requirements，然后调用本模块。模块也支持：

    python -m backend.setup_all --check
    python -m backend.setup_all --skip-vosk
    python -m backend.setup_all --vosk-zip D:/vosk-model-small-cn-0.22.zip
"""
from __future__ import annotations

import argparse
import getpass
import hashlib
import importlib.util
import os
import shutil
import sys
import urllib.request
import zipfile
from pathlib import Path

from .config import ROOT_DIR, configure_stdio
from .local_ocr import DEFAULT_PADDLE_DIR, DEFAULT_RAPID_DIR
from .setup_local_ocr import _has_engine, copy_engine

VOSK_MODEL_NAME = "vosk-model-small-cn-0.22"
VOSK_URL = (
    "https://alphacephei.com/vosk/models/"
    "vosk-model-small-cn-0.22.zip"
)
# 与 amc/internal/assets.VoskModelSHA256 一致：官方模型包的固定摘要。
# 没有它，一条被投毒的下载（或中间人）就能把任意模型塞进 models/。
VOSK_MODEL_SHA256 = "3af8b0e7e0f835ae9d414ce5df580237a3cfb08d586c9fbbb0f7ff29ad5b14ba"
VOSK_MODEL_DIR = ROOT_DIR / "models" / VOSK_MODEL_NAME
MODELS_DIR = ROOT_DIR / "models"
ENV_PATH = ROOT_DIR / ".env"
ENV_EXAMPLE = ROOT_DIR / ".env.example"
TOKEN_LINE = "ANTHROPIC_AUTH_TOKEN"
PLACEHOLDER = "sk-your-deepseek-key"
DEPENDENCIES = ("PyQt6", "dotenv", "vosk", "soundcard", "numpy", "pypdf")
OCR_TARGETS = {
    "paddle": DEFAULT_PADDLE_DIR,
    "rapid": DEFAULT_RAPID_DIR,
}
OCR_PLUGIN_NAMES = {
    "paddle": "win7_x64_PaddleOCR-json",
    "rapid": "win7_x64_RapidOCR-json",
}


def _read_env_value(path: Path, key: str) -> str:
    try:
        lines = path.read_text(encoding="utf-8", errors="replace").splitlines()
    except OSError:
        return ""
    for line in lines:
        stripped = line.strip()
        if stripped.startswith(f"{key}="):
            return stripped.split("=", 1)[1].strip()
    return ""


def env_has_key(path: Path = ENV_PATH) -> bool:
    value = _read_env_value(path, TOKEN_LINE)
    return bool(value and value != PLACEHOLDER)


def _write_env_key(path: Path, token: str) -> None:
    if path.exists():
        lines = path.read_text(
            encoding="utf-8", errors="replace"
        ).splitlines()
    else:
        lines = [
            "ANTHROPIC_BASE_URL=https://api.deepseek.com/anthropic",
            f"{TOKEN_LINE}={PLACEHOLDER}",
            "DEEPSEEK_MODEL=deepseek-flash",
        ]
    replaced = False
    output = []
    for line in lines:
        if line.strip().startswith(f"{TOKEN_LINE}="):
            output.append(f"{TOKEN_LINE}={token}")
            replaced = True
        else:
            output.append(line)
    if not replaced:
        output.append(f"{TOKEN_LINE}={token}")
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text("\n".join(output) + "\n", encoding="utf-8")


def ensure_env(interactive: bool = True) -> bool:
    if not ENV_PATH.exists():
        if ENV_EXAMPLE.exists():
            shutil.copyfile(ENV_EXAMPLE, ENV_PATH)
        else:
            _write_env_key(ENV_PATH, PLACEHOLDER)
    if env_has_key():
        print("[OK] .env 已配置 DeepSeek key")
        return True
    if not interactive:
        print("[WARN] .env 还是占位 key，请填入 ANTHROPIC_AUTH_TOKEN")
        return False
    print("\n还没有配置 DeepSeek API key。")
    print("可以现在输入（输入时不会显示），也可以稍后编辑 .env。")
    try:
        token = getpass.getpass("DeepSeek API key (sk-...): ").strip()
    except (EOFError, KeyboardInterrupt):
        token = ""
    if not token:
        print("[WARN] 跳过 key 配置；云端功能暂时不可用。")
        return False
    _write_env_key(ENV_PATH, token)
    print("[OK] 已写入 .env（不会打印 key）")
    return True


def _plugin_candidates(extra_roots=()):
    roots = [
        *extra_roots,
        Path("C:/Umi-OCR_Paddle"),
        Path("D:/Umi-OCR_Paddle"),
        Path("C:/Umi-OCR_Rapid"),
        Path("D:/Umi-OCR_Rapid"),
        Path("C:/Umi-OCR"),
        Path("D:/Umi-OCR"),
        Path.home() / "Downloads" / "Umi-OCR_Paddle",
        Path.home() / "Downloads" / "Umi-OCR_Rapid",
        Path.home() / "Desktop" / "Umi-OCR_Paddle",
        Path.home() / "Desktop" / "Umi-OCR_Rapid",
    ]
    for base in (Path.home() / "Downloads", Path.home() / "Desktop"):
        if base.is_dir():
            try:
                roots.extend(
                    child
                    for child in base.iterdir()
                    if child.is_dir() and "umi" in child.name.lower()
                )
            except OSError:
                pass
    for root in roots:
        if not root or not root.is_dir():
            continue
        roots_to_try = [root]
        roots_to_try.extend(
            child
            for child in root.iterdir()
            if child.is_dir() and child.name.startswith("Umi-OCR")
        )
        for candidate in roots_to_try:
            plugin_root = candidate / "UmiOCR-data" / "plugins"
            for engine, plugin_name in OCR_PLUGIN_NAMES.items():
                yield engine, plugin_root / plugin_name


def find_umi_engines(extra_roots=()) -> dict[str, Path]:
    found: dict[str, Path] = {}
    for engine, path in _plugin_candidates(extra_roots):
        if engine not in found and _has_engine(path, engine):
            found[engine] = path
    for engine, env_name in (
        ("paddle", "LOCAL_OCR_PADDLE_DIR"),
        ("rapid", "LOCAL_OCR_RAPID_DIR"),
    ):
        raw = os.getenv(env_name)
        if engine not in found and raw:
            path = Path(raw)
            if _has_engine(path, engine):
                found[engine] = path
    return found


def _copy_engine_if_needed(
    engine: str, source: Path, results: dict[str, str]
) -> None:
    target = OCR_TARGETS[engine]
    if _has_engine(target, engine):
        results[engine] = "已安装"
        return
    try:
        copy_engine(source, target, engine)
        results[engine] = f"已复制 ← {source}"
    except Exception as exc:
        results[engine] = f"复制失败：{exc}"


def ensure_ocr(interactive: bool = True) -> dict[str, str]:
    results: dict[str, str] = {}
    for engine, target in OCR_TARGETS.items():
        if _has_engine(target, engine):
            results[engine] = "已安装"

    missing = [engine for engine in OCR_TARGETS if engine not in results]
    if missing:
        found = find_umi_engines()
        for engine in missing:
            source = found.get(engine)
            if source is not None:
                _copy_engine_if_needed(engine, source, results)

    if interactive:
        for engine in ("paddle", "rapid"):
            if engine in results:
                continue
            if engine == "paddle":
                prompt = "PaddleOCR-json 插件目录（回车跳过）："
            else:
                prompt = "RapidOCR-json 插件目录（回车跳过）："
            try:
                raw = input(prompt).strip().strip('"').strip("'")
            except (EOFError, KeyboardInterrupt):
                raw = ""
            if not raw:
                continue
            path = Path(raw)
            if not _has_engine(path, engine):
                print(f"[WARN] {path} 下没有 {engine} 引擎 exe")
                continue
            _copy_engine_if_needed(engine, path, results)

    for engine in ("paddle", "rapid"):
        print(f"  OCR {engine}: {results.get(engine, '未安装（可稍后配置）')}")
    if not any(_has_engine(path, engine) for engine, path in OCR_TARGETS.items()):
        print(
            "[WARN] 没有私有 OCR 引擎；文本/PDF/复习/对话可用，屏幕读取暂不可用。"
        )
    return results


def looks_like_vosk_model(path: Path) -> bool:
    return (path / "am").is_dir() and (path / "conf").is_dir()


def _sha256_of(path: Path) -> str:
    digest = hashlib.sha256()
    with path.open("rb") as handle:
        for chunk in iter(lambda: handle.read(1024 * 1024), b""):
            digest.update(chunk)
    return digest.hexdigest()


def _verify_vosk_zip(zip_path: Path) -> bool:
    """核对模型包摘要。

    这里用「固定哈希」而不是「看起来像模型就行」：模型文件会被 vosk 直接加载，
    一条被投毒的下载（镜像站、中间人、被改过的本地包）不该被静默接受。
    """
    try:
        got = _sha256_of(zip_path)
    except OSError as exc:
        print(f"[WARN] 读取模型包失败：{exc}")
        return False
    if got.lower() != VOSK_MODEL_SHA256:
        print(f"[WARN] Vosk 模型包校验失败：期望 {VOSK_MODEL_SHA256}，实际 {got}")
        print("[WARN] 已拒绝安装该模型包（防供应链投毒）")
        return False
    return True


def _extract_vosk_zip(zip_path: Path) -> bool:
    target_root = MODELS_DIR
    target_root.mkdir(parents=True, exist_ok=True)
    try:
        with zipfile.ZipFile(zip_path) as archive:
            resolved_root = target_root.resolve()
            for member in archive.infolist():
                destination = (target_root / member.filename).resolve()
                # 前缀字符串比较会放过「models-evil/...」这类同前缀兄弟目录；
                # 必须按路径层级判断是否真的在 models/ 之内。
                try:
                    destination.relative_to(resolved_root)
                except ValueError:
                    raise ValueError(f"压缩包包含越界路径：{member.filename}")
            archive.extractall(target_root)
    except (OSError, zipfile.BadZipFile, ValueError) as exc:
        print(f"[WARN] 解压 Vosk 模型失败：{exc}")
        return False

    if not looks_like_vosk_model(VOSK_MODEL_DIR):
        # 兼容压缩包根目录不是预期名称的情况。
        for child in target_root.iterdir():
            if child.is_dir() and looks_like_vosk_model(child):
                if child != VOSK_MODEL_DIR:
                    if VOSK_MODEL_DIR.exists():
                        shutil.rmtree(VOSK_MODEL_DIR)
                    child.rename(VOSK_MODEL_DIR)
                break
    if looks_like_vosk_model(VOSK_MODEL_DIR):
        print(f"[OK] Vosk 模型已就绪：{VOSK_MODEL_DIR}")
        return True
    print("[WARN] 解压后没有找到 Vosk 模型目录结构")
    return False


def _download_vosk() -> bool:
    MODELS_DIR.mkdir(parents=True, exist_ok=True)
    zip_path = MODELS_DIR / f"{VOSK_MODEL_NAME}.zip"
    if not zip_path.exists():
        print(f"下载 Vosk 中文小模型：{VOSK_URL}")
        request = urllib.request.Request(
            VOSK_URL, headers={"User-Agent": "ai-memory-companion-setup"}
        )
        try:
            with urllib.request.urlopen(request, timeout=60) as response:
                total = int(response.headers.get("Content-Length", "0") or 0)
                downloaded = 0
                with zip_path.open("wb") as output:
                    while True:
                        chunk = response.read(1024 * 1024)
                        if not chunk:
                            break
                        output.write(chunk)
                        downloaded += len(chunk)
                        if total:
                            percent = downloaded * 100 // total
                            print(
                                f"\r  {percent:3d}% "
                                f"({downloaded // (1024*1024)} MB)",
                                end="",
                                flush=True,
                            )
                        else:
                            print(
                                f"\r  {downloaded // (1024*1024)} MB",
                                end="",
                                flush=True,
                            )
                print()
        except Exception as exc:
            print(f"\n[WARN] 下载 Vosk 模型失败：{exc}")
            try:
                zip_path.unlink(missing_ok=True)
            except OSError:
                pass
            print("可手动下载后重试：")
            print(f"  {VOSK_URL}")
            print(f"  保存到 {zip_path}")
            return False
    if not _verify_vosk_zip(zip_path):
        return False
    return _extract_vosk_zip(zip_path)


def ensure_vosk(
    *, zip_path: Path | None = None, interactive: bool = True
) -> bool:
    if looks_like_vosk_model(VOSK_MODEL_DIR):
        print(f"[OK] Vosk 模型已就绪：{VOSK_MODEL_DIR}")
        return True
    if zip_path is not None:
        if not zip_path.exists():
            print(f"[WARN] 指定的 Vosk zip 不存在：{zip_path}")
            return False
        # 手动指定的包同样要过摘要。_verify_vosk_zip 的存在意义就是拦住
        # 「被改过的本地包」，而这条分支此前直接解压，恰好绕过了它——
        # 也就是说攻击者只要把投毒包放到用户会手动指定的位置，就能跳过唯一一道校验。
        if not _verify_vosk_zip(zip_path):
            return False
        return _extract_vosk_zip(zip_path)
    if not interactive:
        print("[WARN] Vosk 模型未安装")
        return False
    return _download_vosk()


def dependency_status() -> dict[str, bool]:
    return {
        name: importlib.util.find_spec(name) is not None
        for name in DEPENDENCIES
    }


def print_status() -> None:
    deps = dependency_status()
    print("\n环境检查：")
    print(f"  Python: {sys.version.split()[0]}")
    missing = [name for name, ok in deps.items() if not ok]
    print(
        "  依赖: "
        + ("OK" if not missing else "缺少 " + ", ".join(missing))
    )
    print(f"  .env: {'OK' if env_has_key() else '缺少有效 ANTHROPIC_AUTH_TOKEN'}")
    for engine, path in OCR_TARGETS.items():
        state = "OK" if _has_engine(path, engine) else "缺失"
        print(f"  OCR {engine}: {state} ({path})")
    print(
        "  Vosk: "
        + (
            "OK"
            if looks_like_vosk_model(VOSK_MODEL_DIR)
            else f"缺失 ({VOSK_MODEL_DIR})"
        )
    )


def main(argv: list[str] | None = None) -> int:
    configure_stdio()
    parser = argparse.ArgumentParser(
        description="一键配置 .env、私有 OCR 和 Vosk 模型"
    )
    parser.add_argument("--check", action="store_true")
    parser.add_argument("--skip-env", action="store_true")
    parser.add_argument("--skip-ocr", action="store_true")
    parser.add_argument("--skip-vosk", action="store_true")
    parser.add_argument("--no-input", action="store_true")
    parser.add_argument(
        "--vosk-zip", type=Path, help="使用本地 Vosk 模型 zip"
    )
    args = parser.parse_args(argv)

    if args.check:
        print_status()
        return 0

    print("=== AI 记忆伙伴环境配置 ===")
    env_ok = True if args.skip_env else ensure_env(
        interactive=not args.no_input
    )
    if not args.skip_ocr:
        print("\n配置私有 OCR 引擎...")
        ensure_ocr(interactive=not args.no_input)
    if not args.skip_vosk:
        print("\n配置 Vosk 中文模型...")
        ensure_vosk(
            zip_path=args.vosk_zip,
            interactive=not args.no_input,
        )

    print_status()
    if not env_ok:
        print(
            "\n[WARN] .env 还没有有效 key；配置后云端整合/出题/对话才可用。"
        )
        return 1
    print("\n配置完成。可以运行 start.bat 或 start_center.bat。")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
