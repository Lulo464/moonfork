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
- Windows open borderless with absolute mouse mode, so the cursor moves
  between screens. Pass `--display-mode` or `--no-absolute-mouse` after `--`
  to change this.

## In the Moonlight window

Right-click a paired host (or open its options) and choose **Stream on
Multiple Screens**. The dialog shows the client's screens to scale: click them
in the order you want, the first one shows the main app. Every screen needs
its own pairing once (**Pair**; Moonlight then shows the PIN to enter in the
Vibepollo web interface). **Start** runs `moonlight multi` in the background.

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
| `--delay <s>` | Seconds before the monitor streams start. Default: 3. |
| `--keep-monitors` | Keep monitor streams when the main stream ends. |

`--config-dir <dir>` (or `MOONLIGHT_CONFIG_DIR`) also works on its own with
every Moonlight command: it keeps settings, the pairing identity and caches in
`<dir>`.

## Limits

- Streams are independent. Their latency can differ slightly.
- Games that need relative mouse input only work on one screen; start such a
  stream with `-- --no-absolute-mouse` or use a single screen.
- Keyboard input goes to the focused stream window.
