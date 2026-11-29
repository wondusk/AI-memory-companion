# -*- mode: python ; coding: utf-8 -*-
"""PyInstaller 打包配置：onedir，带快速启动器入口。

构建（在仓库根目录）：
    python -m PyInstaller packaging/AI-Memory-Companion.spec --noconfirm

models/ 与 vendor/ 不打进 _internal，而是放在 exe 旁边（见 packaging/build.ps1），
这样 config.ROOT_DIR 能直接找到它们，用户也看得见自己下载了什么。
"""
from PyInstaller.utils.hooks import collect_dynamic_libs, collect_submodules

import os
import sys

ROOT = os.path.abspath(os.path.join(SPECPATH, ".."))
sys.path.insert(0, ROOT)

hiddenimports = []
hiddenimports += collect_submodules("backend")
hiddenimports += collect_submodules("winrt")
hiddenimports += ["vosk", "soundcard", "pypdf", "_cffi_backend", "dotenv"]

binaries = collect_dynamic_libs("vosk")

a = Analysis(
    [os.path.join(ROOT, "launcher.py")],
    pathex=[ROOT],
    binaries=binaries,
    datas=[],
    hiddenimports=hiddenimports,
    hookspath=[],
    runtime_hooks=[],
    excludes=["tkinter", "matplotlib", "IPython", "pytest"],
    noarchive=False,
)
pyz = PYZ(a.pure)
exe = EXE(
    pyz,
    a.scripts,
    [],
    exclude_binaries=True,
    name="AI-Memory-Companion",
    debug=False,
    strip=False,
    upx=False,
    console=True,
    icon=os.path.join(SPECPATH, "app.ico"),
)
coll = COLLECT(
    exe,
    a.binaries,
    a.datas,
    strip=False,
    upx=False,
    name="AI-Memory-Companion",
)
