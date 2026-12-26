$ErrorActionPreference = "Stop"

go build -ldflags="-H windowsgui -s -w" -trimpath -o "Sleepy Cat Chat.exe" ./cmd/pingbox
Write-Host "Built Sleepy Cat Chat.exe successfully."
