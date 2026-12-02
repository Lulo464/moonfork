// Command pairing-service pairs Moonlight (Moonfork) clients with the
// Vibepollo host it runs next to, without anyone typing a PIN.
//
// The user signs in with OpenID Connect (e.g. Pocket ID) in the browser; the
// service then asks Vibepollo for a one-time PIN per client identity and,
// once the client has paired, gives the new device its permissions. The
// Vibepollo credentials stay on this PC.
//
//	pairing-service -config pairing-service.json
package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
	"unicode"
)

const (
	loginLifetime   = 10 * time.Minute
	sessionLifetime = 15 * time.Minute
	// Vibepollo's one-time PIN is valid for 3 minutes.
	pairingLifetime = 3 * time.Minute
)

var version = "dev"

type login struct {
	// A sign-in for the status page (cookie) instead of for Moonlight.
	web            bool
	clientRedirect string
	clientState    string
	nonce          string
	verifier       string
	created        time.Time
}

type session struct {
	identity *Identity
	expires  time.Time
	// Set for a device token: the installation it belongs to. Such a session
	// may check in and arrange displays, not pair.
	installation string
}

type pairing struct {
	id           string
	installation string
	deviceName   string
	user         string
	before       map[string]bool
	created      time.Time
}

type server struct {
	cfg       *Config
	oidc      *OIDC
	vibepollo *Vibepollo
	perm      uint32

	mu       sync.Mutex
	logins   map[string]*login
	sessions map[string]*session
	// Vibepollo holds one one-time PIN at a time, so pairings run one by one.
	pending *pairing
	// Recent activity for the status page, newest last.
	events  []event
	started time.Time
	state   *State
	// A newer release of the service, if any.
	update *releaseInfo
	// When the tray icon last asked for an update check.
	lastTrayCheck time.Time
}

func main() {
	configPath := flag.String("config", "pairing-service.json", "configuration file")
	check := flag.Bool("check", false, "check the configuration and the connection to Vibepollo and the OIDC provider, then exit")
	showVersion := flag.Bool("version", false, "print the version")
	revoke := flag.String("revoke", "", "revoke the device token of an installation (its ID or computer name), then exit")
	trayURL := flag.String("tray", "", "show a tray icon for the service at this status page address (Windows)")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return
	}
	if *trayURL != "" {
		if err := runTray(*trayURL); err != nil {
			log.Fatal(err)
		}
		return
	}

	cfg, err := loadConfig(*configPath)
	if err != nil {
		log.Fatalf("configuration: %v", err)
	}
	vibepollo, err := newVibepollo(cfg.Vibepollo)
	if err != nil {
		log.Fatalf("configuration: %v", err)
	}
	state, err := loadState(cfg.StateFile)
	if err != nil {
		log.Fatalf("state %s: %v", cfg.StateFile, err)
	}
	if *revoke != "" {
		n, err := state.Revoke(*revoke)
		if err != nil {
			log.Fatalf("revoke: %v", err)
		}
		fmt.Printf("%d device token(s) revoked\n", n)
		return
	}
	perm, _ := cfg.permissionMask()
	s := &server{
		cfg:       cfg,
		oidc:      newOIDC(cfg.OIDC, cfg.PublicURL+"/oidc/callback"),
		vibepollo: vibepollo,
		perm:      perm,
		logins:    map[string]*login{},
		sessions:  map[string]*session{},
		started:   time.Now(),
		state:     state,
	}

	if *check {
		os.Exit(s.selfCheck())
	}

	mux := s.routes()
	s.cleanupUpdate()
	ensureTrayProgram()
	go s.ensureTrayTask()
	go s.watchUpdates()

	go s.cleanup()

	httpServer := &http.Server{
		Addr:              cfg.Listen,
		Handler:           securityHeaders(mux),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
	}
	log.Printf("pairing-service %s listening on %s (public URL %s)", version, cfg.Listen, cfg.PublicURL)
	log.Printf("OIDC redirect URI to register at the provider: %s/oidc/callback", cfg.PublicURL)
	if cfg.TLSCert != "" {
		listener := listenWhenReady(cfg.Listen)
		err = httpServer.ServeTLS(listener, cfg.TLSCert, cfg.TLSKey)
	} else {
		if strings.HasPrefix(cfg.PublicURL, "http://") {
			log.Printf("serving plain HTTP: only reach this service through WireGuard or the LAN")
		}
		err = httpServer.Serve(listenWhenReady(cfg.Listen))
	}
	log.Fatal(err)
}

