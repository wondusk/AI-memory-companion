# Package the self-contained release (single exe, no external files)
# Usage: powershell -ExecutionPolicy Bypass -File packaging/package.ps1
$ErrorActionPreference = "Stop"
Set-Location (Split-Path $PSScriptRoot -Parent)
$root = (Get-Location).Path
$bin = Join-Path $root "build\bin"
$dist = Join-Path $root "dist"
New-Item -ItemType Directory -Force $dist | Out-Null

$exe = Join-Path $bin "amc.exe"
if (-not (Test-Path $exe)) { throw "missing build\bin\amc.exe; run packaging/build-embedded.ps1 first" }

$readme = Join-Path $root "README.md"
$envExample = Join-Path $root ".env.example"
$files = @($exe, $readme)
if (Test-Path $envExample) { $files += $envExample }

$target = Join-Path $dist "AI-Memory-Companion.zip"
if (Test-Path $target) { Remove-Item $target -Force }
Compress-Archive -Path $files -DestinationPath $target
Write-Host ("AI-Memory-Companion.zip: {0:N2} MB" -f ((Get-Item $target).Length / 1MB))

Write-Host "==> dist ready: $dist"
Get-ChildItem $dist -File | ForEach-Object { "  {0}  {1:N2} MB" -f $_.Name, ($_.Length / 1MB) }
