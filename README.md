# Moonfork – Moonlight für mehrere Bildschirme

Moonfork ist ein Fork von [Nonarys Moonlight-qt](https://github.com/Nonary/moonlight-qt) für
[Vibepollo](https://github.com/Nonary/Vibepollo). Er streamt **einen** Host auf **mehrere**
Bildschirme des Clients. Jeder Bildschirm bekommt einen eigenen Stream: Stream 1 zeigt den
Desktop, jeder weitere einen virtuellen Monitor (Remote Monitor), der den Desktop des Hosts
erweitert.

[![Neuestes Release](https://img.shields.io/github/v/release/Lulo464/moonfork)](https://github.com/Lulo464/moonfork/releases)

## Was es kann

- **Multi-Screen-Panel**: Ein Klick auf den PC öffnet es. Du startest, stoppst und
  stummschaltest jeden Stream einzeln. Pro Stream lassen sich Bildschirm, App, Auflösung, Hz,
  Bitrate, Codec, HDR und mehr einstellen.
- **„Alle starten“**: Startet die Streams nacheinander. Der nächste startet erst, wenn der
  vorige wirklich ein Bild zeigt.
- **Automatische Kopplung**: Du meldest dich einmal im Browser an (Pocket ID oder ein
  anderer OIDC-Anbieter). Danach werden alle Streams ohne PIN gekoppelt und bekommen in
  Vibepollo ihre Rechte (Launch, Maus, Tastatur, …). Das gilt auch für einen PC, der noch nie
  gekoppelt war.
- **Bildschirmanordnung**: Moonfork überträgt, wie deine Bildschirme nebeneinander stehen,
  in Vibepollos Anordnung (Devices → Arrange client displays).
- **Mehrere Geräte**: Das Gerät, auf dem du das Panel öffnest, wird zum aktiven. Die
  Bildschirme der anderen Moonfork-Geräte schaltet Vibepollo ab; gekoppelt bleiben sie.
  Streamt gerade ein anderes Gerät, passiert das nur, wenn du ausdrücklich auf
  **„Übernehmen“** klickst.
- **Updates**: Beim Start fragt Moonfork bei einer neuen Version „Jetzt aktualisieren?“ mit
  **Ja**, **Nein** und **Nie**. „Ja“ lädt das passende Paket (Installer, Portable-ZIP oder
  AppImage), prüft die Prüfsumme, aktualisiert und startet neu. Unter About steht die neueste
  Version im Web.
- **Kopplungsdienst mit Statusseite** (auf dem Vibepollo-PC). Die Seite zeigt, wer gerade
  streamt, und prüft die nötigen Vibepollo-Einstellungen. Nach dem Anmelden kannst du dort
  alle Streams beenden und Einstellungen korrigieren. Neue Versionen installiert der Dienst
  selbst (beim Start und alle 6 Stunden, `auto_update`).

Dazu kommt alles, was Moonlight sonst kann: Hardware-Dekodierung, H.264/HEVC/AV1, HDR,
Surround, Controller und mehr.

## Download

Alle Dateien gibt es unter **[Releases](https://github.com/Lulo464/moonfork/releases)**:

| Datei | Wofür |
|---|---|
| `MoonlightSetup-<version>.exe` | Moonfork für Windows (Installer) |
| `MoonlightPortable-x64-<version>.zip` | Moonfork für Windows ohne Installation |
| `Moonlight-<version>-x86_64.AppImage` | Moonfork für Linux |
| `MoonlightPairingService-<version>.zip` | Kopplungsdienst für den PC, auf dem Vibepollo läuft |
| `MoonforkDiagnose-<version>.zip` | Diagnose: sammelt Logs und Einstellungen (ohne Passwörter, Tokens, Schlüssel) in ein ZIP zum Weitergeben |

## Schnellstart

1. **Vibepollo vorbereiten.** Für mehrere Bildschirme braucht Vibepollo diese Einstellungen:
   - `remote_monitor_mute_audio = true`.
   - `virtual_display_max_clients` mindestens 2.

   Die Statusseite des Kopplungsdienstes prüft das und setzt es auf Knopfdruck. Die eigenen
   Monitore des Hosts schaltet der Dienst während des Streams ab (`physical_displays`, siehe
   [Dokumentation des Kopplungsdienstes](tools/pairing-service/README.md)).
2. **Kopplungsdienst auf dem Vibepollo-PC installieren.**
   1. `MoonlightPairingService-<version>.zip` entpacken.
   2. In `pairing-service.json` alle `HIER_...` ausfüllen.
   3. `Installieren.cmd` doppelklicken.

   Die Schritte stehen in [`LIESMICH.txt`](tools/pairing-service/windows/LIESMICH.txt).
   Dafür brauchst du:
   - in **Pocket ID** einen OIDC-Client mit der Callback-URL `http://<PC>:47900/oidc/callback`,
   - in **Vibepollo** ein API-Token mit den Routen aus `LIESMICH.txt`. Wie du es per Befehl
     anlegst, steht in der [Dokumentation des Kopplungsdienstes](tools/pairing-service/README.md).
3. **Koppeln.** In Moonfork auf den PC klicken, den Reiter **Kopplung** wählen und
   **„Automatisch koppeln“** klicken. Die Adresse des Dienstes ist schon eingetragen. Melde
   dich im Browser an, fertig.
4. **Streamen.** **„Alle starten“** klicken, oder die Streams einzeln starten.

Ohne Kopplungsdienst geht es auch klassisch: **„Mit PIN koppeln“** im Menü des PCs oder im
Panel. Die PIN gibst du dann im Vibepollo-Webinterface ein. Die Rechte (Launch, Maus,
Tastatur) setzt du in diesem Fall unter Devices selbst, sonst kommt Fehler 409.

## Release bauen

Gebaut wird nur, wenn du es startest. Es läuft kein Workflow automatisch.

1. **Actions → Release → Run workflow**.
2. Bei **Version** z. B. `6.3.0` eintragen. Die Version muss die Form `x.y.z` haben und
   höher sein als die letzte. Daran erkennt die Update-Prüfung neue Versionen.
3. Anhaken, was gebaut werden soll: **Windows**, **Linux**, **Kopplungsdienst**,
   **Diagnose** (standardmäßig alles).

Alles Gebaute landet im Release `v<version>`. Startest du dieselbe Version noch einmal,
werden Dateien ergänzt oder ersetzt.

## Lokal bauen

**Windows**
- Visual Studio 2022 mit „Desktopentwicklung mit C++“.
- Qt 6.11.1 (`msvc2022_64`), z. B. über `aqt install-qt windows desktop 6.11.1 win64_msvc2022_64`.
- 7-Zip im `PATH`.

Dann in einer Eingabeaufforderung im Repo:

```bat
git submodule update --init --recursive
powershell -ExecutionPolicy Bypass -File setup-deps.ps1
set PATH=C:\Qt\6.11.1\msvc2022_64\bin;%PATH%
scripts\build-arch.bat Release x64
```

Ergebnis:
- `build\deploy-x64-release\Moonlight.exe`
- `build\installer-x64-release\MoonlightPortable-x64-<version>.zip`

**Linux** (Debian/Ubuntu)

```sh
sudo apt install qt6-base-dev qt6-declarative-dev libqt6svg6-dev qt6-wayland \
  qml6-module-qtquick-controls qml6-module-qtquick-templates qml6-module-qtquick-layouts \
  qml6-module-qtqml-workerscript qml6-module-qtquick-window qml6-module-qtquick \
  libegl1-mesa-dev libgl1-mesa-dev libopus-dev libsdl2-dev libsdl2-ttf-dev libssl-dev \
  libavcodec-dev libavformat-dev libswscale-dev libva-dev libvdpau-dev libxkbcommon-dev \
  wayland-protocols libdrm-dev
git submodule update --init --recursive
qmake6 moonlight-qt.pro && make release
```

Das Programm liegt danach in `app/moonlight`.

**Kopplungsdienst** (Go, ohne Abhängigkeiten)

```sh
cd tools/pairing-service
go test ./...
./package.sh 6.3.0 MoonlightPairingService-6.3.0.zip
```

## Dokumentation

- [Mehrere Bildschirme](docs/multi-screen.md): das Panel, „Alle starten“, die Kopplung, die
  Updates und die Kommandozeile (`moonlight screens`, `moonlight multi`,
  `moonlight pair --pin … --passphrase …`).
- [Kopplungsdienst](tools/pairing-service/README.md): Konfiguration, Pocket ID, Vibepollo-Token,
  Statusseite, mehrere Geräte, Schnittstellen.

## Basiert auf

- [Moonlight](https://github.com/moonlight-stream/moonlight-qt) von moonlight-stream
- [Moonlight-qt von Nonary](https://github.com/Nonary/moonlight-qt) mit VRR-Verbesserungen
- [Vibepollo](https://github.com/Nonary/Vibepollo) als Host (Remote Monitor, Einmal-PIN, API-Tokens)

Lizenz: GPLv3, siehe [LICENSE](LICENSE).
