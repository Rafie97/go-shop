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
#   air watcher from `make dev` on machines that have it). templ is run with
#   `go run github.com/a-h/templ/cmd/templ` so it is always the version pinned
#   in go.mod (no separate templ install).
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

Write-Host "Starting Postgres via docker compose..."
docker compose up -d db
if ($LASTEXITCODE -ne 0) {
    throw "docker compose up failed. Is Docker Desktop running?"
}

if (-not $NoBuild) {
    Write-Host "Generating templ templates (templ version pinned in go.mod)..."
    & $go run github.com/a-h/templ/cmd/templ generate
    if ($LASTEXITCODE -ne 0) {
        throw "templ generate failed."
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
    Start-Sleep -Milliseconds 500
}

# The server listens on :8080. If something else already holds the port, the
# health check below would talk to that program instead, so stop early.
$listener = Get-NetTCPConnection -LocalPort 8080 -State Listen -ErrorAction SilentlyContinue | Select-Object -First 1
if ($listener) {
    $owner = Get-Process -Id $listener.OwningProcess -ErrorAction SilentlyContinue
    $ownerName = if ($owner) { "$($owner.ProcessName) (pid $($owner.Id))" } else { "pid $($listener.OwningProcess)" }
    throw "Port 8080 is already in use by $ownerName. Stop it (or the docker compose app service) and rerun."
}

# Development environment. Postgres comes from docker-compose.yml (goshop/goshop).
# Clear variables the server no longer reads, plus production-only ones that
# would change behaviour (https redirect, proxy trust, admin network filter).
foreach ($name in 'ENV', 'SESSION_SECRET', 'DATA_DIR', 'PUBLIC_URL', 'TRUSTED_PROXIES', 'ADMIN_ALLOWED_NETWORKS') {
    Remove-Item "Env:$name" -ErrorAction SilentlyContinue
}
$env:DATABASE_URL = 'postgres://goshop:goshop@localhost:5432/goshop?sslmode=disable'
$env:LISTEN_ADDR = ':8080'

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
Write-Host "Logs:         $errLog (the first-run setup code is printed here)"
Write-Host "Stop with:    powershell -ExecutionPolicy Bypass -File scripts\dev-windows.ps1 -Stop"
