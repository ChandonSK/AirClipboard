$ErrorActionPreference = "Stop"

$InstallDir = Join-Path $env:LOCALAPPDATA "AirClipboard"
$ExePath = Join-Path $InstallDir "airclipboard.exe"
$DataDir = if ($env:AIRCLIPBOARD_DATA_DIR) { $env:AIRCLIPBOARD_DATA_DIR } else { Join-Path $InstallDir "data" }
$StartupVbs = Join-Path ([Environment]::GetFolderPath("Startup")) "AirClipboard.vbs"

$running = Get-Process -Name "airclipboard" -ErrorAction SilentlyContinue
if ($running) {
    $running | Stop-Process -Force -ErrorAction SilentlyContinue
    Start-Sleep -Milliseconds 400
}

if (Test-Path $StartupVbs) {
    Remove-Item -Force $StartupVbs
}
if (Test-Path $ExePath) {
    Remove-Item -Force $ExePath
}

$isAdmin = ([Security.Principal.WindowsPrincipal] [Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
if ($isAdmin -and (Get-Command Remove-NetFirewallRule -ErrorAction SilentlyContinue)) {
    Get-NetFirewallRule -DisplayName "AirClipboard (LAN Port *)" -ErrorAction SilentlyContinue | Remove-NetFirewallRule -ErrorAction SilentlyContinue
}

Write-Host "AirClipboard executable and Startup entry removed." -ForegroundColor Green
if (Test-Path $DataDir) {
    Write-Host "Note: Saved clips & uploads were kept at: $DataDir"
    Write-Host "Remove them manually if desired: Remove-Item -Recurse -Force `"$DataDir`""
}
