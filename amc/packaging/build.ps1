# Build GUI + CLI + zip
# Usage: powershell -ExecutionPolicy Bypass -File packaging/build.ps1
$ErrorActionPreference = "Stop"
Set-Location (Split-Path $PSScriptRoot -Parent)

Write-Host "==> Building Wails GUI"
wails build -clean
if ($LASTEXITCODE -ne 0) { throw "wails build failed" }

Write-Host "==> Building CLI"
go build -o build/bin/amc-cli.exe ./cmd/amc
if ($LASTEXITCODE -ne 0) { throw "CLI build failed" }

$bin = Join-Path (Get-Location) "build/bin"
$exe = Join-Path $bin "amc.exe"
$cli = Join-Path $bin "amc-cli.exe"
if (-not (Test-Path $exe)) { throw "missing $exe" }

Write-Host ("==> GUI: {0:N2} MB" -f ((Get-Item $exe).Length / 1MB))
Write-Host ("==> CLI: {0:N2} MB" -f ((Get-Item $cli).Length / 1MB))

$zip = Join-Path $bin "AI-Memory-Companion-wails.zip"
if (Test-Path $zip) { Remove-Item $zip -Force }
Compress-Archive -Path $exe -DestinationPath $zip
Write-Host ("==> GUI zip: {0:N2} MB" -f ((Get-Item $zip).Length / 1MB))

Write-Host @"

Artifacts:
  $exe
  $cli
  $zip

External resources (not bundled, place next to the exe):
  models/vosk-model-small-cn-0.22/
  vendor/ocr_engines/rapid/
  .env  (ANTHROPIC_AUTH_TOKEN=...)

The GUI needs the system WebView2 runtime
(preinstalled on Windows 11 and most Windows 10).
"@