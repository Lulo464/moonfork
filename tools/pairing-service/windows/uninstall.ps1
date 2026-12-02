# Entfernt den Moonlight-Kopplungsdienst (Autostart, Firewall-Regel, Programmordner).

$dest = Join-Path $env:ProgramFiles 'MoonlightPairingService'
$task = 'Moonlight Pairing Service'
$trayTask = 'Moonlight Pairing Service Tray'

$admin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
if (-not $admin) {
    Start-Process powershell -Verb RunAs -ArgumentList "-NoProfile -ExecutionPolicy Bypass -File `"$PSCommandPath`""
    exit
}

Write-Host '== Moonlight-Kopplungsdienst entfernen ==' -ForegroundColor Cyan

if (Get-ScheduledTask -TaskName $task -ErrorAction SilentlyContinue) {
    Stop-ScheduledTask -TaskName $task -ErrorAction SilentlyContinue
    Unregister-ScheduledTask -TaskName $task -Confirm:$false
    Write-Host 'Autostart entfernt.'
}
if (Get-ScheduledTask -TaskName $trayTask -ErrorAction SilentlyContinue) {
    Unregister-ScheduledTask -TaskName $trayTask -Confirm:$false
    Write-Host 'Tray-Symbol entfernt.'
}

Get-CimInstance Win32_Process -Filter "Name='pairing-service.exe' OR Name='pairing-tray.exe'" |
    Where-Object { $_.ExecutablePath -like "$dest*" } |
    ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }
Start-Sleep 1

Get-NetFirewallRule -DisplayName $task -ErrorAction SilentlyContinue | Remove-NetFirewallRule
Write-Host 'Firewall-Regel entfernt.'

if (Test-Path $dest) {
    Remove-Item $dest -Recurse -Force
    Write-Host "Ordner $dest geloescht."
}

Write-Host "`nFertig." -ForegroundColor Green
Read-Host 'Enter zum Schliessen'
