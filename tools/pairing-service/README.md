# Moonlight pairing service

Pairs Moonlight (this fork) with the Vibepollo host it runs next to, without
anyone reading or typing a PIN:

1. In Moonlight's multi-screen panel, **Pairing → Pair automatically** opens
   the browser at this service, which sends you to your OpenID Connect
   provider (for example Pocket ID) to sign in.
2. For each stream that is not paired yet, the service asks Vibepollo for a
   one-time PIN (`/api/otp`) and hands PIN and passphrase to Moonlight, which
   pairs with them (`moonlight pair <host> --pin <otp>` with the passphrase in
   `MOONLIGHT_OTP_PASSPHRASE`).
3. The service then finds the new device in Vibepollo and gives it the
   configured permissions (Launch, mouse, keyboard, …), so streams do not fail
   with error 409.
4. Last, Moonlight sends where its screens sit relative to each other, and
   the service stores that as Vibepollo's display arrangement (Devices →
   Arrange client displays). **Arrange displays** in the panel does only
   this step, for example after moving a stream to another screen.

## Status page

`http://<PC>:47900/` shows whether the OIDC provider and Vibepollo answer,
the streams running right now (refreshed every 5 seconds), the host
settings multi-screen streaming needs, the Moonlight devices and recent
activity. **Sign in** (same OIDC provider; the session lasts 15 minutes)
unlocks the actions:

- **Stop all streams** disconnects every running stream.
- **Fix** sets the host settings that differ. Default checks:
  `remote_monitor_mute_audio = true`, `virtual_display_max_clients >= 2`
  (with `physical_displays = "keep"` also `virtual_display_layout = extended`); change them with `host_settings`
  (`{"key": "value"}`, `">=n"` for a minimum, `{}` checks nothing). Some
  settings apply only after Vibepollo restarts; the page says so.
- **Install now** when a newer release exists (Windows, a released build):
  the service downloads `MoonlightPairingService-<version>.zip` from the
  release, checks its SHA-256 against the digest GitHub lists, swaps its
  program file (keeping the configuration) and restarts its scheduled task.
  It checks for releases at start and every 6 hours; `update_repo` names
  the repository (default `Lulo464/moonfork`, `""` turns it off).

Actions are POSTs that must come from the page itself (Origin check).

## Several Moonlight devices

When more than one computer streams from the same host (a desktop and a
laptop, say), their displays get in each other's way in Vibepollo's
arrangement. So the device in use wins:

- After the first sign-in, Moonlight gets a **device token** (valid 90 days,
  stored on the client; the service keeps only its hash). It lets the
  device check in and arrange its displays, but not pair.
- Whenever the multi-screen panel opens, Moonlight checks in
  (`POST /api/checkin`). The service then:
  1. remembers which Vibepollo devices belong to this installation,
  2. disconnects and **disables** the devices of every other Moonlight
     installation (they stay paired),
  3. enables this installation's devices,
  4. drops the other installations' placements from the display
     arrangement and sets this installation's,
  5. sets stream 1's device so the host's own monitors go off while it
     streams (`physical_displays`, see below),
  6. turns Vibepollo's game frame cap off for its devices (`game_frame_cap`).
