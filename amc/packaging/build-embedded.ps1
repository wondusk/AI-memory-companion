# Build a fully self-contained GUI: Vosk model + runtime DLLs embedded, no external files.
# Usage: powershell -ExecutionPolicy Bypass -File packaging/build-embedded.ps1 [-RebuildZip]
param([switch]$RebuildZip)
$ErrorActionPreference = "Stop"
if (-not $env:GOPROXY) { $env:GOPROXY = "https://goproxy.cn,direct" }
Set-Location (Split-Path $PSScriptRoot -Parent)
$root = (Get-Location).Path

$model = "models\vosk-model-small-cn-0.22"
if (-not (Test-Path $model)) { throw "missing model: $model" }

$dllNames = @("libvosk.dll", "libstdc++-6.dll", "libwinpthread-1.dll", "libgcc_s_seh-1.dll")
$dllDir = "internal\assets\vosk-dlls"
New-Item -ItemType Directory -Force $dllDir | Out-Null
foreach ($name in $dllNames) {
    $src = Join-Path "third_party\vosk" $name
    if (-not (Test-Path $src)) { throw "missing runtime dll: $src" }
    $dst = Join-Path $dllDir $name
    if ($RebuildZip -or -not (Test-Path $dst) -or (Get-Item $dst).Length -ne (Get-Item $src).Length) {
        Copy-Item $src $dst -Force
    }
}

$assetDir = Join-Path $root "internal\assets"
$zip = Join-Path $assetDir "vosk-model.zip"
if ($RebuildZip -or -not (Test-Path $zip)) {
    if (Test-Path $zip) { Remove-Item $zip -Force }
    Write-Host "==> Compressing model"
    Compress-Archive -Path "$model\*" -DestinationPath $zip
}
Write-Host ("==> model zip: {0:N2} MB" -f ((Get-Item $zip).Length / 1MB))

$zig = (Get-Command zig -ErrorAction SilentlyContinue).Source
if (-not $zig) {
    $zig = Get-ChildItem "$env:LOCALAPPDATA\Microsoft\WinGet\Packages" -Recurse -Filter zig.exe -ErrorAction SilentlyContinue |
        Select-Object -First 1 -ExpandProperty FullName
}
if (-not $zig) { throw "zig not found; run: winget install -e --id zig.zig" }

$toolDir = Join-Path $root ".tools"
New-Item -ItemType Directory -Force $toolDir | Out-Null
"@echo off`r`n`"$zig`" cc %*" | Set-Content (Join-Path $toolDir "gcc.cmd") -Encoding ascii

$env:PATH = "$toolDir;$env:PATH"
$env:CGO_ENABLED = "1"
$env:CC = "gcc"
$env:CGO_CFLAGS = ""
$env:CGO_LDFLAGS = "-static"

Write-Host "==> Building Wails GUI (static, -tags vosk,embedded)"
$wails = Get-Content (Join-Path $root "wails.json") -Raw | ConvertFrom-Json
$version = $wails.info.productVersion
if ($version -notmatch '^\d+\.\d+\.\d+$') { throw "invalid info.productVersion in wails.json: '$version'" }
$ldflags = "-s -w -H windowsgui -extldflags=-Wl,--subsystem,windows -X amc/internal/version.Version=$version"
$wailsArgs = @("build", "-clean", "-tags", "vosk,embedded", "-ldflags", $ldflags)
if ($env:AMC_SKIP_FRONTEND -eq "1") { $wailsArgs += "-s" }  # CI 使用已提交的 frontend/dist
wails @wailsArgs
if ($LASTEXITCODE -ne 0) { throw "wails build failed" }

$exe = Join-Path $root "build\bin\amc.exe"
if (-not (Test-Path $exe)) { throw "missing build output" }
Write-Host ("==> single-file GUI: {0:N2} MB" -f ((Get-Item $exe).Length / 1MB))
Write-Host "==> Output: build\bin\amc.exe (model + Vosk runtime embedded, no external files)"
