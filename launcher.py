"""AI 记忆增强伙伴 · 启动器（也是打包后 exe 的模块分发入口）。

源码运行：
    python launcher.py                          # 打开菜单窗口
    python launcher.py --run desktop_pet        # 等价于 python -m backend.desktop_pet

打包成 exe 后，同一个 exe 既是菜单窗口，也是各子功能的入口：
    AI-Memory-Companion.exe
    AI-Memory-Companion.exe --run screen_capture --interval 2
"""
from __future__ import annotations

import os
import subprocess
import sys
from pathlib import Path

MODULES = {
    "desktop_pet": "桌宠",
    "control_center": "控制中心",
    "screen_capture": "屏幕读取",
    "audio_capture": "录音",
    "setup_all": "环境配置",
    "memory_chat": "记忆助手",
    "review_cli": "命令行复习",
}

DEFAULT_BASE_URL = "https://api.deepseek.com/anthropic"
DEFAULT_MODEL = "deepseek-flash"


# ---------------------------------------------------------------- DPAPI
# 用 Windows DPAPI（当前用户作用域）加密 API Key，避免明文落在 .env。
def _dpapi(data: bytes, protect: bool) -> bytes:
    import ctypes
    from ctypes import wintypes

    class DATA_BLOB(ctypes.Structure):
        _fields_ = [("cbData", wintypes.DWORD),
                    ("pbData", ctypes.POINTER(ctypes.c_char))]

    def _blob(b: bytes):
        buf = ctypes.create_string_buffer(b, len(b))
        return DATA_BLOB(len(b), ctypes.cast(buf, ctypes.POINTER(ctypes.c_char))), buf

    crypt32 = ctypes.windll.crypt32
    fn = crypt32.CryptProtectData if protect else crypt32.CryptUnprotectData
    bin_, _keep = _blob(data)
    bout = DATA_BLOB()
    if not fn(ctypes.byref(bin_), None, None, None, None, 0x1, ctypes.byref(bout)):
        raise OSError("DPAPI 调用失败")
    try:
        return ctypes.string_at(bout.pbData, bout.cbData)
    finally:
        ctypes.windll.kernel32.LocalFree(bout.pbData)


def secret_path() -> Path:
    return app_root() / "data" / "secret.bin"


# ---------------------------------------------------------------- 基础路径

def app_root() -> Path:
    """exe 所在目录（打包后），或源码仓库根目录。"""
    if getattr(sys, "frozen", False):
        return Path(sys.executable).resolve().parent
    return Path(__file__).resolve().parent


def env_path() -> Path:
    return app_root() / ".env"


def module_argv(name: str, *extra: str) -> list[str]:
    """启动本项目某个模块的参数列表。"""
    if getattr(sys, "frozen", False):
        return [sys.executable, "--run", name, *extra]
    return [sys.executable, str(app_root() / "launcher.py"), "--run", name, *extra]


def run_module(name: str, argv: list[str]) -> int:
    if name not in MODULES:
        print(f"未知模块：{name}", file=sys.stderr)
        return 2
    try:
        module = __import__(f"backend.{name}", fromlist=["main"])
    except Exception as exc:  # 缺少依赖时给出可读信息
        print(f"无法加载 backend.{name}：{exc}", file=sys.stderr)
        return 1
    return int(module.main(argv) or 0)


# ---------------------------------------------------------------- .env

def read_env() -> dict[str, str]:
    values: dict[str, str] = {}
    path = env_path()
    if not path.exists():
        return values
    for raw in path.read_text(encoding="utf-8", errors="replace").splitlines():
        line = raw.strip()
        if not line or line.startswith("#") or "=" not in line:
            continue
        key, _, value = line.partition("=")
        values[key.strip()] = value.strip()
    return values


def write_api_key(key: str) -> Path:
    token = key.strip()
    # 1) DPAPI 加密写入 data/secret.bin（密文仅本机当前用户可解）
    sp = secret_path()
    sp.parent.mkdir(parents=True, exist_ok=True)
    sp.write_bytes(_dpapi(token.encode("utf-8"), protect=True))
    # 2) .env 不再存明文令牌，仅保留非敏感配置
    values = read_env()
    values.pop("ANTHROPIC_AUTH_TOKEN", None)
    values["ANTHROPIC_BASE_URL"] = values.get("ANTHROPIC_BASE_URL") or DEFAULT_BASE_URL
    values["DEEPSEEK_MODEL"] = values.get("DEEPSEEK_MODEL") or DEFAULT_MODEL
    path = env_path()
    lines = ["# 由启动器生成，可手工编辑（API Key 已用 DPAPI 加密存于 data/secret.bin）",
             *(f"{k}={v}" for k, v in values.items()), ""]
    path.write_text("\n".join(lines), encoding="utf-8")
    return path


def has_api_key() -> bool:
    if os.environ.get("ANTHROPIC_AUTH_TOKEN") or os.environ.get("ANTHROPIC_API_KEY"):
        return True
    sp = secret_path()
    return sp.exists() and sp.stat().st_size > 0


