# Preview go-shop locally on Windows.
#
# Starts the Postgres container, regenerates templ code, builds the server with
# the local Go toolchain and runs it with development environment variables.
#
# Usage (from the repo root):
#   powershell -ExecutionPolicy Bypass -File scripts\dev-windows.ps1
#   powershell -ExecutionPolicy Bypass -File scripts\dev-windows.ps1 -NoBuild
#   powershell -ExecutionPolicy Bypass -File scripts\dev-windows.ps1 -Stop
#
# Notes:
# - static/css and static/js are served straight from disk, so edits show up on
#   a browser refresh without rebuilding.
# - .templ changes need templ generate + go build: rerun the script (or the
#   air watcher from `make dev` on machines that have it).
param(
    [switch]$NoBuild,
    [switch]$Stop
)

$ErrorActionPreference = 'Stop'

$repo = Split-Path -Parent $PSScriptRoot
Set-Location $repo

$pidFile = Join-Path $env:TEMP 'goshop-server.pid'

if ($Stop) {
    if (Test-Path $pidFile) {
        $serverPid = Get-Content $pidFile
        Stop-Process -Id $serverPid -Force -ErrorAction SilentlyContinue
        Remove-Item $pidFile -ErrorAction SilentlyContinue
        Write-Host "Server stopped."
    } else {
        Write-Host "No server pid file found ($pidFile)."
    }
    return
}

# Locate Go: PATH first, then the portable toolchain used on this machine.
$goCmd = Get-Command go -ErrorAction SilentlyContinue
$go = $null
if ($goCmd) {
    $go = $goCmd.Source
}
if (-not $go) {
    $candidate = Join-Path $env:LOCALAPPDATA 'go-toolchain\go\bin\go.exe'
    if (Test-Path $candidate) {
        $go = $candidate
    }
}
if (-not $go) {
    throw "Go not found. Install Go or place the portable toolchain at %LOCALAPPDATA%\go-toolchain\go."
}

# templ is installed to %USERPROFILE%\go\bin by `go install`.
$templ = Join-Path $env:USERPROFILE 'go\bin\templ.exe'

Write-Host "Starting Postgres via docker compose..."
docker compose up -d db
if ($LASTEXITCODE -ne 0) {
    throw "docker compose up failed. Is Docker Desktop running?"
}

if (-not $NoBuild) {
    if (Test-Path $templ) {
        Write-Host "Generating templ templates..."
        & $templ generate
    } else {
        Write-Host "templ not found - assuming *_templ.go files are up to date."
    }
    Write-Host "Building bin\server.exe..."
    & $go build -o bin\server.exe ./cmd/server
    if ($LASTEXITCODE -ne 0) {
        throw "go build failed."
    }
}

# Stop a previous instance started by this script.
if (Test-Path $pidFile) {
    $oldPid = Get-Content $pidFile
    Stop-Process -Id $oldPid -Force -ErrorAction SilentlyContinue
    Remove-Item $pidFile -ErrorAction SilentlyContinue
}

# Development environment. Postgres comes from docker-compose.yml (goshop/goshop).
$env:DATABASE_URL = 'postgres://goshop:goshop@localhost:5432/goshop?sslmode=disable'
$env:ENV = 'development'
$env:SESSION_SECRET = 'windows-dev-secret'
$env:DATA_DIR = Join-Path $env:TEMP 'go-shop-data'

$outLog = Join-Path $env:TEMP 'goshop-server.out.log'
$errLog = Join-Path $env:TEMP 'goshop-server.err.log'
$p = Start-Process -FilePath (Join-Path $repo 'bin\server.exe') -WorkingDirectory $repo -RedirectStandardOutput $outLog -RedirectStandardError $errLog -PassThru -WindowStyle Hidden
$p.Id | Set-Content $pidFile

# Wait for the server to answer.
$healthy = $false
for ($i = 0; $i -lt 30; $i++) {
    try {
        $r = Invoke-WebRequest 'http://localhost:8080/api/health' -UseBasicParsing -TimeoutSec 2
        if ($r.StatusCode -eq 200) {
            $healthy = $true
            break
        }
    } catch {
        Start-Sleep -Milliseconds 500
    }
}
if (-not $healthy) {
    throw "Server did not become healthy. Check $errLog"
}

Write-Host ""
Write-Host "Preview:      http://localhost:8080/"
Write-Host "Admin login:  http://localhost:8080/admin/login"
Write-Host "Device frame: http://localhost:8080/admin/preview (after admin login)"
Write-Host "Logs:         $errLog"
Write-Host "Stop with:    powershell -ExecutionPolicy Bypass -File scripts\dev-windows.ps1 -Stop"
