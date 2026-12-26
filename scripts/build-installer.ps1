$ErrorActionPreference = "Stop"

$ver = if ($env:VERSION) { $env:VERSION } else { "1.0.1" }
$root = Split-Path -Parent $PSScriptRoot
Push-Location $root
try {
    Copy-Item "Sleepy Cat Chat.exe" "cmd\installer\Sleepy Cat Chat.exe" -Force
    go build -tags installer -ldflags="-H windowsgui -s -w" -trimpath -o "SleepyCatChat-v$ver-Windows-x64-Installer.exe" ./cmd/installer
    Write-Host "Built SleepyCatChat-v$ver-Windows-x64-Installer.exe successfully."
} finally {
    Remove-Item "cmd\installer\Sleepy Cat Chat.exe" -Force -ErrorAction SilentlyContinue
    Pop-Location
}
