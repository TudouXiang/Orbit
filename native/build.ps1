[CmdletBinding()]
param(
    [ValidatePattern('^(dev|v[0-9]+\.[0-9]+\.[0-9]+)$')]
    [string]$Version = 'dev',
    [string]$OutDir
)

$ErrorActionPreference = 'Stop'
if ($env:OS -ne 'Windows_NT') { throw 'Run on Windows with Rust MSVC, Windows SDK and Go installed.' }
if (!$OutDir) { $OutDir = Join-Path $PSScriptRoot '..\dist' }
$out = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($OutDir)
$root = Split-Path -Parent $PSScriptRoot
$prior = @($env:GOOS, $env:GOARCH, $env:CGO_ENABLED)
Push-Location -LiteralPath $root
try {
    python -B scripts/sync_sources.py --if-needed
    if ($LASTEXITCODE) { throw 'Orbit source assembly failed' }
    $env:GOOS = 'windows'
    $env:GOARCH = 'amd64'
    $env:CGO_ENABLED = '0'
    $manifest = Join-Path $PSScriptRoot 'Cargo.toml'
    $target = if ($env:CARGO_TARGET_DIR) { $env:CARGO_TARGET_DIR } else { Join-Path $PSScriptRoot 'target' }
    cargo test --release --locked --manifest-path $manifest --target-dir $target
    if ($LASTEXITCODE) { throw 'Native tests failed' }
    cargo build --release --locked --manifest-path $manifest --target-dir $target
    if ($LASTEXITCODE) { throw 'Native build failed' }
    $client = Join-Path $PSScriptRoot 'Orbit-Desktop.exe'
    Copy-Item -LiteralPath (Join-Path $target 'release\orbit-desktop.exe') -Destination $client -Force
    go test -tags orbit_native -run Desktop ./internal/orbit
    if ($LASTEXITCODE) { throw 'Desktop integration tests failed' }
    New-Item -ItemType Directory -Force -Path $out | Out-Null
    $binary = Join-Path $out 'Orbit.exe'
    go build -tags orbit_native -trimpath -ldflags="-s -w -X main.buildVersion=$Version" -o $binary .
    if ($LASTEXITCODE) { throw 'Orbit build failed' }
    Get-FileHash -Algorithm SHA256 -LiteralPath $binary
} finally {
    $env:GOOS, $env:GOARCH, $env:CGO_ENABLED = $prior
    Pop-Location
}
