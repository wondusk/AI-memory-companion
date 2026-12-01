@echo off
chcp 65001 >nul
setlocal EnableExtensions
cd /d "%~dp0"
set "PYTHONUTF8=1"
set "PYTHONIOENCODING=utf-8"
title AI Memory Companion Setup

echo ==========================================
echo       AI Memory Companion - Setup
echo ==========================================
echo.

rem 1) Choose a Windows Python with pip.
rem    Priority: Anaconda -> py launcher -> python on PATH.
set "PY="
if defined AI_MEMORY_PYTHON set "PY=%AI_MEMORY_PYTHON%"
if not defined PY if exist "C:\ProgramData\Anaconda3\python.exe" set "PY=C:\ProgramData\Anaconda3\python.exe"
if not defined PY (
    where py >nul 2>nul
    if not errorlevel 1 (
        py -3 --version >nul 2>nul
        if not errorlevel 1 set "PY=py -3"
    )
)
if not defined PY (
    where python >nul 2>nul
    if not errorlevel 1 set "PY=python"
)

if not defined PY (
    echo [ERROR] Python 3 not found.
    echo.
    echo Install Python 3.12+ from https://www.python.org/downloads/windows/
    echo and check "Add python.exe to PATH" during installation.
    echo Or install Anaconda, then rerun setup.bat.
    pause
    exit /b 1
)

echo Using Python: %PY%
%PY% --version
if errorlevel 1 (
    echo [ERROR] This Python could not start.
    echo Edit setup.bat and set PY to your python.exe path.
    pause
    exit /b 1
)

rem 2) Make sure pip is available. MSYS2/MinGW Python often has no pip.
%PY% -m pip --version >nul 2>nul
if errorlevel 1 (
    echo pip not found in this Python. Trying ensurepip...
    %PY% -m ensurepip --upgrade
)
%PY% -m pip --version >nul 2>nul
if errorlevel 1 (
    echo.
    echo [ERROR] This Python has no pip:
    echo   %PY%
    echo.
    echo It looks like an MSYS2/MinGW Python. Please install the official
    echo Windows Python from https://www.python.org/downloads/windows/
    echo with "Add python.exe to PATH", or install Anaconda, then rerun.
    echo.
    pause
    exit /b 1
)

echo.
echo [1/2] Installing Python dependencies...
rem Prefer an explicitly configured index; otherwise try mirrors in order and
rem fall back to the next one when a mirror is blocked or unreachable.
set "PIP_OK="
if defined AMC_PIP_INDEX_URL (
    echo Using PyPI index from AMC_PIP_INDEX_URL.
    %PY% -m pip install -r requirements.txt -i "%AMC_PIP_INDEX_URL%" --disable-pip-version-check --retries 2 --timeout 20
    if not errorlevel 1 set "PIP_OK=%AMC_PIP_INDEX_URL%"
) else if defined PIP_INDEX_URL (
    echo Using PyPI index from PIP_INDEX_URL.
    %PY% -m pip install -r requirements.txt --disable-pip-version-check --retries 2 --timeout 20
    if not errorlevel 1 set "PIP_OK=%PIP_INDEX_URL%"
) else (
    for %%M in (
        https://pypi.tuna.tsinghua.edu.cn/simple
        https://mirrors.aliyun.com/pypi/simple/
        https://mirrors.cloud.tencent.com/pypi/simple/
        https://pypi.org/simple
    ) do (
        if not defined PIP_OK (
            echo Trying PyPI mirror: %%M
            %PY% -m pip install -r requirements.txt -i "%%M" --disable-pip-version-check --retries 2 --timeout 20
            if not errorlevel 1 (
                set "PIP_OK=%%M"
            ) else (
                echo [WARN] Mirror unavailable: %%M
            )
        )
    )
)
if not defined PIP_OK (
    echo.
    echo [WARN] Dependency install failed on all mirrors. You can retry later with:
    echo   python -m pip install -r requirements.txt -i https://mirrors.aliyun.com/pypi/simple/
    echo   set AMC_PIP_INDEX_URL=https://your-mirror/simple ^&^& setup.bat
    echo.
) else (
    echo Dependencies installed via %PIP_OK%.
)

echo.
echo [2/2] Configuring .env, OCR and Vosk...
%PY% -m backend.setup_all
set "SETUP_EXIT=%ERRORLEVEL%"

echo.
if "%SETUP_EXIT%"=="0" (
    echo Setup finished. You can run start.bat or start_center.bat.
) else (
    echo Setup finished with warnings. Check the messages above.
)
echo.
pause
exit /b %SETUP_EXIT%