- Opening the panel on the other computer switches back, without pairing.
- **Not while another installation streams:** then the check-in is refused
  with `409 {"busy": true, "active_label"}` and nothing changes. Only a
  check-in with `"force": true` (the panel's **Take over** button) ends those
  streams and switches. A device token only exists after a sign-in with your
  OIDC provider, so nobody who merely knows the address can switch.
- Devices paired by hand (a phone, another Moonlight) belong to no
  installation and are never touched.

The status page lists the installations, their displays and which one is
active. `pairing-service -revoke <computer name or ID>` withdraws a device
token. Installations and tokens are kept in `state_file` (default
`pairing-service-state.json` next to the configuration).

The service's address defaults to the host itself on port 47900, so with
the service on the Vibepollo PC there is nothing to type. Opening that
address in a browser shows a status page: whether the OIDC provider and
Vibepollo answer, how to pair, the redirect URI to register and the latest
pairings.

The Vibepollo credentials stay in this service's configuration; Moonlight
only ever sees a one-time PIN that is valid for three minutes.

## Run it

Run it on the Vibepollo PC, so it reaches Vibepollo on `localhost`.

### With the installation package (Windows)

`MoonlightPairingService-<version>.zip` from the release (or the artifact of
the **Pairing service** workflow) holds `pairing-service.exe` and the files
of [`windows/`](windows):

1. Unpack it on the Vibepollo PC and fill in `pairing-service.json`: replace
   every `HIER_...` (see `LIESMICH.txt`).
2. Double-click `Installieren.cmd` and confirm the admin prompt. The script
   refuses while a placeholder is left and installs only if
   `pairing-service.exe -check` passes. It then copies the service to
   `C:\Program Files\MoonlightPairingService`, locks the configuration to
   SYSTEM and Administrators, starts the service with Windows (scheduled task
   as SYSTEM, restarted if it stops), allows TCP 47900 from the networks set
   at the top of `install.ps1`, and starts it.
3. To change the configuration later, edit `pairing-service.json` in the
   unpacked folder and run `Installieren.cmd` again. `Deinstallieren.cmd`
   removes everything.

The scripts are plain ASCII (Windows PowerShell 5.1 reads files without a BOM
as ANSI) and the `.cmd` files use CRLF; the **Pairing service** workflow
checks both and parses the scripts.

### By hand

1. Copy `config.example.json` to `pairing-service.json` next to
   `pairing-service.exe` and fill it in (see below).
2. Check the configuration:

   ```
   pairing-service.exe -config pairing-service.json -check
   ```

3. Start it:

   ```
   pairing-service.exe -config pairing-service.json
   ```

   To start it with Windows, add a Task Scheduler task "At startup" that runs
   this command (with "Run whether user is logged on or not").

Allow the port (default 47900) in Windows Firewall only from the networks
Moonlight comes from, for example the WireGuard subnet.

## Configuration

| Key | Meaning |
|---|---|
| `listen` | Address and port to listen on, e.g. the PC's WireGuard address `10.8.0.2:47900`, or `:47900` for all. |
| `public_url` | How Moonlight and the browser reach the service. The OIDC redirect URI is `<public_url>/oidc/callback`. |
| `tls_cert`, `tls_key` | Optional PEM files for HTTPS. Without them the service speaks HTTP: use it only through WireGuard or the LAN. |
| `oidc.issuer` | The provider's issuer URL, e.g. `https://id.example.com` for Pocket ID. |
| `oidc.client_id`, `oidc.client_secret` | The OIDC client. Leave the secret empty for a public client (PKCE). |
| `oidc.allowed_groups`, `allowed_emails`, `allowed_subjects` | Who may pair. Any match is enough; all empty lets every user of the provider pair. |
| `oidc.scopes` | Optional; default `openid profile email groups`. |
| `vibepollo.url` | Default `https://localhost:47990`. |
| `vibepollo.token` | A Vibepollo API token (recommended), or `username` and `password` of the web UI. |
| `vibepollo.cert_sha256` | Optional fingerprint of Vibepollo's web certificate. Empty skips the check, which is only safe for `localhost`. |
| `physical_displays` | The host's own monitors while the active device streams. `"off"` (default): stream 1's device gets the virtual display layout *exclusive* and always a virtual display, so the monitors go off and come back when the stream ends; Remote Monitor streams (screen 2 and on) extend stream 1's virtual display. Start stream 1 first (**Start all** does). `"on"`: layout *extended*, the monitors stay on. `"keep"`: the service does not touch the devices' display settings. |
| `game_frame_cap` | `"off"` (default): the service gives this installation's devices the per-device overrides `frame_limiter_enable = false` and `frame_limiter_auto_virtual_framegen = disabled`, so Vibepollo caps no game to the stream rate; the host renders as fast as it can and the stream sends the frame rate the client asked for (the virtual display then refreshes at the stream rate). Other overrides of the device stay. `"keep"`: Vibepollo's own settings apply. |
| `host_settings` | Vibepollo settings the status page checks and can fix (see above). |
| `auto_update` | Install a newer release on its own, at start and every 6 hours, and restart (Windows, released builds). Default `true`; `false` only shows it on the status page. |
| `tray` | Windows: a tray icon for every signed-in user. Default `true`. The service writes `pairing-tray.exe` next to itself at every start (a copy of itself marked as a GUI program, so it always has the service's version) and registers the sign-in task *Moonlight Pairing Service Tray* (members of Users, not elevated). The icon shows the version and state (green: running, amber: update available, red: service or Vibepollo not answering); a click opens the status page. The menu also shows the log and has **Check for updates**: the service looks for a newer release right away and, with `auto_update` on, installs it; a notification tells the result. After an update the icon restarts with the new version. |
| `update_repo` | Repository whose releases update the service. Default `Lulo464/moonfork`; `""` turns updates off. |
| `state_file` | Where installations and device tokens are kept. Default: `pairing-service-state.json` next to the configuration. |
| `permissions` | What a newly paired device may do: `list`, `view`, `launch`, `controller`, `touch`, `pen`, `mouse`, `keyboard`, `clipboard_set`, `clipboard_read`, `file_upload`, `file_download`, `server_cmd`. |

### Pocket ID

In Pocket ID, add an OIDC client:

- **Callback URL:** `<public_url>/oidc/callback`, e.g. `http://10.8.0.2:47900/oidc/callback`.
- Mark it as a **public client** (PKCE) and leave `client_secret` empty, or
  keep it confidential and copy its secret into the configuration.
- To limit pairing to some users, put them in a group (e.g. `streaming`),
  allow that group for the client and list it in `allowed_groups`.

### Vibepollo API token

In the Vibepollo web UI, open **API Tokens** (`https://localhost:47990/api-tokens`)
and create a token with only these routes:

- `/api/otp`: POST
- `/api/clients/list`: GET
- `/api/clients/update`: POST
- `/api/clients/display-layout`: GET and PUT (for arranging displays)
- `/api/clients/disconnect`: POST (for switching between devices)
- `/api/config`: GET and PATCH (for checking and fixing host settings)

## Endpoints

| Endpoint | Purpose |
|---|---|
| `GET /login?redirect_uri=http://127.0.0.1:<port>/callback&state=<x>` | Starts the sign-in; ends at Moonlight's loopback address with `token` (or `error`) and `state`. |
| `POST /api/pair/start` `{"device_name"}` | Makes a one-time PIN: `{"pairing_id", "pin", "passphrase", "expires_in"}`. One pairing at a time. |
| `POST /api/pair/finish` `{"pairing_id"}` | Finds the newly paired device and sets its permissions. |
| `POST /api/pair/cancel` `{"pairing_id"}` | Drops an unused one-time PIN. |
| `POST /api/layout` `{"devices": [{"uuid", "name"}], "placements": [{"device", "anchor", "edge", "alignment"}]}` | Places each stream's display next to another (`edge`: left, right, above, below; `alignment`: start, center, end). Devices are found by UUID, else by name; placements of other devices stay. Answers the devices' UUIDs. |
| `POST /api/device-token` `{"installation_id", "label"}` | After a browser sign-in: a device token for check-ins (90 days). |
| `POST /api/checkin` `{"installation_id", "label", "devices", "placements"}` | Makes this installation the active one (see above). Takes the device token. Answers `{"uuids", "disabled", "switched"}`. |
| `GET /` | Status page. |

The `/api` endpoints need `Authorization: Bearer <token>`: the session token
from the sign-in (15 minutes) or, for `/api/checkin` and `/api/layout`, the
device token.

## Build

```
go test ./...
GOOS=windows GOARCH=amd64 go build -o pairing-service.exe .
```

`./package.sh <version> <file.zip>` builds the Windows installation package
(`pairing-service.exe` plus `windows/`, flat). The **Release**
workflow attaches it to the release as `MoonlightPairingService-<version>.zip`;
the **Pairing service** workflow (started by hand) checks the service and
builds it as an artifact, `MoonlightPairingService-<commit>`.