# ---------------------------------------------------------------- 快捷方式

def desktop_dir() -> Path:
    """取真实桌面目录。

    桌面可能被重定向到别的盘（例如直接指向 ``E:\\``），所以优先问系统，
    找不到再退回 ``~/Desktop``。
    """
    if sys.platform == "win32":
        try:
            import ctypes
            from ctypes import wintypes

            class _GUID(ctypes.Structure):
                _fields_ = [
                    ("Data1", wintypes.DWORD),
                    ("Data2", wintypes.WORD),
                    ("Data3", wintypes.WORD),
                    ("Data4", ctypes.c_ubyte * 8),
                ]

            folder_id = _GUID(
                0xB4BFCC3A,
                0xDB2C,
                0x424C,
                (ctypes.c_ubyte * 8)(0xB0, 0x29, 0x7F, 0xE9, 0x9A, 0x87, 0xC6, 0x41),
            )
            path_ptr = ctypes.c_wchar_p()
            shell32 = ctypes.windll.shell32
            result = shell32.SHGetKnownFolderPath(
                ctypes.byref(folder_id), 0, None, ctypes.byref(path_ptr)
            )
            if result == 0 and path_ptr.value:
                resolved = Path(path_ptr.value)
                ctypes.windll.ole32.CoTaskMemFree(path_ptr)
                return resolved
        except Exception:
            pass
    home = Path(os.path.expanduser("~"))
    for name in ("Desktop", "桌面"):
        candidate = home / name
        if candidate.is_dir():
            return candidate
    return home / "Desktop"


def create_shortcuts() -> list[Path]:
    """在桌面创建启动器快捷方式和桌宠快捷方式。"""
    if not getattr(sys, "frozen", False):
        raise RuntimeError("创建快捷方式只在 exe 版本可用。")
    exe = Path(sys.executable).resolve()
    root = app_root()
    target_dir = desktop_dir()
    target_dir.mkdir(parents=True, exist_ok=True)
    created: list[Path] = []
    plans = [
        ("AI 记忆增强伙伴.lnk", ""),
        ("AI 记忆伙伴（桌宠）.lnk", "--run desktop_pet"),
    ]
    for name, arguments in plans:
        lnk = target_dir / name
        script = (
            "$s = (New-Object -ComObject WScript.Shell).CreateShortcut('{lnk}');"
            "$s.TargetPath = '{exe}';"
            "$s.Arguments = '{args}';"
            "$s.WorkingDirectory = '{cwd}';"
            "$s.IconLocation = '{exe},0';"
            "$s.Save()"
        ).format(
            lnk=str(lnk).replace("'", "''"),
            exe=str(exe).replace("'", "''"),
            args=arguments.replace("'", "''"),
            cwd=str(root).replace("'", "''"),
        )
        result = subprocess.run(
            ["powershell", "-NoProfile", "-NonInteractive", "-Command", script],
            capture_output=True,
            text=True,
            encoding="utf-8",
            errors="replace",
        )
        if result.returncode == 0 and lnk.exists():
            created.append(lnk)
        else:
            raise RuntimeError(
                f"创建 {name} 失败：{result.stderr.strip() or result.stdout.strip()}"
            )
    return created


# ---------------------------------------------------------------- 菜单窗口

def _hide_console() -> None:
    if not getattr(sys, "frozen", False) or sys.platform != "win32":
        return
    try:
        import ctypes

        hwnd = ctypes.windll.kernel32.GetConsoleWindow()
        if hwnd:
            ctypes.windll.user32.ShowWindow(hwnd, 0)
    except Exception:
        pass


def _detached_flags() -> int:
    if sys.platform != "win32":
        return 0
    return getattr(subprocess, "DETACHED_PROCESS", 0) | getattr(
        subprocess, "CREATE_NEW_PROCESS_GROUP", 0
    )


