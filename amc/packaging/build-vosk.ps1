# Build with Vosk ASR (cgo + Zig toolchain)
# Usage: powershell -ExecutionPolicy Bypass -File packaging/build-vosk.ps1
$ErrorActionPreference = "Stop"
if (-not $env:GOPROXY) { $env:GOPROXY = "https://goproxy.cn,direct" }
Set-Location (Split-Path $PSScriptRoot -Parent)
$root = (Get-Location).Path

$zig = (Get-Command zig -ErrorAction SilentlyContinue).Source
if (-not $zig) {
    $zig = Get-ChildItem "$env:LOCALAPPDATA\Microsoft\WinGet\Packages" -Recurse -Filter zig.exe -ErrorAction SilentlyContinue |
        Select-Object -First 1 -ExpandProperty FullName
}
if (-not $zig) { throw "未找到 zig。请先执行 winget install -e --id zig.zig" }

if (-not (Test-Path "third_party\vosk\libvosk.lib")) {
    throw "缺少 third_party\vosk\libvosk.lib。请解压 Vosk win64 包到 third_party\vosk\"
}

# Wails 子进程不会继承 CC；用 gcc.cmd 包装 zig cc，并把 Vosk DLL 目录加入 PATH
$toolDir = Join-Path $root ".tools"
New-Item -ItemType Directory -Force $toolDir | Out-Null
"@echo off`r`n`"$zig`" cc %*" | Set-Content (Join-Path $toolDir "gcc.cmd") -Encoding ascii

$env:PATH = "$root\third_party\vosk;$toolDir;$env:PATH"
$env:CGO_ENABLED = "1"
$env:CC = "gcc"
# libvosk.dll 改为运行时动态加载，不再链接 libvosk.lib
$env:CGO_CFLAGS = ""
$env:CGO_LDFLAGS = "-static"

Write-Host "==> Building Wails GUI with -tags vosk"
wails build -clean -tags vosk -ldflags "-s -w -H windowsgui -extldflags=-Wl,--subsystem,windows"
if ($LASTEXITCODE -ne 0) { throw "wails build failed" }

Write-Host "==> Building CLI with -tags vosk"
go build -tags vosk -o build/bin/amc-cli-vosk.exe ./cmd/amc
if ($LASTEXITCODE -ne 0) { throw "CLI build failed" }

Copy-Item third_party\vosk\libvosk.dll, third_party\vosk\libstdc++-6.dll, third_party\vosk\libwinpthread-1.dll, third_party\vosk\libgcc_s_seh-1.dll build\bin\ -Force -ErrorAction SilentlyContinue

$exe = Join-Path $root "build\bin\amc.exe"
Write-Host ("==> GUI: {0:N2} MB" -f ((Get-Item $exe).Length / 1MB))
Write-Host @"

Artifacts:
  build\bin\amc.exe            (GUI, ASR enabled)
  build\bin\amc-cli-vosk.exe   (CLI, ASR enabled)
  build\bin\libvosk.dll 等运行时 DLL（本构建仍需与 exe 同目录）

外置资源：
  models\vosk-model-small-cn-0.22\
  third_party\vosk\ (构建用，运行时只需 bin 下 DLL)
"@