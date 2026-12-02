# Installiert den Moonlight-Kopplungsdienst aus diesem Ordner.
# Start: Doppelklick auf "Installieren.cmd" (fragt nach Adminrechten).

# Netze, aus denen der Dienst erreichbar sein soll (Firewall)
$AllowedNetworks = @('10.10.10.0/24', '10.50.10.0/24')

$ErrorActionPreference = 'Stop'
$src  = $PSScriptRoot
$dest = Join-Path $env:ProgramFiles 'MoonlightPairingService'
$task = 'Moonlight Pairing Service'

function Finish([int]$code) {
    Write-Host ''
    Read-Host 'Enter zum Schliessen'
    exit $code
}

# Adminrechte holen
$admin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
if (-not $admin) {
    Start-Process powershell -Verb RunAs -ArgumentList "-NoProfile -ExecutionPolicy Bypass -File `"$PSCommandPath`""
    exit
}

try {
    Write-Host '== Moonlight-Kopplungsdienst installieren ==' -ForegroundColor Cyan

    $exeSrc = Join-Path $src 'pairing-service.exe'
    $cfgSrc = Join-Path $src 'pairing-service.json'
    if (-not (Test-Path $exeSrc)) { throw "pairing-service.exe fehlt in $src" }
    if (-not (Test-Path $cfgSrc)) { throw "pairing-service.json fehlt in $src" }

    # Platzhalter aus der Vorlage noch drin?
    $raw = Get-Content $cfgSrc -Raw
    if ($raw -match 'HIER_|paste ') {
        throw 'pairing-service.json enthaelt noch Platzhalter (HIER_...). Bitte zuerst ausfuellen.'
    }

    Write-Host "`n-- Konfiguration pruefen --"
    & $exeSrc -config $cfgSrc -check
    if ($LASTEXITCODE -ne 0) { throw 'Die Pruefung ist fehlgeschlagen (siehe oben). Nichts installiert.' }

    Write-Host "`n-- Dateien nach $dest kopieren --"
    if (Get-ScheduledTask -TaskName $task -ErrorAction SilentlyContinue) {
        Stop-ScheduledTask -TaskName $task -ErrorAction SilentlyContinue
    }
    Get-CimInstance Win32_Process -Filter "Name='pairing-service.exe' OR Name='pairing-tray.exe'" |
        Where-Object { $_.ExecutablePath -like "$dest*" } |
        ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }
    for ($i = 0; $i -lt 20 -and (Get-Process pairing-service, pairing-tray -ErrorAction SilentlyContinue | Where-Object { $_.Path -like "$dest*" }); $i++) { Start-Sleep -Milliseconds 500 }

    New-Item -ItemType Directory -Force $dest | Out-Null
    Copy-Item $exeSrc, $cfgSrc $dest -Force
    $exe = Join-Path $dest 'pairing-service.exe'
    $cfg = Join-Path $dest 'pairing-service.json'
    $log = Join-Path $dest 'pairing-service.log'

    # Konfig enthaelt Secret und Token: nur SYSTEM und Administratoren
    icacls $cfg /inheritance:r /grant:r '*S-1-5-18:F' '*S-1-5-32-544:F' | Out-Null

    Write-Host '-- Autostart einrichten --'
    $action    = New-ScheduledTaskAction -Execute 'cmd.exe' -Argument "/c `"`"$exe`" -config `"$cfg`" >> `"$log`" 2>&1`"" -WorkingDirectory $dest
    $trigger   = New-ScheduledTaskTrigger -AtStartup
    $principal = New-ScheduledTaskPrincipal -UserId 'SYSTEM' -LogonType ServiceAccount -RunLevel Highest
    $settings  = New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero) -RestartCount 999 -RestartInterval (New-TimeSpan -Minutes 1) -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -StartWhenAvailable
    Register-ScheduledTask -TaskName $task -Action $action -Trigger $trigger -Principal $principal -Settings $settings -Force | Out-Null

    Write-Host "-- Firewall: TCP 47900 aus $($AllowedNetworks -join ', ') --"
    Get-NetFirewallRule -DisplayName $task -ErrorAction SilentlyContinue | Remove-NetFirewallRule
    New-NetFirewallRule -DisplayName $task -Direction Inbound -Protocol TCP -LocalPort 47900 -RemoteAddress $AllowedNetworks -Program $exe -Action Allow -Profile Any | Out-Null

    Write-Host '-- Dienst starten --'
    Start-ScheduledTask -TaskName $task
    Start-Sleep 3
    $running = Get-CimInstance Win32_Process -Filter "Name='pairing-service.exe'" | Where-Object { $_.ExecutablePath -like "$dest*" }
    if (-not $running) { throw "Der Dienst laeuft nicht. Siehe $log" }

    $url = ((Get-Content $cfg -Raw | ConvertFrom-Json).public_url)

    # Das Tray-Symbol (pairing-tray.exe) und seine Anmelde-Aufgabe richtet
    # der Dienst beim Start selbst ein, auch nach jedem Update.
    Write-Host "`nFertig. Der Dienst laeuft und startet mit Windows." -ForegroundColor Green
    Write-Host "Statusseite: $url"
    Write-Host "Log:         $log"
    Finish 0
} catch {
    Write-Host "`nFEHLER: $($_.Exception.Message)" -ForegroundColor Red
    Finish 1
}
