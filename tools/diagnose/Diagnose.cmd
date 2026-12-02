@echo off
rem Moonfork-Diagnose: sammelt Logs und Einstellungen von Moonfork, dem
rem Kopplungsdienst und Vibepollo in ein ZIP auf dem Desktop.
rem Passwoerter, Tokens und Schluessel werden vorher entfernt.
rem Doppelklick genuegt; das Skript fragt nach Adminrechten.
set "SELF=%~f0"
powershell -NoProfile -ExecutionPolicy Bypass -Command "$c = Get-Content -LiteralPath $env:SELF -Raw; $i = $c.LastIndexOf('#POWERSHELL#'); & ([ScriptBlock]::Create($c.Substring($i)))"
exit /b

#POWERSHELL#
$ErrorActionPreference = 'Continue'
$DiagnoseVersion = 'dev'

# Adminrechte: noetig fuer die Ordner von Dienst und Vibepollo.
$admin = ([Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
if (-not $admin) {
    Start-Process -FilePath $env:SELF -Verb RunAs
    exit
}

Write-Host '== Moonfork-Diagnose ==' -ForegroundColor Cyan

$stamp  = Get-Date -Format 'yyyyMMdd-HHmmss'
$name   = "Moonfork-Diagnose-$env:COMPUTERNAME-$stamp"
$work   = Join-Path $env:TEMP $name
$desk   = [Environment]::GetFolderPath('Desktop')
$zip    = Join-Path $desk "$name.zip"
$notes  = New-Object System.Collections.Generic.List[string]
New-Item -ItemType Directory -Force $work | Out-Null

# ---- Geheimnisse entfernen ---------------------------------------------
# Namen, deren Werte nie ins Paket gehoeren.
$secretNames = '(?i)(secret|token|password|passwd|passphrase|pkey|private|credential|authorization|cookie|certificate|srvcert|^key$|\\key$|_key$)'
function Redact-Text([string]$text) {
    if (-not $text) { return $text }
    # PEM-Bloecke (Zertifikate, Schluessel)
    $text = [regex]::Replace($text, '-----BEGIN [^-]+-----[\s\S]*?-----END [^-]+-----', '<entfernt: PEM>')
    # "name": "wert" (JSON) und name = wert (INI/conf)
    $text = [regex]::Replace($text, '(?im)("([^"]*(secret|token|password|passphrase|credential|authorization|cookie|pkey|private_key)[^"]*)"\s*:\s*)"[^"]*"', '$1"<entfernt>"')
    $text = [regex]::Replace($text, '(?im)^(\s*[^=\r\n#;]*(secret|token|password|passwd|passphrase|credential|authorization|cookie|pkey|private|certificate|srvcert|\bkey)\s*=\s*).+$', '$1<entfernt>')
    # Bearer-Tokens und Hex-Bloecke von Schluesseln in Logzeilen
    $text = [regex]::Replace($text, '(?i)(bearer\s+)[A-Za-z0-9._~+/=-]{8,}', '$1<entfernt>')
    $text = [regex]::Replace($text, '@ByteArray\([^)]{64,}\)', '@ByteArray(<entfernt>)')
    return $text
}
function Save-Text([string]$relative, [string]$text) {
    $path = Join-Path $work $relative
    New-Item -ItemType Directory -Force (Split-Path $path) | Out-Null
    [IO.File]::WriteAllText($path, (Redact-Text $text), (New-Object Text.UTF8Encoding $false))
}
# Textdatei kopieren, bei grossen Logs nur das Ende.
function Copy-TextFile([string]$source, [string]$relative, [int]$maxBytes = 8MB) {
    try {
        $info = Get-Item -LiteralPath $source -ErrorAction Stop
        $stream = [IO.File]::Open($source, 'Open', 'Read', 'ReadWrite')
        try {
            $start = [Math]::Max(0, $info.Length - $maxBytes)
            $stream.Seek($start, 'Begin') | Out-Null
            $reader = New-Object IO.StreamReader($stream)
            $text = $reader.ReadToEnd()
        } finally { $stream.Dispose() }
        if ($start -gt 0) { $text = "[... die ersten $start Bytes weggelassen ...]`r`n" + $text }
        Save-Text $relative $text
    } catch {
        $notes.Add("Nicht lesbar: $source ($($_.Exception.Message))")
    }
}
function Section([string]$title, $value) {
    $text = ($value | Out-String -Width 220)
    return "=== $title ===`r`n$text`r`n"
}
function Try-Run([scriptblock]$block) {
    try { & $block } catch { "Fehler: $($_.Exception.Message)" }
}

# ---- System --------------------------------------------------------------
Write-Host '-- System'
$sys = ''
$sys += Section 'Diagnose' "Version $DiagnoseVersion, erstellt $(Get-Date -Format o) auf $env:COMPUTERNAME"
$sys += Section 'Windows' (Try-Run { Get-CimInstance Win32_OperatingSystem | Select-Object Caption, Version, BuildNumber, OSArchitecture, LastBootUpTime })
$sys += Section 'CPU / RAM' (Try-Run { Get-CimInstance Win32_Processor | Select-Object Name, NumberOfCores, NumberOfLogicalProcessors; Get-CimInstance Win32_ComputerSystem | Select-Object Manufacturer, Model, @{n='RAM_GB';e={[math]::Round($_.TotalPhysicalMemory/1GB,1)}} })
$sys += Section 'Grafikkarten' (Try-Run { Get-CimInstance Win32_VideoController | Select-Object Name, DriverVersion, DriverDate, CurrentHorizontalResolution, CurrentVerticalResolution, CurrentRefreshRate, Status })
$sys += Section 'Bildschirme (Windows-Anordnung)' (Try-Run {
    Add-Type -AssemblyName System.Windows.Forms
    [System.Windows.Forms.Screen]::AllScreens | Select-Object DeviceName, Primary, @{n='Bounds';e={"$($_.Bounds.X),$($_.Bounds.Y) $($_.Bounds.Width)x$($_.Bounds.Height)"}}, BitsPerPixel })
$sys += Section 'Monitore (EDID)' (Try-Run { Get-CimInstance -Namespace root\wmi WmiMonitorID -ErrorAction Stop | ForEach-Object { [pscustomobject]@{ Instance = $_.InstanceName; Name = (($_.UserFriendlyName | Where-Object { $_ }) | ForEach-Object { [char]$_ }) -join ''; Active = $_.Active } } })
$sys += Section 'Netzwerk (IPv4)' (Try-Run { Get-NetIPAddress -AddressFamily IPv4 | Where-Object { $_.IPAddress -ne '127.0.0.1' } | Select-Object InterfaceAlias, IPAddress, PrefixLength })
$sys += Section 'Lauschende Ports (Moonlight/Vibepollo/Dienst)' (Try-Run { Get-NetTCPConnection -State Listen | Where-Object { $_.LocalPort -in 47984, 47989, 47990, 48010, 47900 } | Select-Object LocalAddress, LocalPort, @{n='Prozess';e={(Get-Process -Id $_.OwningProcess -ErrorAction SilentlyContinue).Path}} })
$sys += Section 'Prozesse' (Try-Run { Get-Process | Where-Object { $_.ProcessName -match '(?i)moonlight|pairing|sunshine|apollo|vibe|rtss|parsec|sudovda' } | Select-Object Id, ProcessName, Path, StartTime })
$sys += Section 'Dienste' (Try-Run { Get-Service | Where-Object { $_.Name -match '(?i)sunshine|apollo|vibe' -or $_.DisplayName -match '(?i)sunshine|apollo|vibe' } | Select-Object Name, DisplayName, Status, StartType })
$sys += Section 'Geplante Aufgaben' (Try-Run { Get-ScheduledTask | Where-Object { $_.TaskName -match '(?i)moonlight|vibe|sunshine|apollo' } | ForEach-Object { $i = $_ | Get-ScheduledTaskInfo; [pscustomobject]@{ Name = $_.TaskName; State = $_.State; LastRun = $i.LastRunTime; LastResult = $i.LastTaskResult } } })
$sys += Section 'Firewall-Regeln' (Try-Run { Get-NetFirewallRule | Where-Object { $_.DisplayName -match '(?i)moonlight|sunshine|apollo|vibe' } | Select-Object DisplayName, Enabled, Direction, Action, Profile })
Save-Text 'system.txt' $sys

# ---- Moonfork (Client) ---------------------------------------------------
Write-Host '-- Moonfork'
$client = ''
$exes = @()
$exes += Get-Process -Name Moonlight -ErrorAction SilentlyContinue | ForEach-Object { $_.Path }
foreach ($candidate in @("$env:ProgramFiles\Moonfork\Moonlight.exe", "$env:ProgramFiles\Moonlight Game Streaming\Moonlight.exe", "${env:ProgramFiles(x86)}\Moonlight Game Streaming\Moonlight.exe")) {
    if (Test-Path $candidate) { $exes += $candidate }
}
$exes = $exes | Where-Object { $_ } | Sort-Object -Unique
$client += Section 'Programme' (Try-Run { $exes | ForEach-Object { $v = (Get-Item $_).VersionInfo; [pscustomobject]@{ Pfad = $_; Version = $v.ProductVersion; Datei = $v.FileVersion; Portable = -not ($_ -like "$env:ProgramFiles*"); DLLs = @(Get-ChildItem (Split-Path $_) -Filter *.dll -ErrorAction SilentlyContinue).Count } } })
# Fehlende DLLs neben der Exe (z. B. SDL2.dll nach einem Update)
foreach ($exe in $exes) {
    $dir = Split-Path $exe
    $missing = @('SDL2.dll', 'libcrypto-3-x64.dll', 'Qt6Core.dll', 'Qt6Quick.dll', 'avcodec-62.dll') | Where-Object { -not (Test-Path (Join-Path $dir $_)) }
    if ($missing) { $client += "WARNUNG: in $dir fehlen: $($missing -join ', ')`r`n" }
}

# Einstellungen aus der Registry (ohne Zertifikat und Schluessel)
$regText = ''
foreach ($root in @('HKCU:\Software\Moonlight Game Streaming Project')) {
    if (-not (Test-Path $root)) { continue }
    foreach ($key in @(Get-Item $root) + @(Get-ChildItem $root -Recurse -ErrorAction SilentlyContinue)) {
        $regText += "[$($key.Name)]`r`n"
        foreach ($valueName in $key.GetValueNames()) {
            $value = $key.GetValue($valueName)
            if ($valueName -match $secretNames) { $value = '<entfernt>' }
            elseif ($value -is [byte[]]) { $value = "<$($value.Length) Bytes>" }
            elseif ("$value".Length -gt 400) { $value = "$value".Substring(0, 400) + '...' }
            $regText += "$valueName = $value`r`n"
        }
        $regText += "`r`n"
    }
}
if ($regText) { Save-Text 'moonfork\einstellungen-registry.txt' $regText } else { $notes.Add('Keine Moonfork-Einstellungen in der Registry (Portable oder nicht installiert).') }

# Logs aller Benutzer (Stream 1 / Hauptfenster) und der Multi-Screen-Slots
$logCount = 0
foreach ($userDir in Get-ChildItem 'C:\Users' -Directory -ErrorAction SilentlyContinue) {
    $temp = Join-Path $userDir.FullName 'AppData\Local\Temp'
    foreach ($log in Get-ChildItem $temp -Filter 'Moonlight-*.log' -ErrorAction SilentlyContinue | Sort-Object LastWriteTime -Descending | Select-Object -First 5) {
        Copy-TextFile $log.FullName "moonfork\logs\$($userDir.Name)\$($log.Name)" 4MB; $logCount++
    }
    $multi = Join-Path $userDir.FullName 'AppData\Roaming\Moonlight Game Streaming Project\Moonlight\multiscreen'
    if (Test-Path $multi) {
        foreach ($file in Get-ChildItem $multi -Recurse -File -ErrorAction SilentlyContinue | Where-Object { $_.Extension -in '.log', '.ini' }) {
            if ($file.Extension -eq '.log' -and $file.LastWriteTime -lt (Get-Date).AddDays(-7)) { continue }
            $relative = $file.FullName.Substring($multi.Length).TrimStart('\')
            Copy-TextFile $file.FullName "moonfork\multiscreen\$($userDir.Name)\$relative" 4MB; $logCount++
        }
    }
}
# Portable: Logs und Einstellungen liegen im Programmordner
foreach ($exe in $exes) {
    $dir = Split-Path $exe
    if (Test-Path (Join-Path $dir 'portable.dat')) {
        foreach ($file in Get-ChildItem $dir -File | Where-Object { $_.Name -like 'Moonlight-*.log' -or $_.Extension -eq '.ini' }) {
            Copy-TextFile $file.FullName "moonfork\portable\$($file.Name)" 4MB; $logCount++
        }
    }
}
$client += "Logs und INI-Dateien gesammelt: $logCount`r`n"
Save-Text 'moonfork\uebersicht.txt' $client

# ---- Kopplungsdienst ----------------------------------------------------
Write-Host '-- Kopplungsdienst'
$svcDir = Join-Path $env:ProgramFiles 'MoonlightPairingService'
if (Test-Path $svcDir) {
    $svc = ''
    $svc += Section 'Programm' (Try-Run { Get-ChildItem $svcDir -File | Select-Object Name, Length, LastWriteTime })
    $svcExe = Join-Path $svcDir 'pairing-service.exe'
    if (Test-Path $svcExe) { $svc += Section 'Version' (Try-Run { & $svcExe -version }) }
    $svc += Section 'Status (/status.json)' (Try-Run {
        $cfg = Get-Content (Join-Path $svcDir 'pairing-service.json') -Raw | ConvertFrom-Json
        (Invoke-WebRequest -UseBasicParsing -TimeoutSec 5 ($cfg.public_url.TrimEnd('/') + '/status.json')).Content })
    Save-Text 'kopplungsdienst\uebersicht.txt' $svc
    Copy-TextFile (Join-Path $svcDir 'pairing-service.log') 'kopplungsdienst\pairing-service.log'
    Copy-TextFile (Join-Path $svcDir 'pairing-service.json') 'kopplungsdienst\pairing-service.json'
    # State: Geraete und Zeiten, ohne Token-Hashes
    $statePath = Join-Path $svcDir 'pairing-service-state.json'
    if (Test-Path $statePath) {
        Save-Text 'kopplungsdienst\state.txt' (Try-Run {
            $state = Get-Content $statePath -Raw | ConvertFrom-Json
            "Aktiv: $($state.active)`r`n"
            $state.installations.PSObject.Properties | ForEach-Object { "$($_.Name): $($_.Value.label), UUIDs $($_.Value.uuids -join ', '), zuletzt $($_.Value.last_seen)" }
            "Geraete-Tokens: $(@($state.tokens).Count)"
        } | Out-String)
    }
} else {
    $notes.Add("Kein Kopplungsdienst in $svcDir.")
}

# ---- Vibepollo -----------------------------------------------------------
Write-Host '-- Vibepollo'
$vpRoot = $null
$candidates = @("$env:ProgramFiles\Apollo", "$env:ProgramFiles\Vibepollo", "$env:ProgramFiles\Vibeshine", "$env:ProgramFiles\Sunshine")
$candidates += Get-Process -Name sunshine -ErrorAction SilentlyContinue | ForEach-Object { Split-Path $_.Path }
foreach ($candidate in $candidates) {
    if ($candidate -and (Test-Path (Join-Path $candidate 'sunshine.exe'))) { $vpRoot = $candidate; break }
}
if ($vpRoot) {
    $vp = ''
    $vpExe = Join-Path $vpRoot 'sunshine.exe'
    $vp += Section 'Programm' (Try-Run { $v = (Get-Item $vpExe).VersionInfo; [pscustomobject]@{ Pfad = $vpExe; Version = $v.ProductVersion; Datei = $v.FileVersion } })
    $config = Join-Path $vpRoot 'config'
    # Statusdateien: nur pruefen, nicht mitnehmen (sie enthalten Zertifikate und Tokens)
    $checks = foreach ($state in Get-ChildItem $config -Filter '*_state.json*' -ErrorAction SilentlyContinue) {
        $bytes = [IO.File]::ReadAllBytes($state.FullName)
        $zero = ($bytes.Length -gt 0) -and (@($bytes | Where-Object { $_ -ne 0 } | Select-Object -First 1).Count -eq 0)
        $valid = $false
        try { [IO.File]::ReadAllText($state.FullName) | ConvertFrom-Json | Out-Null; $valid = $true } catch { }
        [pscustomobject]@{ Datei = $state.Name; Bytes = $bytes.Length; Geaendert = $state.LastWriteTime; JSON_gueltig = $valid; Nur_Nullbytes = $zero }
    }
    $vp += Section 'Statusdateien (Inhalt nicht enthalten)' $checks
    if ($checks | Where-Object { -not $_.JSON_gueltig -and $_.Datei -like '*.json' }) {
        $vp += "WARNUNG: eine Statusdatei ist kein gueltiges JSON. API-Tokens und Anmeldungen gehen dann bei jedem Neustart verloren.`r`n"
    }
    Save-Text 'vibepollo\uebersicht.txt' $vp
    foreach ($file in Get-ChildItem $config -File -ErrorAction SilentlyContinue) {
        if ($file.Name -like '*_state.json*' -or $file.Extension -in '.pem', '.key', '.crt') { continue }
        if ($file.Extension -in '.log', '.conf', '.txt') { Copy-TextFile $file.FullName "vibepollo\$($file.Name)" }
        elseif ($file.Name -eq 'apps.json') { Copy-TextFile $file.FullName "vibepollo\$($file.Name)" 2MB }
    }
    foreach ($log in Get-ChildItem (Join-Path $config 'logs') -File -ErrorAction SilentlyContinue | Sort-Object LastWriteTime -Descending | Select-Object -First 5) {
        Copy-TextFile $log.FullName "vibepollo\logs\$($log.Name)"
    }
} else {
    $notes.Add('Kein Vibepollo gefunden.')
}

# ---- Packen ----------------------------------------------------------------
$readme = @"
Moonfork-Diagnose $DiagnoseVersion von $env:COMPUTERNAME, $(Get-Date -Format 'dd.MM.yyyy HH:mm')

Enthalten (soweit vorhanden):
  system.txt          Windows, Grafikkarten, Bildschirme, Netzwerk, Ports,
                      Prozesse, Dienste, geplante Aufgaben, Firewall
  moonfork\           Version, Einstellungen, Logs, Multi-Screen-Slots
  kopplungsdienst\    Version, Status, Log, Konfiguration, Geraete
  vibepollo\          Version, Pruefung der Statusdateien, Logs, Konfiguration

Entfernt: Passwoerter, Tokens, Client-Secret, Passphrase, Zertifikate und
Schluessel. Die Statusdateien von Vibepollo sind nicht enthalten, nur ihre
Pruefung. Bitte vor dem Weitergeben trotzdem kurz ansehen.

Hinweise:
$(($notes | ForEach-Object { "  - $_" }) -join "`r`n")
"@
Save-Text 'LIESMICH.txt' $readme

Write-Host '-- Packen'
if (Test-Path $zip) { Remove-Item $zip -Force }
Compress-Archive -Path (Join-Path $work '*') -DestinationPath $zip -CompressionLevel Optimal
Remove-Item $work -Recurse -Force -ErrorAction SilentlyContinue

Write-Host ''
Write-Host "Fertig: $zip" -ForegroundColor Green
Write-Host 'Diese Datei kannst du weitergeben. Passwoerter, Tokens und Schluessel sind entfernt.'
Start-Process explorer.exe "/select,`"$zip`""
Write-Host ''
Read-Host 'Enter zum Schliessen'