// listenWhenReady opens the listening socket. At Windows startup the
// configured address (e.g. the LAN or WireGuard address) may not exist yet,
// so it waits up to five minutes for it instead of giving up at once.
func listenWhenReady(address string) net.Listener {
	deadline := time.Now().Add(5 * time.Minute)
	for attempt := 0; ; attempt++ {
		listener, err := net.Listen("tcp", address)
		if err == nil {
			if attempt > 0 {
				log.Printf("listening on %s now", address)
			}
			return listener
		}
		if time.Now().After(deadline) {
			log.Fatalf("cannot listen on %s: %v", address, err)
		}
		if attempt == 0 {
			log.Printf("cannot listen on %s yet (%v); waiting for the network", address, err)
		}
		time.Sleep(5 * time.Second)
	}
}

// routes is every endpoint of the service.
func (s *server) routes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.handleIndex)
	mux.HandleFunc("GET /status.json", s.handleStatusJSON)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("ok\n")) })
	mux.HandleFunc("GET /login", s.handleLogin)
	mux.HandleFunc("GET /oidc/callback", s.handleCallback)
	mux.HandleFunc("POST /api/pair/start", s.withSession(s.handlePairStart))
	mux.HandleFunc("POST /api/pair/finish", s.withSession(s.handlePairFinish))
	mux.HandleFunc("POST /api/pair/cancel", s.withSession(s.handlePairCancel))
	mux.HandleFunc("POST /api/layout", s.withDevice(s.handleLayout))
	mux.HandleFunc("POST /api/device-token", s.withSession(s.handleDeviceToken))
	mux.HandleFunc("POST /api/checkin", s.withDevice(s.handleCheckin))
	// The status page's actions, for a signed-in browser.
	mux.HandleFunc("POST /web/logout", s.withWeb(s.handleWebLogout))
	mux.HandleFunc("POST /web/stop-all", s.withWeb(s.handleWebStopAll))
	mux.HandleFunc("POST /web/fix-settings", s.withWeb(s.handleWebFixSettings))
	mux.HandleFunc("POST /web/update", s.withWeb(s.handleWebUpdate))
	mux.HandleFunc("POST /tray/update-check", s.handleTrayUpdateCheck)
	return mux
}

func (s *server) selfCheck() int {
	failed := 0
	if _, err := s.oidc.document(); err != nil {
		fmt.Println("OIDC provider:", err)
		failed = 1
	} else {
		fmt.Println("OIDC provider: ok")
	}
	if clients, err := s.vibepollo.Clients(); err != nil {
		fmt.Println("Vibepollo:", err)
		failed = 1
	} else {
		fmt.Printf("Vibepollo: ok, %d paired device(s)\n", len(clients))
	}
	return failed
}

