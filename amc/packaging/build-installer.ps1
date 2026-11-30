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

$nsis = "C:/Program Files (x86)/NSIS/makensis.exe"
if (-not (Test-Path $nsis)) {
    $nsis = (Get-Command makensis -ErrorAction SilentlyContinue).Source
}
if (-not $nsis) { throw "NSIS not found; install with: winget install -e --id NSIS.NSIS" }

Push-Location $pkg
try {
    & $nsis /INPUTCHARSET UTF8 (Join-Path $pkg "installer.nsi")
    if ($LASTEXITCODE -ne 0) { throw "makensis failed" }
} finally {
    Pop-Location
}

$setup = Join-Path (Split-Path $pkg -Parent) "dist\AI-Memory-Companion-Setup-0.1.1.exe"
if (Test-Path $setup) {
    Write-Host ("==> installer: {0:N2} MB" -f ((Get-Item $setup).Length / 1MB))
    Write-Host "==> Output: dist\AI-Memory-Companion-Setup-0.1.1.exe"
}
