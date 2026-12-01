package main

import (
	"html/template"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type eventKind string

const (
	eventInfo  eventKind = "info"
	eventOK    eventKind = "ok"
	eventError eventKind = "error"
)

type event struct {
	When   time.Time
	Kind   eventKind
	TextDE string
	TextEN string
	Detail string
}

const maxEvents = 30

// event records activity for the status page (and the log).
func (s *server) event(kind eventKind, de, en, detail string) {
	if kind == eventError {
		log.Printf("%s: %s", en, detail)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.events = append(s.events, event{When: time.Now(), Kind: kind, TextDE: de, TextEN: en, Detail: detail})
	if len(s.events) > maxEvents {
		s.events = s.events[len(s.events)-maxEvents:]
	}
}

// German when the browser prefers it, else English.
func german(r *http.Request) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(r.Header.Get("Accept-Language"))), "de")
}

type check struct {
	OK     bool
	Title  string
	Value  string
	Detail string
}

type deviceRow struct {
	Label    string
	Active   bool
	Displays []string
	LastSeen time.Time
}

type pageData struct {
	// Who signed in on the status page, or "".
	User        string
	Update      *releaseInfo
	Running     []runningStream
	Settings    []hostSetting
	SettingsErr string
	SettingsBad bool
	Devices     []deviceRow
	DE          bool
	Title       string
	Lead        string
	Kind        string // ok, error or empty, for message pages
	Status      bool
	Checks      []check
	Service     string
	Steps       []string
	Setup       [][2]string
	Perms       []string
	Events      []event
	Version     string
}

func (d pageData) T(de, en string) string {
	if d.DE {
		return de
	}
	return en
}

func (d pageData) EventText(e event) string {
	if d.DE {
		return e.TextDE
	}
	return e.TextEN
}

func (d pageData) Ago(t time.Time) string {
	since := time.Since(t).Round(time.Second)
	switch {
	case since < time.Minute:
		return d.T("gerade eben", "just now")
	case since < time.Hour:
		n := int(since.Minutes())
		return d.T("vor ", "") + itoa(n) + d.T(" Min.", " min ago")
	case since < 24*time.Hour:
		n := int(since.Hours())
		return d.T("vor ", "") + itoa(n) + d.T(" Std.", " h ago")
	}
	return t.Format("02.01.2006 15:04")
}

func itoa(n int) string { return strconv.Itoa(n) }