func randomToken(bytes int) string {
	data := make([]byte, bytes)
	if _, err := rand.Read(data); err != nil {
		panic(err)
	}
	return hex.EncodeToString(data)
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		// "same-origin": the status page's own form posts keep a real
		// Origin and Referer (with "no-referrer" browsers send Origin: null),
		// other sites still learn nothing.
		w.Header().Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

func (s *server) cleanup() {
	for range time.Tick(time.Minute) {
		now := time.Now()
		s.mu.Lock()
		for key, l := range s.logins {
			if now.Sub(l.created) > loginLifetime {
				delete(s.logins, key)
			}
		}
		for key, sess := range s.sessions {
			if now.After(sess.expires) {
				delete(s.sessions, key)
			}
		}
		if s.pending != nil && now.Sub(s.pending.created) > pairingLifetime {
			s.pending = nil
		}
		s.mu.Unlock()
	}
}

// ---- Pages -----------------------------------------------------------------

// ---- Sign-in ---------------------------------------------------------------

// The client opens /login?redirect_uri=http://127.0.0.1:<port>/callback&state=<x>
// in the browser and gets the session token back on that loopback address.
func validClientRedirect(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Port() == "" || u.Fragment != "" {
		return false
	}
	host := u.Hostname()
	return host == "127.0.0.1" || host == "localhost" || host == "::1"
}

func (s *server) handleLogin(w http.ResponseWriter, r *http.Request) {
	l := &login{
		nonce:    randomToken(16),
		verifier: randomToken(32),
		created:  time.Now(),
	}
	if r.URL.Query().Get("web") == "1" {
		// Sign-in for the status page; it comes back to "/".
		l.web = true
	} else {
		redirect := r.URL.Query().Get("redirect_uri")
		state := r.URL.Query().Get("state")
		if !validClientRedirect(redirect) || len(state) < 16 || len(state) > 128 {
			page(w, r, http.StatusBadRequest, "error", "Ungültige Anfrage", "Invalid request", "Starte die Kopplung in Moonlight.", "Start the pairing from Moonlight.")
			return
		}
		l.clientRedirect = redirect
		l.clientState = state
	}
	key := randomToken(16)
	target, err := s.oidc.AuthURL(key, l.nonce, l.verifier)
	if err != nil {
		log.Printf("login: %v", err)
		page(w, r, http.StatusBadGateway, "error", "Anmeldung nicht erreichbar", "Sign-in unavailable", err.Error(), err.Error())
		return
	}
	s.mu.Lock()
	s.logins[key] = l
	s.mu.Unlock()
	http.Redirect(w, r, target, http.StatusFound)
}

func (s *server) backToClient(w http.ResponseWriter, r *http.Request, l *login, values url.Values) {
	if l.web {
		if token := values.Get("token"); token != "" {
			s.setWebCookie(w, token)
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		page(w, r, http.StatusForbidden, "error", "Anmeldung fehlgeschlagen", "Sign-in failed", values.Get("error"), values.Get("error"))
		return
	}
	values.Set("state", l.clientState)
	target, _ := url.Parse(l.clientRedirect)
	query := target.Query()
	for key, list := range values {
		query[key] = list
	}
	target.RawQuery = query.Encode()
	http.Redirect(w, r, target.String(), http.StatusFound)
}

func (s *server) handleCallback(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	s.mu.Lock()
	l := s.logins[query.Get("state")]
	delete(s.logins, query.Get("state"))
	s.mu.Unlock()
	if l == nil || time.Since(l.created) > loginLifetime {
		page(w, r, http.StatusBadRequest, "error", "Anmeldung abgelaufen", "Sign-in expired", "Starte die Kopplung in Moonlight noch einmal.", "Start the pairing in Moonlight again.")
		return
	}
	if e := query.Get("error"); e != "" {
		message := e
		if d := query.Get("error_description"); d != "" {
			message += ": " + d
		}
		s.backToClient(w, r, l, url.Values{"error": {message}})
		return
	}
	identity, err := s.oidc.Exchange(query.Get("code"), l.nonce, l.verifier)
	if err != nil {
		s.event(eventError, "Anmeldung fehlgeschlagen", "Sign-in failed", err.Error())
		s.backToClient(w, r, l, url.Values{"error": {"sign-in failed"}})
		return
	}
	if !s.oidc.Allowed(identity) {
		log.Printf("sign-in refused: %s (%s) may not pair", identity.Name, identity.Subject)
		s.event(eventError, "Anmeldung abgelehnt (nicht berechtigt)", "Sign-in refused (not allowed)", "")
		s.backToClient(w, r, l, url.Values{"error": {fmt.Sprintf("%s may not pair devices", identity.Name)}})
		return
	}
	token := randomToken(32)
	s.mu.Lock()
	s.sessions[token] = &session{identity: identity, expires: time.Now().Add(sessionLifetime)}
	s.mu.Unlock()
	log.Printf("signed in: %s (%s)", identity.Name, identity.Subject)
	s.event(eventInfo, "Angemeldet", "Signed in", "")
	s.backToClient(w, r, l, url.Values{"token": {token}})
}

// ---- Pairing API -----------------------------------------------------------

type apiHandler func(w http.ResponseWriter, r *http.Request, sess *session)

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(body)
}

func apiError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

// withSession admits a browser sign-in only (needed to pair).
func (s *server) withSession(next apiHandler) http.HandlerFunc {
	return s.authorize(next, false)
}

// withDevice also admits an installation's device token.
func (s *server) withDevice(next apiHandler) http.HandlerFunc {
	return s.authorize(next, true)
}

func (s *server) authorize(next apiHandler, deviceTokens bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || token == "" {
			apiError(w, http.StatusUnauthorized, "sign in first")
			return
		}
		s.mu.Lock()
		var sess *session
		for key, candidate := range s.sessions {
			if subtle.ConstantTimeCompare([]byte(key), []byte(token)) == 1 {
				sess = candidate
			}
		}
		s.mu.Unlock()
		if sess == nil && s.state != nil {
			if device := s.state.DeviceSession(token); device != nil {
				if !deviceTokens {
					apiError(w, http.StatusForbidden, "sign in in the browser to pair")
					return
				}
				sess = device
			}
		}
		if sess == nil || time.Now().After(sess.expires) {
			apiError(w, http.StatusUnauthorized, "sign-in expired, sign in again")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		next(w, r, sess)
	}
}

func cleanDeviceName(name string) string {
	name = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(name))
	if runes := []rune(name); len(runes) > 64 {
		name = string(runes[:64])
	}
	return name
}