def open_menu() -> int:
    _hide_console()
    from PyQt6.QtCore import Qt
    from PyQt6.QtWidgets import (
        QApplication,
        QGridLayout,
        QGroupBox,
        QHBoxLayout,
        QInputDialog,
        QLabel,
        QMessageBox,
        QPlainTextEdit,
        QPushButton,
        QVBoxLayout,
        QWidget,
    )

    class Launcher(QWidget):
        def __init__(self) -> None:
            super().__init__()
            self.children: dict[str, subprocess.Popen] = {}
            self.setWindowTitle("AI 记忆增强伙伴")
            self.resize(560, 460)
            self._build_ui()

        # ---- UI
        def _build_ui(self) -> None:
            outer = QVBoxLayout(self)
            head = QLabel("AI Memory Companion · v0.1.0")
            head.setStyleSheet("font-size: 16px; font-weight: 600;")
            outer.addWidget(head)
            self.status = QLabel()
            self.status.setWordWrap(True)
            outer.addWidget(self.status)

            start_box = QGroupBox("开始使用")
            grid = QGridLayout(start_box)
            specs = [
                ("🐾  桌宠", lambda: self._open("desktop_pet")),
                ("🎛  控制中心", lambda: self._open("control_center")),
                ("👁  屏幕读取", lambda: self._open("screen_capture", "--interval", "2", "--ocr-backend", "local")),
                ("🎧  录音", lambda: self._open("audio_capture", "--source", "both")),
            ]
            for index, (label, slot) in enumerate(specs):
                button = QPushButton(label)
                button.setMinimumHeight(38)
                button.clicked.connect(slot)
                grid.addWidget(button, index // 2, index % 2)
            outer.addWidget(start_box)

            tool_box = QGroupBox("设置与工具")
            tools = QHBoxLayout(tool_box)
            for label, slot in (
                ("设置 API Key", self._set_key),
                ("环境自检", self._self_check),
                ("创建桌面快捷方式", self._make_shortcuts),
                ("停止采集", self._stop_all),
            ):
                button = QPushButton(label)
                button.clicked.connect(slot)
                tools.addWidget(button)
            outer.addWidget(tool_box)

            self.log = QPlainTextEdit()
            self.log.setReadOnly(True)
            outer.addWidget(self.log, 1)
            self._refresh_status()

        def _refresh_status(self) -> None:
            parts = []
            parts.append("✅ 已配置 API Key" if has_api_key() else "⚠️ 还没配置 API Key（点下面的「设置 API Key」）")
            model = app_root() / "models" / "vosk-model-small-cn-0.22"
            parts.append("✅ 语音模型就绪" if model.is_dir() else "⚠️ 缺少语音模型（录音不可用）")
            engines = app_root() / "vendor" / "ocr_engines"
            has_ocr = any((engines / n).is_dir() for n in ("paddle", "rapid"))
            parts.append("✅ OCR 引擎就绪" if has_ocr else "⚠️ 缺少 OCR 引擎（读屏不可用）")
            self.status.setText("　|　".join(parts))

        def _say(self, message: str) -> None:
            self.log.appendPlainText(message)

        # ---- 动作
        def _open(self, name: str, *extra: str) -> None:
            argv = module_argv(name, *extra)
            self._say(f"启动 {MODULES.get(name, name)}：{' '.join(argv[1:])}")
            try:
                proc = subprocess.Popen(
                    argv,
                    cwd=str(app_root()),
                    creationflags=_detached_flags(),
                    stdin=subprocess.DEVNULL,
                    stdout=subprocess.DEVNULL,
                    stderr=subprocess.DEVNULL,
                )
            except Exception as exc:
                self._say(f"启动失败：{exc}")
                return
            self.children[name] = proc
            self._say(f"已启动（PID {proc.pid}）。")

        def _set_key(self) -> None:
            key, ok = QInputDialog.getText(
                self, "设置 API Key", "粘贴 DeepSeek API Key（sk- 开头）："
            )
            if not ok or not key.strip():
                return
            try:
                path = write_api_key(key.strip())
            except Exception as exc:
                self._say(f"写入 .env 失败：{exc}")
                return
            self._say(f"已写入 {path}")
            self._refresh_status()

        def _self_check(self) -> None:
            self._say("正在自检……")
            try:
                result = subprocess.run(
                    module_argv("setup_all", "--check"),
                    cwd=str(app_root()),
                    capture_output=True,
                    text=True,
                    encoding="utf-8",
                    errors="replace",
                    timeout=180,
                )
            except Exception as exc:
                self._say(f"自检失败：{exc}")
                return
            self.log.appendPlainText((result.stdout or "") + (result.stderr or ""))
            self._refresh_status()

        def _make_shortcuts(self) -> None:
            try:
                created = create_shortcuts()
            except Exception as exc:
                self._say(f"创建快捷方式失败：{exc}")
                return
            for path in created:
                self._say(f"已创建：{path}")
            QMessageBox.information(self, "完成", "已在你桌面创建快捷方式。")

        def _stop_all(self) -> None:
            stopped = 0
            for name, proc in list(self.children.items()):
                if proc.poll() is None:
                    subprocess.run(
                        ["taskkill", "/PID", str(proc.pid), "/T", "/F"],
                        stdout=subprocess.DEVNULL,
                        stderr=subprocess.DEVNULL,
                        check=False,
                    )
                    stopped += 1
                self.children.pop(name, None)
            self._say(f"已停止 {stopped} 个进程。" if stopped else "没有在运行的采集进程。")

    app = QApplication(sys.argv)
    app.setApplicationName("AI Memory Companion")
    window = Launcher()
    window.show()
    return int(app.exec())


def main(argv: list[str] | None = None) -> int:
    args = list(sys.argv[1:] if argv is None else argv)
    if "--run" in args:
        index = args.index("--run")
        if index + 1 >= len(args):
            print("用法：--run <模块名> [参数...]", file=sys.stderr)
            return 2
        return run_module(args[index + 1], args[index + 2 :])
    return open_menu()


if __name__ == "__main__":
    raise SystemExit(main())