var pageTemplate = template.Must(template.New("page").Parse(`<!doctype html>
<html lang="{{if .DE}}de{{else}}en{{end}}">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
{{if .Status}}<meta http-equiv="refresh" content="60">{{end}}
<title>{{.Title}}</title>
<style>
:root {
  --bg: #f4f5f7; --card: #ffffff; --text: #1c2026; --muted: #5d6673; --line: #e3e6ea;
  --accent: #3b6fd8; --ok: #1f9d55; --ok-bg: #e6f6ed; --err: #c93a3a; --err-bg: #fbeaea;
  --info-bg: #eaf0fb; --code: #eef0f3;
}
@media (prefers-color-scheme: dark) {
  :root {
    --bg: #12151a; --card: #1b1f26; --text: #e7eaee; --muted: #98a2af; --line: #2a303a;
    --accent: #7aa2f7; --ok: #4cc38a; --ok-bg: #18302a; --err: #f07070; --err-bg: #3a1e22;
    --info-bg: #1d2638; --code: #242a33;
  }
}
* { box-sizing: border-box; }
body { margin: 0; background: var(--bg); color: var(--text);
  font: 15px/1.5 system-ui, -apple-system, "Segoe UI", Roboto, sans-serif; }
main { max-width: 860px; margin: 0 auto; padding: 32px 16px 48px; }
header { display: flex; align-items: center; gap: 14px; margin-bottom: 24px; }
.logo { width: 44px; height: 44px; border-radius: 12px; background: var(--accent); flex: none;
  display: grid; place-items: center; }
.logo svg { width: 26px; height: 26px; }
h1 { font-size: 22px; margin: 0; }
.sub { color: var(--muted); margin: 2px 0 0; }
h2 { font-size: 15px; margin: 0 0 12px; text-transform: uppercase; letter-spacing: .04em; color: var(--muted); }
section { background: var(--card); border: 1px solid var(--line); border-radius: 14px; padding: 20px; margin-bottom: 16px; }
.grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(220px, 1fr)); gap: 12px; }
.check { border: 1px solid var(--line); border-radius: 12px; padding: 14px; display: flex; gap: 12px; }
.dot { width: 12px; height: 12px; border-radius: 50%; margin-top: 5px; flex: none; background: var(--err); }
.dot.ok { background: var(--ok); box-shadow: 0 0 0 4px var(--ok-bg); }
.dot:not(.ok) { box-shadow: 0 0 0 4px var(--err-bg); }
.check b { display: block; }
.check span { color: var(--muted); font-size: 13px; word-break: break-word; }
ol.steps { list-style: none; counter-reset: s; margin: 0; padding: 0; }
ol.steps li { counter-increment: s; position: relative; padding: 0 0 14px 40px; }
ol.steps li::before { content: counter(s); position: absolute; left: 0; top: -1px; width: 28px; height: 28px;
  border-radius: 50%; background: var(--info-bg); color: var(--accent); font-weight: 700; display: grid; place-items: center; }
code, .url { font-family: ui-monospace, "Cascadia Code", Consolas, monospace; background: var(--code);
  padding: 2px 6px; border-radius: 6px; font-size: 13px; word-break: break-all; }
.url { display: inline-block; padding: 6px 10px; font-size: 14px; }
table { width: 100%; border-collapse: collapse; }
td { padding: 8px 0; border-top: 1px solid var(--line); vertical-align: top; }
td:first-child { color: var(--muted); width: 40%; padding-right: 12px; }
tr:first-child td { border-top: 0; }
.chips { display: flex; flex-wrap: wrap; gap: 6px; }
.chip { background: var(--info-bg); color: var(--accent); border-radius: 999px; padding: 2px 10px; font-size: 13px; }
ul.events { list-style: none; margin: 0; padding: 0; }
ul.events li { display: flex; gap: 10px; padding: 8px 0; border-top: 1px solid var(--line); }
ul.events li:first-child { border-top: 0; }
.when { color: var(--muted); font-size: 13px; min-width: 92px; }
.detail { color: var(--muted); font-size: 13px; display: block; word-break: break-word; }
.empty { color: var(--muted); }
.message { text-align: center; padding: 40px 20px; }
.message .big { width: 64px; height: 64px; border-radius: 50%; margin: 0 auto 16px; display: grid; place-items: center;
  background: var(--info-bg); color: var(--accent); font-size: 30px; font-weight: 700; }
.message.ok .big { background: var(--ok-bg); color: var(--ok); }
.message.error .big { background: var(--err-bg); color: var(--err); }
.message h1 { margin-bottom: 8px; }
.message p { color: var(--muted); max-width: 520px; margin: 0 auto; }
footer { color: var(--muted); font-size: 13px; text-align: center; margin-top: 24px; }
.who { margin-left: auto; text-align: right; font-size: 13px; color: var(--muted); }
.who form { display: inline; }
button, a.button { font: inherit; font-size: 14px; border-radius: 10px; padding: 7px 14px; border: 1px solid var(--line);
  background: var(--card); color: var(--text); cursor: pointer; text-decoration: none; display: inline-block; }
button.primary, a.button.primary { background: var(--accent); border-color: var(--accent); color: #fff; }
button.danger { border-color: var(--err); color: var(--err); }
button.link { border: 0; background: none; color: var(--accent); padding: 0; }
.row { display: flex; align-items: center; gap: 12px; flex-wrap: wrap; }
.row .grow { flex: 1; min-width: 200px; }
.banner { border-color: var(--accent); background: var(--info-bg); }
.bad { color: var(--err); }
</style>
</head>
<body>
<main>
<header>
  <div class="logo"><svg viewBox="0 0 24 24" fill="none" stroke="#fff" stroke-width="2" stroke-linecap="round" stroke-linejoin="round"><rect x="2" y="4" width="9" height="7" rx="1.5"/><rect x="13" y="4" width="9" height="7" rx="1.5"/><path d="M6.5 11v3M17.5 11v3M6.5 14h11M12 14v6M9 20h6"/></svg></div>
  <div>
    <h1>{{.T "Moonlight Kopplungsdienst" "Moonlight pairing service"}}</h1>
    <p class="sub">{{.T "Koppelt Moonlight mit Vibepollo – ohne PIN" "Pairs Moonlight with Vibepollo – no PIN needed"}}</p>
  </div>
  {{if .Status}}<div class="who">
    {{if .User}}{{.T "Angemeldet als" "Signed in as"}} <b>{{.User}}</b> ·
      <form method="post" action="/web/logout"><button class="link">{{.T "Abmelden" "Sign out"}}</button></form>
    {{else}}<a class="button" href="/login?web=1">{{.T "Anmelden" "Sign in"}}</a>{{end}}
  </div>{{end}}
</header>

{{if .Status}}
<section>
  <h2>{{.T "Status" "Status"}}</h2>
  <div class="grid">
    {{range .Checks}}
    <div class="check"><div class="dot{{if .OK}} ok{{end}}"></div>
      <div><b>{{.Title}}</b><span>{{.Value}}</span>{{if .Detail}}<span class="detail">{{.Detail}}</span>{{end}}</div></div>
    {{end}}
  </div>
</section>

{{if .Update}}
<section class="banner">
  <div class="row">
    <div class="grow"><b>{{.T "Update verfügbar:" "Update available:"}} {{.Update.Version}}</b>
      <span class="detail">{{.T "Läuft gerade:" "Running:"}} {{.Version}} · <a href="{{.Update.URL}}">{{.T "Was ist neu" "What's new"}}</a></span></div>
    {{if .User}}<form method="post" action="/web/update"><button class="primary">{{.T "Jetzt installieren" "Install now"}}</button></form>
    {{else}}<a class="button" href="/login?web=1">{{.T "Zum Installieren anmelden" "Sign in to install"}}</a>{{end}}
  </div>
</section>
{{end}}

<section>
  <div class="row" style="margin-bottom:8px">
    <h2 class="grow" style="margin:0">{{.T "Läuft gerade" "Streaming now"}}</h2>
    {{if .User}}<form method="post" action="/web/stop-all" id="stop-all"{{if not .Running}} hidden{{end}}><button class="danger">{{.T "Alle Streams beenden" "Stop all streams"}}</button></form>{{end}}
  </div>
  <ul class="events" id="running">
    {{range .Running}}<li><div class="dot ok"></div><div><b>{{.Name}}</b>{{if .Device}}<span class="detail">{{$.T "Gerät" "Device"}} {{.Device}}</span>{{end}}</div></li>{{end}}
  </ul>
  <p class="empty" id="running-empty"{{if .Running}} hidden{{end}}>{{.T "Gerade läuft kein Stream." "No stream is running."}}</p>
</section>

<section>
  <div class="row" style="margin-bottom:8px">
    <h2 class="grow" style="margin:0">{{.T "Host-Einstellungen" "Host settings"}}</h2>
    {{if and .User .SettingsBad}}<form method="post" action="/web/fix-settings"><button class="primary">{{.T "Korrigieren" "Fix"}}</button></form>{{end}}
  </div>
  {{if .SettingsErr}}<p class="bad">{{.SettingsErr}}</p>
  <p class="detail">{{.T "Das Vibepollo-Token braucht dafür GET und PATCH auf /api/config." "The Vibepollo token needs GET and PATCH on /api/config for this."}}</p>
  {{else}}
  <table>
    {{range .Settings}}<tr><td><code>{{.Key}}</code></td><td>{{if .OK}}<span style="color:var(--ok)">✓</span> {{.Current}}{{else}}<span class="bad">{{$.T "weicht ab:" "differs:"}} {{.Current}}</span> → {{.Want}}{{end}}</td></tr>{{end}}
  </table>
  {{if .SettingsBad}}<p class="detail">{{if .User}}{{.T "„Korrigieren“ setzt die abweichenden Werte. Manche gelten erst nach einem Neustart von Vibepollo." "Fix sets the values that differ. Some apply only after Vibepollo restarts."}}{{else}}{{.T "Zum Korrigieren anmelden." "Sign in to fix."}}{{end}}</p>{{end}}
  {{end}}
</section>

<section>
  <h2>{{.T "So koppelst du" "How to pair"}}</h2>
  <ol class="steps">
    {{range .Steps}}<li>{{.}}</li>{{end}}
  </ol>
  <p style="margin:4px 0 0 40px">{{.T "Adresse dieses Dienstes:" "Address of this service:"}} <span class="url">{{.Service}}</span></p>
</section>

<section>
  <h2>{{.T "Geräte" "Devices"}}</h2>
  {{if .Devices}}
  <ul class="events">
    {{range .Devices}}
    <li><div class="dot{{if .Active}} ok{{end}}"{{if not .Active}} style="background:var(--muted);box-shadow:none"{{end}}></div>
      <div><b>{{.Label}}</b> {{if .Active}}<span class="chip">{{$.T "aktiv" "active"}}</span>{{else}}<span class="detail" style="display:inline">{{$.T "deaktiviert" "disabled"}}</span>{{end}}
        <span class="detail">{{if .Displays}}{{range $i, $d := .Displays}}{{if $i}} · {{end}}{{$d}}{{end}}{{else}}{{$.T "noch keine Bildschirme gekoppelt" "no displays paired yet"}}{{end}}</span>
        {{if not .LastSeen.IsZero}}<span class="detail">{{$.T "zuletzt gemeldet" "last check-in"}} {{$.Ago .LastSeen}}</span>{{end}}</div></li>
    {{end}}
  </ul>
  <p class="detail" style="margin-top:10px">{{.T "Das Gerät, das sich zuletzt meldet (beim Öffnen des Panels), ist aktiv. Die Bildschirme der anderen sind in Vibepollo deaktiviert, bleiben aber gekoppelt." "The device that checked in last (when its panel opened) is active. The other devices' displays are disabled in Vibepollo but stay paired."}}</p>
  {{else}}<p class="empty">{{.T "Noch kein Gerät hat sich gemeldet." "No device has checked in yet."}}</p>{{end}}
</section>

<section>
  <h2>{{.T "Letzte Ereignisse" "Recent activity"}}</h2>
  {{if .Events}}
  <ul class="events">
    {{range .Events}}
    <li><span class="when">{{$.Ago .When}}</span><div class="dot{{if eq .Kind "ok"}} ok{{end}}"{{if eq .Kind "info"}} style="background:var(--accent);box-shadow:0 0 0 4px var(--info-bg)"{{end}}></div>
      <div>{{$.EventText .}}{{if .Detail}}<span class="detail">{{.Detail}}</span>{{end}}</div></li>
    {{end}}
  </ul>
  {{else}}<p class="empty">{{.T "Noch nichts passiert, seit der Dienst läuft." "Nothing yet since the service started."}}</p>{{end}}
</section>

<section>
  <h2>{{.T "Einrichtung" "Setup"}}</h2>
  <table>
    {{range .Setup}}<tr><td>{{index . 0}}</td><td><code>{{index . 1}}</code></td></tr>{{end}}
    <tr><td>{{.T "Rechte für neue Geräte" "Permissions for new devices"}}</td><td><div class="chips">{{range .Perms}}<span class="chip">{{.}}</span>{{end}}</div></td></tr>
  </table>
</section>
{{else}}
<section class="message {{.Kind}}">
  <div class="big">{{if eq .Kind "ok"}}✓{{else if eq .Kind "error"}}!{{else}}i{{end}}</div>
  <h1>{{.Title}}</h1>
  <p>{{.Lead}}</p>
</section>
{{end}}
<footer>pairing-service {{.Version}}</footer>
{{if .Status}}<script>
// Live view: who streams right now, every 5 seconds.
(function () {
  var device = {{.T "Gerät " "Device "}};
  function refresh() {
    fetch('/status.json', {cache: 'no-store'}).then(function (r) { return r.json(); }).then(function (data) {
      if (!data.running) return;
      var list = document.getElementById('running');
      list.textContent = '';
      data.running.forEach(function (s) {
        var li = document.createElement('li');
        var dot = document.createElement('div'); dot.className = 'dot ok'; li.appendChild(dot);
        var body = document.createElement('div');
        var b = document.createElement('b'); b.textContent = s.name; body.appendChild(b);
        if (s.device) { var d = document.createElement('span'); d.className = 'detail'; d.textContent = device + s.device; body.appendChild(d); }
        li.appendChild(body); list.appendChild(li);
      });
      document.getElementById('running-empty').hidden = data.running.length > 0;
      var stop = document.getElementById('stop-all');
      if (stop) stop.hidden = data.running.length === 0;
    }).catch(function () {});
  }
  setInterval(refresh, 5000);
})();
</script>{{end}}
</main>
</body>
</html>
`))