func (s *server) handlePairStart(w http.ResponseWriter, r *http.Request, sess *session) {
	var body struct {
		DeviceName     string `json:"device_name"`
		InstallationID string `json:"installation_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		apiError(w, http.StatusBadRequest, "invalid request")
		return
	}
	name := cleanDeviceName(body.DeviceName)
	if name == "" {
		apiError(w, http.StatusBadRequest, "device_name is missing")
		return
	}

	s.mu.Lock()
	if s.pending != nil && time.Since(s.pending.created) < pairingLifetime {
		s.mu.Unlock()
		apiError(w, http.StatusConflict, "another pairing runs right now, try again in a few minutes")
		return
	}
	p := &pairing{id: randomToken(16), deviceName: name, user: sess.identity.Subject, created: time.Now()}
	if installationIDPattern.MatchString(body.InstallationID) {
		p.installation = body.InstallationID
	}
	s.pending = p
	s.mu.Unlock()

	release := func() {
		s.mu.Lock()
		if s.pending == p {
			s.pending = nil
		}
		s.mu.Unlock()
	}

	// Remember who is paired now, to find the new device afterwards.
	clients, err := s.vibepollo.Clients()
	if err != nil {
		release()
		log.Printf("pair start: %v", err)
		apiError(w, http.StatusBadGateway, err.Error())
		return
	}
	p.before = map[string]bool{}
	for _, c := range clients {
		p.before[clientUUID(c)] = true
	}

	passphrase := randomToken(16)
	pin, err := s.vibepollo.RequestOTP(passphrase, name)
	if err != nil {
		release()
		log.Printf("pair start: %v", err)
		apiError(w, http.StatusBadGateway, err.Error())
		return
	}
	log.Printf("one-time PIN made for %q (user %s)", name, sess.identity.Name)
	s.event(eventInfo, "Einmal-PIN für "+name, "One-time PIN for "+name, "")
	writeJSON(w, http.StatusOK, map[string]any{
		"pairing_id": p.id,
		"pin":        pin,
		"passphrase": passphrase,
		"expires_in": int(pairingLifetime.Seconds()),
	})
}

func (s *server) takePending(w http.ResponseWriter, r *http.Request, sess *session) *pairing {
	var body struct {
		PairingID string `json:"pairing_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.PairingID == "" {
		apiError(w, http.StatusBadRequest, "pairing_id is missing")
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.pending
	if p == nil || p.id != body.PairingID || p.user != sess.identity.Subject {
		apiError(w, http.StatusNotFound, "unknown or expired pairing")
		return nil
	}
	s.pending = nil
	return p
}

func (s *server) handlePairCancel(w http.ResponseWriter, r *http.Request, sess *session) {
	if s.takePending(w, r, sess) != nil {
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}
}

func (s *server) handlePairFinish(w http.ResponseWriter, r *http.Request, sess *session) {
	p := s.takePending(w, r, sess)
	if p == nil {
		return
	}
	clients, err := s.vibepollo.Clients()
	if err != nil {
		log.Printf("pair finish: %v", err)
		apiError(w, http.StatusBadGateway, err.Error())
		return
	}
	device, err := findNewDevice(clients, p)
	if err != nil {
		log.Printf("pair finish: %v", err)
		s.event(eventError, "Kopplung nicht gefunden", "Pairing not found", err.Error())
		apiError(w, http.StatusNotFound, err.Error())
		return
	}
	perm, err := s.vibepollo.GrantPermissions(device, s.perm)
	if err != nil {
		log.Printf("pair finish: %v", err)
		apiError(w, http.StatusBadGateway, err.Error())
		return
	}
	log.Printf("paired %q (%s) for %s, permissions 0x%x", clientName(device), clientUUID(device), sess.identity.Name, perm)
	s.event(eventOK, clientName(device)+" gekoppelt, Rechte gesetzt", clientName(device)+" paired, permissions set", "")
	if p.installation != "" && s.state != nil {
		if err := s.state.AddDevice(p.installation, clientUUID(device)); err != nil {
			log.Printf("pair finish: saving state: %v", err)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"uuid": clientUUID(device), "name": clientName(device), "perm": perm})
}

// findNewDevice picks the device the one-time PIN paired: new since the
// PIN was made and named as asked.
func findNewDevice(clients []map[string]any, p *pairing) (map[string]any, error) {
	var match map[string]any
	for _, c := range clients {
		if !p.before[clientUUID(c)] && clientName(c) == p.deviceName {
			if match != nil {
				return nil, errors.New("more than one new device with this name")
			}
			match = c
		}
	}
	if match == nil {
		return nil, fmt.Errorf("no newly paired device named %q", p.deviceName)
	}
	return match, nil
}
