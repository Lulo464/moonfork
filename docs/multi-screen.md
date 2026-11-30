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
Clicking a paired, online PC (or choosing **Stream on Multiple Screens** in
its menu) opens the multi-screen panel in the main window.

Stream 1 uses this Moonlight's own pairing (and its normal Settings page);
only every further stream pairs its own client identity. Two screens
therefore need one extra pairing. Every card is one
stream with its own client identity, started and stopped by hand:

- **Start / Stop** per stream. Start them one after another: stream 1 first,
  the next once the previous one shows a picture. Each stream opens its own
  window on its screen. Closing the main window ends all streams.
- **Sound on / off** per stream, also while it runs (within about a second).
  Streams after the first start muted.
- **App** from a dropdown: Desktop, Remote Monitor and the host's apps as
  Moonlight last fetched them; **Other…** to type any name.
- **Screen, resolution, frame rate, window mode, free mouse** on the card.
  *Like the screen* uses the screen's own size and refresh rate.
- **More settings**: bitrate, video codec, decoder, HDR, YUV 4:4:4, V-Sync,
  frame pacing, VRR, audio channels, system key combos, multiple controllers
  and the performance overlay. *From this stream's settings* leaves a value
  to the stream's own Moonlight settings.
- **All settings…** opens Moonlight with that stream's identity, for every
  other setting.
- **Pair / Pair again**, a live pairing check (**Check again**), and **Add
  stream / Remove last stream**.
- Every stream pairs under its own name, `<computer> screen <n>`, so the
  streams are separate devices in Vibepollo. **Scaling** (Windows DPI) of a
  stream's virtual display is set there: per device with the
  `dd_virtual_display_scale` override under Devices, or in Windows display
  settings while it streams.

Under the hood each stream runs `moonlight --config-dir <identity> stream …`
with `--control-file`, a small INI file (`muted=true|false`) the panel writes
and the stream reads twice a second.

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
