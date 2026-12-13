# Generate the third-party dependency inventory used to maintain THIRD_PARTY_NOTICES.md (N-9).
#
# Output: third_party-deps.txt (all Go modules + frontend runtime deps + module LICENSE paths).
# Maintenance-only; not part of the build output.
#
# Usage: powershell -ExecutionPolicy Bypass -File scripts/gen-third-party.ps1
$ErrorActionPreference = "Stop"
$repo = Split-Path $PSScriptRoot -Parent
$out = Join-Path $repo "third_party-deps.txt"

Push-Location (Join-Path $repo "amc")
try {
    "== Go modules (including transitive) ==" | Out-File $out -Encoding utf8
    go list -m all | Out-File $out -Append -Encoding utf8

    "" | Out-File $out -Append -Encoding utf8
    "== Go direct dependencies (go.mod require) ==" | Out-File $out -Append -Encoding utf8
    go list -m -f '{{if not .Indirect}}{{.Path}} {{.Version}}{{end}}' all |
        Where-Object { $_ -ne "" } | Out-File $out -Append -Encoding utf8

    "" | Out-File $out -Append -Encoding utf8
    "== Module LICENSE files (for license verification) ==" | Out-File $out -Append -Encoding utf8
    go list -m -f '{{.Path}} {{.Dir}}' all |
        ForEach-Object {
            $parts = $_ -split '\s+', 2
            if ($parts.Count -lt 2) { return }
            $path = $parts[0]; $dir = $parts[1]
            if (-not $dir) { return }
            $lic = Get-ChildItem $dir -Filter "LICENSE*" -ErrorAction SilentlyContinue |
                Select-Object -First 1
            if ($lic) { "$path -> $($lic.FullName)" } else { "$path -> (no LICENSE file)" }
        } | Out-File $out -Append -Encoding utf8
}
finally {
    Pop-Location
}

$fe = Join-Path $repo "amc\frontend"
if (Test-Path $fe) {
    Push-Location $fe
    try {
        "" | Out-File $out -Append -Encoding utf8
        "== Frontend runtime dependencies (npm ls --omit=dev) ==" | Out-File $out -Append -Encoding utf8
        npm ls --omit=dev --all 2>$null | Out-File $out -Append -Encoding utf8
    }
    finally {
        Pop-Location
    }
}

Write-Host "Written: $out"
Write-Host "Review THIRD_PARTY_NOTICES.md against it and add any missing components/licenses."
