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

# 版本号统一从 installer.nsi 读取，和安装包保持一致
$version = "0.0.0"
$nsiFile = Join-Path $root "packaging\installer.nsi"
if (Test-Path $nsiFile) {
    $m = Select-String -Path $nsiFile -Pattern '!define\s+APP_VERSION\s+"([0-9.]+)"' | Select-Object -First 1
    if ($m) { $version = $m.Matches[0].Groups[1].Value }
} else {
    Write-Host "warning: packaging\installer.nsi not found, version defaults to 0.0.0"
}

$readme = Join-Path $root "README.md"
$envExample = Join-Path $root ".env.example"
$files = @($exe, $readme)
if (Test-Path $envExample) { $files += $envExample }

$target = Join-Path $dist "AI-Memory-Companion-$version-portable.zip"
if (Test-Path $target) { Remove-Item $target -Force }
Compress-Archive -Path $files -DestinationPath $target
Write-Host ("AI-Memory-Companion-$version-portable.zip: {0:N2} MB" -f ((Get-Item $target).Length / 1MB))

Write-Host "==> dist ready: $dist"
Get-ChildItem $dist -File | ForEach-Object { "  {0}  {1:N2} MB" -f $_.Name, ($_.Length / 1MB) }
