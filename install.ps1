$ErrorActionPreference = "Stop"

$Port = if ($env:AIRCLIPBOARD_PORT) { $env:AIRCLIPBOARD_PORT } else { "5003" }
$UseTLS = ($env:AIRCLIPBOARD_TLS -eq "1" -or $env:AIRCLIPBOARD_TLS -eq "true")
$Scheme = if ($UseTLS) { "https" } else { "http" }
$TlsArg = if ($UseTLS) { " -tls" } else { "" }
$InstallDir = Join-Path $env:LOCALAPPDATA "AirClipboard"
$ExePath = Join-Path $InstallDir "airclipboard.exe"
$DataDir = if ($env:AIRCLIPBOARD_DATA_DIR) { $env:AIRCLIPBOARD_DATA_DIR } else { Join-Path $InstallDir "data" }
$StartupDir = [Environment]::GetFolderPath("Startup")
$StartupVbs = Join-Path $StartupDir "AirClipboard.vbs"
$DownloadUrl = if ($env:AIRCLIPBOARD_BIN_URL) {
    $env:AIRCLIPBOARD_BIN_URL
} else {
    "https://github.com/ChandonSK/AirClipboard/releases/latest/download/airclipboard-windows-amd64.exe"
}

[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12

New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null
New-Item -ItemType Directory -Force -Path $DataDir | Out-Null

# Stop any running AirClipboard process before replacing the binary.
$running = Get-Process -Name "airclipboard" -ErrorAction SilentlyContinue
if ($running) {
    Write-Host "Stopping existing AirClipboard process..."
    $running | Stop-Process -Force -ErrorAction SilentlyContinue
    Start-Sleep -Milliseconds 500
}

$builtLocal = $false
if ((Test-Path ".\go.mod") -and (Test-Path ".\main.go") -and (Get-Command go -ErrorAction SilentlyContinue)) {
    $modLine = Get-Content ".\go.mod" -TotalCount 1
    if ($modLine -match "^module airclipboard") {
        Write-Host "Building AirClipboard from local repository..."
        & go build -ldflags="-s -w" -o $ExePath .
        $builtLocal = $true
    }
}

if (-not $builtLocal) {
    Write-Host "Downloading AirClipboard from GitHub Releases..."
    Invoke-WebRequest -Uri $DownloadUrl -OutFile $ExePath -UseBasicParsing
}

# Create a hidden startup launcher in the Windows Startup folder (no admin needed).
$vbsContent = @"
Set WshShell = CreateObject("WScript.Shell")
WshShell.Run """$ExePath"" -port $Port -data ""$DataDir""$TlsArg", 0, False
"@
Set-Content -Path $StartupVbs -Value $vbsContent -Encoding ASCII

# Add Windows Firewall rule automatically if running in an elevated PowerShell.
$isAdmin = ([Security.Principal.WindowsPrincipal] [Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
if ($isAdmin -and (Get-Command New-NetFirewallRule -ErrorAction SilentlyContinue)) {
    $ruleName = "AirClipboard (LAN Port $Port)"
    if (-not (Get-NetFirewallRule -DisplayName $ruleName -ErrorAction SilentlyContinue)) {
        New-NetFirewallRule -DisplayName $ruleName -Direction Inbound -Protocol TCP -LocalPort $Port -Profile Private -Action Allow -Program $ExePath | Out-Null
        Write-Host "Added Windows Firewall Private-network rule for port $Port."
    }
}

# Start AirClipboard immediately in the background.
$procArgs = @("-port", $Port, "-data", $DataDir)
if ($UseTLS) { $procArgs += "-tls" }
Start-Process -FilePath $ExePath -ArgumentList $procArgs -WindowStyle Hidden
Start-Sleep -Milliseconds 400

Write-Host ""
Write-Host "AirClipboard installed and running in the background!" -ForegroundColor Green
Write-Host "Executable:     $ExePath"
Write-Host "Data directory: $DataDir"
Write-Host "Startup entry:  $StartupVbs"
Write-Host ""
Write-Host "Open in browser: ${Scheme}://localhost:$Port"

try {
    $ips = Get-NetIPAddress -AddressFamily IPv4 -ErrorAction SilentlyContinue |
        Where-Object { $_.IPAddress -ne "127.0.0.1" -and $_.IPAddress -notlike "169.254.*" -and $_.PrefixOrigin -ne "WellKnown" } |
        Select-Object -ExpandProperty IPAddress -Unique
    foreach ($ip in $ips) {
        Write-Host "LAN access URL:  ${Scheme}://${ip}:${Port}"
    }
} catch {}

if (-not $isAdmin) {
    Write-Host ""
    Write-Host "Tip: If other devices on your Wi-Fi cannot connect, allow Private network access in Windows Firewall (or run PowerShell as Administrator)." -ForegroundColor Yellow
}