func render(w http.ResponseWriter, status int, data pageData) {
	data.Version = version
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	if err := pageTemplate.Execute(w, data); err != nil {
		log.Printf("page: %v", err)
	}
}

// page shows a short message (errors during sign-in and the like).
func page(w http.ResponseWriter, r *http.Request, status int, kind, titleDE, titleEN, textDE, textEN string) {
	d := pageData{DE: german(r), Kind: kind}
	d.Title = d.T(titleDE, titleEN)
	d.Lead = d.T(textDE, textEN)
	render(w, status, d)
}

func (s *server) handleIndex(w http.ResponseWriter, r *http.Request) {
	d := pageData{DE: german(r), Status: true, Service: s.cfg.PublicURL}
	d.Title = d.T("Moonlight Kopplungsdienst", "Moonlight pairing service")

	d.Checks = append(d.Checks, check{OK: true, Title: d.T("Dienst", "Service"),
		Value: d.T("läuft seit ", "running since ") + s.started.Format(d.T("02.01. 15:04", "Jan 2, 15:04"))})

	if _, err := s.oidc.document(); err != nil {
		d.Checks = append(d.Checks, check{Title: d.T("Anmeldung (OIDC)", "Sign-in (OIDC)"), Value: s.cfg.OIDC.Issuer, Detail: err.Error()})
	} else {
		d.Checks = append(d.Checks, check{OK: true, Title: d.T("Anmeldung (OIDC)", "Sign-in (OIDC)"), Value: s.cfg.OIDC.Issuer})
	}

	clients, err := s.vibepollo.Clients()
	if err != nil {
		d.Checks = append(d.Checks, check{Title: "Vibepollo", Value: s.cfg.Vibepollo.URL, Detail: err.Error()})
	} else {
		d.Checks = append(d.Checks, check{OK: true, Title: "Vibepollo",
			Value: itoa(len(clients)) + d.T(" gekoppelte Geräte", " paired devices")})
	}

	s.mu.Lock()
	pending := s.pending != nil && time.Since(s.pending.created) < pairingLifetime
	for i := len(s.events) - 1; i >= 0; i-- {
		d.Events = append(d.Events, s.events[i])
	}
	s.mu.Unlock()
	if pending {
		d.Checks = append(d.Checks, check{OK: true, Title: d.T("Kopplung", "Pairing"), Value: d.T("läuft gerade", "in progress")})
	} else {
		d.Checks = append(d.Checks, check{OK: true, Title: d.T("Kopplung", "Pairing"), Value: d.T("bereit", "ready")})
	}

	if s.state != nil {
		names := map[string]string{}
		for _, c := range clients {
			names[clientUUID(c)] = clientName(c)
		}
		installations, active := s.state.List()
		for _, inst := range installations {
			row := deviceRow{Label: inst.Label, Active: inst.ID == active, LastSeen: inst.LastSeen}
			if row.Label == "" {
				row.Label = inst.ID[:min(8, len(inst.ID))]
			}
			for _, u := range inst.UUIDs {
				if name := names[u]; name != "" {
					row.Displays = append(row.Displays, name)
				}
			}
			d.Devices = append(d.Devices, row)
		}
	}

	if sess := s.webSession(r); sess != nil {
		d.User = sess.identity.Name
	}
	d.Update = s.availableUpdate()
	if err == nil {
		d.Running = s.running(clients)
	}
	if settings, serr := s.hostSettings(); serr != nil {
		d.SettingsErr = serr.Error()
	} else {
		d.Settings = settings
		for _, setting := range settings {
			if !setting.OK {
				d.SettingsBad = true
			}
		}
	}

	d.Steps = []string{
		d.T("Moonlight öffnen und auf deinen PC klicken.", "Open Moonlight and click your PC."),
		d.T("Rechts den Reiter „Kopplung“ wählen. Die Adresse dieses Dienstes ist dort schon eingetragen.",
			"Choose the Pairing tab on the right. This service's address is already filled in."),
		d.T("„Automatisch koppeln“ klicken und im Browser anmelden.", "Click Pair automatically and sign in in the browser."),
		d.T("Fertig: Moonlight koppelt jeden Stream, gibt ihm seine Rechte und überträgt die Anordnung deiner Bildschirme.",
			"Done: Moonlight pairs every stream, gives it its permissions and sends your screen arrangement."),
		d.T("Ab dann meldet sich das Gerät bei jedem Öffnen des Panels von selbst und wird zum aktiven Gerät – ohne Browser.",
			"From then on the device checks in by itself whenever its panel opens and becomes the active device – no browser needed."),
	}

	d.Setup = [][2]string{
		{d.T("Redirect-URI beim OIDC-Anbieter", "Redirect URI at the OIDC provider"), s.cfg.PublicURL + "/oidc/callback"},
		{d.T("OIDC-Client", "OIDC client"), s.cfg.OIDC.ClientID},
		{d.T("Vibepollo-Token braucht", "Vibepollo token needs"),
			"POST /api/otp · GET /api/clients/list · POST /api/clients/update · POST /api/clients/disconnect · GET+PUT /api/clients/display-layout · GET+PATCH /api/config"},
	}
	d.Perms = s.cfg.Permissions
	render(w, http.StatusOK, d)
}
