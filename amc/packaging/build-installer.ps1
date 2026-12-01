# Build the NSIS installer (single self-contained exe inside)
# Usage: powershell -ExecutionPolicy Bypass -File packaging/build-installer.ps1 [-SkipBuild]
param([switch]$SkipBuild)
$ErrorActionPreference = "Stop"
$pkg = $PSScriptRoot
if (-not $pkg) { $pkg = Split-Path -Parent $MyInvocation.MyCommand.Path }
if (-not $pkg) { $pkg = (Join-Path (Get-Location).Path "packaging") }
Write-Host ("==> packaging dir: " + $pkg)
Set-Location (Split-Path $pkg -Parent)

if (-not $SkipBuild) {
    & (Join-Path $pkg "build-embedded.ps1")
    if ($LASTEXITCODE -ne 0) { throw "build-embedded failed" }
}

# 版本号唯一来源是 amc/wails.json 的 info.productVersion
$wailsFile = Join-Path (Split-Path $pkg -Parent) "wails.json"
$wails = Get-Content -LiteralPath $wailsFile -Raw | ConvertFrom-Json
$version = $wails.info.productVersion
if ($version -notmatch '^\d+\.\d+\.\d+$') { throw "invalid info.productVersion in wails.json: '$version'" }

$nsis = "C:/Program Files (x86)/NSIS/makensis.exe"
if (-not (Test-Path $nsis)) {
    $nsis = (Get-Command makensis -ErrorAction SilentlyContinue).Source
}
if (-not $nsis) { throw "NSIS not found; install with: winget install -e --id NSIS.NSIS" }

$nsiFile = Join-Path $pkg "installer.nsi"
Push-Location $pkg
try {
    & $nsis /INPUTCHARSET UTF8 "/DAPP_VERSION=$version" $nsiFile
    if ($LASTEXITCODE -ne 0) { throw "makensis failed" }
} finally {
    Pop-Location
}

$setup = Join-Path (Split-Path $pkg -Parent) "dist\AI-Memory-Companion-Setup-$version.exe"
if (-not (Test-Path $setup)) { throw "installer output not found: $setup" }
Write-Host ("==> installer: {0:N2} MB" -f ((Get-Item $setup).Length / 1MB))
Write-Host "==> Output: dist\AI-Memory-Companion-Setup-$version.exe"
