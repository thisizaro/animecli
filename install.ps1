# install.ps1 - animecli installer for Windows (PowerShell)
# Run with: powershell -ExecutionPolicy Bypass -File install.ps1

Write-Host ""
Write-Host "  ====================================" -ForegroundColor Cyan
Write-Host "     animecli - Windows Installer     " -ForegroundColor Cyan
Write-Host "  ====================================" -ForegroundColor Cyan
Write-Host ""

# --- Check Go -----------------------------------------------------------------
if (-not (Get-Command "go" -ErrorAction SilentlyContinue)) {
    Write-Host "  [!] Go not found. Install Go from: https://go.dev/dl/" -ForegroundColor Red
    exit 1
}
Write-Host "  [OK] Go found" -ForegroundColor Green

# --- Move into the folder that contains this script --------------------------
Set-Location $PSScriptRoot

# --- Check that main.go is present -------------------------------------------
if (-not (Test-Path "main.go")) {
    Write-Host "  [!] main.go not found in $PSScriptRoot" -ForegroundColor Red
    Write-Host "      Make sure install.ps1 and main.go are in the same folder." -ForegroundColor Red
    exit 1
}

# --- Create go.mod if it does not exist yet ----------------------------------
if (-not (Test-Path "go.mod")) {
    Write-Host "  [~] Initialising go module..." -ForegroundColor Cyan
    go mod init animecli
    if ($LASTEXITCODE -ne 0) {
        Write-Host "  [!] go mod init failed." -ForegroundColor Red
        exit 1
    }
}
Write-Host "  [OK] go.mod ready" -ForegroundColor Green

# --- Build -------------------------------------------------------------------
Write-Host "  [~] Building animecli.exe..." -ForegroundColor Cyan
go build -ldflags="-s -w" -o animecli.exe .
if ($LASTEXITCODE -ne 0) {
    Write-Host "  [!] Build failed." -ForegroundColor Red
    exit 1
}
Write-Host "  [OK] Build successful" -ForegroundColor Green

# --- Install to user-local folder and add to PATH ----------------------------
$installDir = "$env:LOCALAPPDATA\animecli"
New-Item -ItemType Directory -Force -Path $installDir | Out-Null
Copy-Item "animecli.exe" "$installDir\animecli.exe" -Force

$currentPath = [Environment]::GetEnvironmentVariable("PATH", "User")
if ($currentPath -notlike "*$installDir*") {
    [Environment]::SetEnvironmentVariable("PATH", "$currentPath;$installDir", "User")
    Write-Host "  [OK] Added to PATH. Restart your terminal before running animecli." -ForegroundColor Green
} else {
    Write-Host "  [OK] Already in PATH" -ForegroundColor Green
}

# --- MPV reminder ------------------------------------------------------------
Write-Host ""
Write-Host "  [i] Install MPV to stream anime:" -ForegroundColor Yellow
Write-Host "      winget install mpv.net" -ForegroundColor Yellow
Write-Host "      OR download from https://mpv.io/installation/" -ForegroundColor Yellow
Write-Host ""
Write-Host "  ====================================" -ForegroundColor Cyan
Write-Host "     Done! Open a new terminal and    " -ForegroundColor Cyan
Write-Host "     run:  animecli                   " -ForegroundColor Cyan
Write-Host "  ====================================" -ForegroundColor Cyan
Write-Host ""