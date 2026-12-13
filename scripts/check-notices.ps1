# Verify THIRD_PARTY_NOTICES.md lists every direct dependency of go.mod and
# frontend/package.json (N-9). Fails if any direct dep is missing from the notices.
#
# Usage: powershell -ExecutionPolicy Bypass -File scripts/check-notices.ps1
$ErrorActionPreference = "Stop"
$repo = Split-Path $PSScriptRoot -Parent
$notices = Join-Path $repo "THIRD_PARTY_NOTICES.md"
if (-not (Test-Path $notices)) { throw "missing THIRD_PARTY_NOTICES.md" }
$text = (Get-Content $notices -Raw).ToLowerInvariant()

# 1) Go direct dependencies (module path, strip /vN suffixes) from go.mod.
Push-Location (Join-Path $repo "amc")
try {
    $direct = go list -m -f '{{if not .Indirect}}{{.Path}}{{end}}' all |
        Where-Object { $_ -ne "" -and $_ -ne "amc" }
}
finally {
    Pop-Location
}

$missing = @()
foreach ($m in $direct) {
    # Match on the module path as written in the notices table.
    if (-not $text.Contains($m.ToLowerInvariant())) {
        $missing += "go: $m"
    }
}

# 2) Frontend runtime dependencies from package.json "dependencies".
$pkg = Get-Content (Join-Path $repo "amc/frontend/package.json") -Raw | ConvertFrom-Json
if ($pkg.dependencies) {
    foreach ($name in $pkg.dependencies.PSObject.Properties.Name) {
        if (-not $text.Contains($name.ToLowerInvariant())) {
            $missing += "npm: $name"
        }
    }
}

if ($missing.Count -gt 0) {
    Write-Host "THIRD_PARTY_NOTICES.md is missing direct dependencies:" -ForegroundColor Red
    $missing | ForEach-Object { Write-Host "  - $_" -ForegroundColor Red }
    throw "$($missing.Count) missing entries; update THIRD_PARTY_NOTICES.md"
}

Write-Host "THIRD_PARTY_NOTICES.md covers all direct dependencies ($($direct.Count) go + $($pkg.dependencies.PSObject.Properties.Name.Count) npm)."
