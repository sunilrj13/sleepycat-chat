param(
    [ValidateRange(2, 8)]
    [int]$Count = 2
)

$ErrorActionPreference = "Stop"
$repoRoot = Split-Path -Parent $PSScriptRoot
$exe = Join-Path $repoRoot "Sleepy Cat Chat.exe"

if (-not (Test-Path $exe)) {
    throw "Sleepy Cat Chat.exe not found at $exe. Build it first."
}

$baseRoot = Join-Path $env:TEMP "SleepyCatTestPeers"
for ($i = 1; $i -le $Count; $i++) {
    $appData = Join-Path $baseRoot "peer$i"
    $dataDir = Join-Path $appData "LANMsg"
    New-Item -ItemType Directory -Force -Path $dataDir | Out-Null

    $idFile = Join-Path $dataDir "identity.json"
    if (-not (Test-Path $idFile)) {
        $json = @{
            display_name = "Peer $i"
            theme        = if ($i % 2 -eq 0) { "dark" } else { "light" }
        } | ConvertTo-Json
        [System.IO.File]::WriteAllText($idFile, $json, [System.Text.UTF8Encoding]::new($false))
    }

    $bindIP = "127.0.0.$i"
    Write-Host "Launching Peer $i on $bindIP`:24261 (APPDATA=$appData)"
    $psi = New-Object System.Diagnostics.ProcessStartInfo
    $psi.FileName = $exe
    $psi.WorkingDirectory = $repoRoot
    $psi.UseShellExecute = $false
    $psi.EnvironmentVariables["APPDATA"] = $appData
    $psi.EnvironmentVariables["PINGBOX_BIND_IP"] = $bindIP
    [System.Diagnostics.Process]::Start($psi) | Out-Null
}
