# Multi-screen streaming with Vibepollo

Moonlight can stream one Vibepollo host across several screens of the client.
Every screen shows its own stream. The first screen streams the main app
(Desktop by default). Every further screen streams **Remote Monitor**, which
makes Vibepollo add a virtual display that extends the host desktop.

## How it works

- moonlight-common-c holds one connection per process, so `moonlight multi`
  starts one Moonlight process per screen and watches them.
- Vibepollo allows one normal app and one Remote Monitor per paired client.
  Every process therefore uses its own client identity: a separate
  `--config-dir` below the profile directory (`client-1`, `client-2`, ...).
  Identities belong to positions in `--screens`, not to screen numbers, so
  moving a stream to another screen needs no new pairing.
- `--screen N` places a stream window on screen `N` of `moonlight screens`.
- `moonlight list` exits with 2 when the host does not accept the pairing and
  with 3 when the host is unreachable, which the dialog uses for its live
  pairing check.
- Windows open borderless with absolute mouse mode, so the cursor moves
  between screens. Pass `--display-mode` or `--no-absolute-mouse` after `--`
  to change this.

## In the Moonlight window: the multi-screen panel

The main window has only **PCs** and **Settings**; there is no game library.
Clicking an online PC (or choosing **Stream on Multiple Screens** in its
menu) opens the multi-screen panel in the main window. A PC that is not
paired yet opens on the **Pairing** tab, where **Pair automatically** pairs
every stream, stream 1 included; **Pair with PIN** there, or in the PC's
menu, pairs stream 1 the classic way.

Stream 1 uses this Moonlight's own pairing (and its normal Settings page);
only every further stream pairs its own client identity. Two screens
therefore need one extra pairing.

**Left side**

- **Your screens**: the client's screens to scale, numbered with the stream
  on them; green while it runs. Clicking one selects its stream.
- **One row per stream**: app, screen and mode, state, a loudspeaker button
  (sound on/off, also while it runs) and **Start / Stop**. Start the streams
  one after another: stream 1 first, the next once the previous one shows a
  picture. Each stream opens its own window on its screen. Closing the main
  window ends all streams. Streams after the first start muted.
- **+ Add stream / Remove last**.
- **Start all** (top right) starts every stream that does not run yet, one
  after another: the next one only once the previous shows a picture (the
  stream reports its first decoded frame in `stream-status.ini` next to its
  control file). If a stream ends first or shows no picture within 90
  seconds, the rest is not started. **Stop all** also cancels it.

**Right side**: the selected stream, with sound and Start/Stop in its header
and its settings in four tabs. Changes apply the next time the stream starts.

- **General**: app (Desktop, Remote Monitor, the host's apps, or *Other…* to
  type a name), screen, window mode, moving the mouse freely.
- **Picture**: resolution and frame rate (*Like the screen* by default),
  bitrate (0 = automatic), video codec, decoder, HDR, YUV 4:4:4, V-Sync, frame
  pacing, VRR.
- **Sound & input**: sound, audio channels, system key combos, multiple
  controllers, performance overlay.
- **Pairing**: live pairing state and **Check again**, **Pair
  automatically** (see below), **Pair** / **Pair again** (further streams
  only), **All Moonlight settings** for every other setting, and notes on
  Vibepollo permissions and scaling.

*Settings* / *From this stream's settings* leaves a value to the stream's own
Moonlight settings. Every stream pairs under its own name,
`<computer> screen <n>`, so the streams are separate devices in Vibepollo.
**Scaling** (Windows DPI) of a stream's virtual display is set there: per
device with the `dd_virtual_display_scale` override under Devices, or in
Windows display settings while it streams.

Under the hood each stream runs `moonlight [--config-dir <identity>] stream …`
with `--control-file`, a small INI file (`muted=true|false`) the panel writes
and the stream reads twice a second.

## Automatic pairing

With the pairing service (`tools/pairing-service`, see its README) running
next to Vibepollo, nobody needs to read or type a PIN:

1. Under **Pairing → Pair automatically** the service's address is filled
   in already: the host's address on port 47900. Change it only when the
   service runs elsewhere. Click the button.
2. Sign in in the browser (OpenID Connect, e.g. Pocket ID).
3. Moonlight pairs every stream that is not paired yet, one after another,
   with a one-time PIN from Vibepollo; the service gives each new device its
   permissions (Launch, mouse, keyboard, …).
4. Then Moonlight sends how its screens sit next to each other, and the
   service stores it as Vibepollo's display arrangement (Devices → Arrange
   client displays). **Arrange displays** repeats only this step, for
   example after moving a stream to another screen; it applies when the
   streams start next. A sign-in is reused for 14 minutes.

