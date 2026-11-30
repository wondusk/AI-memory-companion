# Build the NSIS installer (single self-contained exe inside)
# Usage: powershell -ExecutionPolicy Bypass -File packaging/build-installer.ps1 [-SkipBuild]
param([switch]$SkipBuild)
$ErrorActionPreference = "Stop"
$pkg = $PSScriptRoot
Set-Location (Split-Path $pkg -Parent)

if (-not $SkipBuild) {
    & (Join-Path $pkg "build-embedded.ps1")
    if ($LASTEXITCODE -ne 0) { throw "build-embedded failed" }
}

# 版本号统一从 installer.nsi 读取，避免脚本和安装脚本各写一份导致漂移
$nsiFile = Join-Path $pkg "installer.nsi"
$match = Select-String -Path $nsiFile -Pattern '!define\s+APP_VERSION\s+"([0-9.]+)"' | Select-Object -First 1
if (-not $match) { throw "cannot read APP_VERSION from installer.nsi" }
$version = $match.Matches[0].Groups[1].Value

$nsis = "C:/Program Files (x86)/NSIS/makensis.exe"
if (-not (Test-Path $nsis)) {
    $nsis = (Get-Command makensis -ErrorAction SilentlyContinue).Source
}
if (-not $nsis) { throw "NSIS not found; install with: winget install -e --id NSIS.NSIS" }

Push-Location $pkg
try {
    & $nsis /INPUTCHARSET UTF8 $nsiFile
    if ($LASTEXITCODE -ne 0) { throw "makensis failed" }
} finally {
    Pop-Location
}

$setup = Join-Path (Split-Path $pkg -Parent) "dist\AI-Memory-Companion-Setup-$version.exe"
if (-not (Test-Path $setup)) { throw "installer output not found: $setup" }
Write-Host ("==> installer: {0:N2} MB" -f ((Get-Item $setup).Length / 1MB))
Write-Host "==> Output: dist\AI-Memory-Companion-Setup-$version.exe"
