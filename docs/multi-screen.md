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

## In the Moonlight window

Right-click a paired host (or open its options) and choose **Stream on
Multiple Screens**. The dialog shows the client's screens to scale: click them
in the order you want, the first one shows the main app.

- **Pairing state** is asked from the host live (the same request a stream
  makes), so a screen the host no longer accepts shows *Not paired*.
  **Check again** repeats the query.
- **Pair** pairs a screen that has no pairing yet; Moonlight then shows the PIN
  to enter in the Vibepollo web interface. **Pair again** (click twice) throws
  the screen's client identity away and pairs a new one: use it when the host
  has lost the pairing. Remove the old entry in Vibepollo under Devices.
- Every screen pairs under its own name, `<computer> screen <n>`, so the
  screens are separate entries in Vibepollo's device list.
- **Resolution** and **Frame rate** are set per screen. *Like this screen*
  (the default) asks for the screen's own size and refresh rate, so the host
  creates a matching virtual display.
- **Scaling** (Windows DPI) of a screen's virtual display is set on the host:
  per device with the `dd_virtual_display_scale` override under Devices, or in
  Windows display settings while it streams (Vibepollo keeps that choice).

- **Wait before each further screen** (default 8 s): screens start one after
  another with this pause. Vibepollo sets up one stream at a time and answers
  others with "Another stream operation is still running" (503); Moonlight
  also retries that answer on its own for up to 45 seconds.

**Start** runs `moonlight multi` in the background.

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