With more than one Moonlight computer on the same host, the one in use
wins: whenever the panel opens, Moonlight checks in with the service, which
disables the displays of the other Moonlight computers in Vibepollo (they
stay paired) and sets this computer's arrangement. Opening the panel on the
other computer switches back, but not while the other computer streams:
then the panel says so and offers **Take over**, which ends those streams.
A line on the left of the panel shows the state. This needs one sign-in through **Pair automatically**; after it,
check-ins need no browser for 90 days.

Pairing with a one-time PIN also works by hand:
`MOONLIGHT_OTP_PASSPHRASE=<passphrase> moonlight pair <host> --pin <otp>`
pairs without a window and exits with 0 (paired), 1 (failed) or 4 (paired
before).

## Updates

Moonlight looks for newer releases of this fork (`Lulo464/moonfork`) at
start. When there is one, a question opens: **Yes** updates now, **No** asks
again next start, **Never** stops asking (*Settings → About → Ask to update
when a new version is found* turns it back on). The toolbar keeps an
**Install update x.y.z** button either way.

Updating downloads the package for this kind of install, checks it against
the SHA-256 that GitHub lists for the file, puts it in place and starts
Moonlight again:

| Install | Package | How |
|---|---|---|
| Windows installer | `MoonlightSetup-x.y.z.exe` | Ends Moonlight and its streams, runs the installer (passive; Windows asks for administrator rights). |
| Windows portable folder | `MoonlightPortable-x64-x.y.z.zip` | Ends Moonlight and its streams from that folder, unpacks the ZIP over it. Settings stay. |
| Linux AppImage | `Moonlight-x.y.z-x86_64.AppImage` | Replaces the AppImage file. |

The portable folder and the AppImage must be writable by the user; otherwise
the question opens the release page instead. The question does not appear
while a stream runs. Builds from source or from a distribution package do
not check for updates. **Settings → About** shows the newest version online.

## Building a release

Release versions are `x.y.z` and must grow, starting above 6.2.0 (for
example 6.3.0): the version becomes the Windows installer version and the
updater compares it. The workflow refuses anything else.

Builds only run when you start them. **Actions → Release → Run workflow**
asks for the version and what to build (all ticked by default):

- **Windows**: `MoonlightSetup-<version>.exe` and
  `MoonlightPortable-x64-<version>.zip`
- **Linux**: `Moonlight-<version>-x86_64.AppImage`
- **Pairing service**: `MoonlightPairingService-<version>.zip`

Everything built goes into the GitHub release `v<version>`, with notes
generated from the commits since the previous release; if a part fails,
nothing is published. Running it again with the same version adds or
replaces files of that release, so a missing part can be built later. No
workflow runs on its own (no push, pull request or schedule triggers).

## Setup from the command line

1. List the screens of the client:

   ```
   moonlight screens
   ```

2. Pair one client identity per screen. Moonlight shows a PIN for each;
   enter it in the Vibepollo web UI:

   ```
   moonlight multi <host> --screens 0,1,2 --pair
   ```

3. Stream:

   ```
   moonlight multi <host> --screens 0,1,2
   ```

   Options after `--` go to every stream, for example
   `moonlight multi <host> --screens 0,1 -- --1440 --fps 120`.

Recommended host settings:

- **Permissions:** Vibepollo gives every client paired after the first one
  only *view* and *list* rights. Give each `<computer> screen <n>` device the
  **Launch** permission and mouse and keyboard input under **Devices**, or its
  stream fails with error 409 ("Remote session action conflicts with this
  client's current session state") and input does not reach the host.

- `remote_monitor_mute_audio = true`, so only the main stream plays audio.
- On Windows, arrange the client displays under
  **Devices → Arrange client displays** to match the physical layout.
- `virtual_display_max_clients` limits the number of virtual displays
  (default 4, at most 8).

## Options

| Option | Meaning |
|---|---|
| `--screens 0,1,2` | Screens to use, main app first. Default: every screen. |
| `--app <name>` | App on the first screen. Default: `Desktop`. |
| `--monitor-app <name>` | App on further screens. Default: `Remote Monitor`. |
| `--profile-dir <dir>` | Where client identities live. Default: the app data directory + `/multiscreen`. |
| `--pair`, `--pin <pin>` | Pair every identity, then exit. |
| `--delay <s>` | Seconds to wait before each further screen starts. Default: 8. |
| `--keep-monitors` | Keep monitor streams when the main stream ends. |
| `--resolutions native,2560x1440` | Resolution per screen. Default: `native` (the screen's own). |
| `--fps native,120` | Frame rate per screen. Default: `native` (the screen's refresh rate). |

`--config-dir <dir>` (or `MOONLIGHT_CONFIG_DIR`) also works on its own with
every Moonlight command: it keeps settings, the pairing identity and caches in
`<dir>`.

## Limits

- Streams are independent. Their latency can differ slightly.
- Games that need relative mouse input only work on one screen; start such a
  stream with `-- --no-absolute-mouse` or use a single screen.
- Keyboard input goes to the focused stream window.
