package main

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeVibepollo answers the admin API like Vibepollo does.
type fakeVibepollo struct {
	mu          sync.Mutex
	clients     []map[string]any
	otpName     string
	otp         string
	passphrase  string
	updates     []map[string]any
	layout      map[string]any
	disconnects []string
}

func (f *fakeVibepollo) handler(t *testing.T) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/otp", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer vp-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.otp, f.passphrase, f.otpName = "1234", body["passphrase"], body["deviceName"]
		f.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{"otp": "1234", "status": true})
	})
	mux.HandleFunc("GET /api/clients/list", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{"named_certs": f.clients, "status": true})
	})
	mux.HandleFunc("POST /api/clients/update", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.updates = append(f.updates, body)
		if enabled, ok := body["enabled"].(bool); ok {
			for _, c := range f.clients {
				if c["uuid"] == body["uuid"] {
					c["enabled"] = enabled
				}
			}
		}
		f.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{"status": true})
	})
	mux.HandleFunc("POST /api/clients/disconnect", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.disconnects = append(f.disconnects, body["uuid"])
		f.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{"status": true})
	})
	mux.HandleFunc("GET /api/clients/display-layout", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{"layout": f.layout})
	})
	mux.HandleFunc("PUT /api/clients/display-layout", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.layout = body
		f.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{"layout": body})
	})
	return mux
}

// pair is what a client pairing with the one-time PIN does to the host.
func (f *fakeVibepollo) pair(uuid string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.clients = append(f.clients, map[string]any{
		"uuid": uuid, "name": f.otpName, "perm": float64(1<<24 | 1<<25), "display_mode": "",
		"connected": false, "enabled": true,
	})
}

func fakeProvider(t *testing.T, groups []string) *httptest.Server {
	var issuer string
	var nonce string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]string{
			"issuer": issuer, "authorization_endpoint": issuer + "/authorize", "token_endpoint": issuer + "/token",
		})
	})
	mux.HandleFunc("GET /authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("code_challenge_method") != "S256" || q.Get("client_id") != "moonlight" {
			t.Errorf("bad authorize request: %v", q)
		}
		nonce = q.Get("nonce")
		http.Redirect(w, r, q.Get("redirect_uri")+"?code=abc&state="+url.QueryEscape(q.Get("state")), http.StatusFound)
	})
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		if r.Form.Get("code") != "abc" || r.Form.Get("code_verifier") == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		claims, _ := json.Marshal(map[string]any{
			"iss": issuer, "aud": "moonlight", "sub": "user-1", "name": "Lu", "nonce": nonce,
			"exp": time.Now().Add(time.Hour).Unix(), "groups": groups,
		})
		token := "e30." + base64.RawURLEncoding.EncodeToString(claims) + ".sig"
		json.NewEncoder(w).Encode(map[string]string{"id_token": token, "access_token": "at"})
	})
	srv := httptest.NewServer(mux)
	issuer = srv.URL
	return srv
}

func newTestServer(t *testing.T, vp *fakeVibepollo, groups []string) (*httptest.Server, func()) {
	vpServer := httptest.NewTLSServer(vp.handler(t))
	provider := fakeProvider(t, groups)
	cfg := &Config{
		PublicURL: "http://placeholder",
		OIDC:      OIDCConfig{Issuer: provider.URL, ClientID: "moonlight", AllowedGroups: []string{"streaming"}},
		Vibepollo: VibepolloConfig{URL: vpServer.URL, Token: "vp-token"},
	}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	vibepollo, _ := newVibepollo(cfg.Vibepollo)
	perm, _ := cfg.permissionMask()
	state, err := loadState(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatal(err)
	}
	s := &server{cfg: cfg, vibepollo: vibepollo, perm: perm, logins: map[string]*login{}, sessions: map[string]*session{}, state: state}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /login", s.handleLogin)
	mux.HandleFunc("GET /oidc/callback", s.handleCallback)
	mux.HandleFunc("POST /api/pair/start", s.withSession(s.handlePairStart))
	mux.HandleFunc("POST /api/pair/finish", s.withSession(s.handlePairFinish))
	mux.HandleFunc("POST /api/pair/cancel", s.withSession(s.handlePairCancel))
	mux.HandleFunc("POST /api/layout", s.withDevice(s.handleLayout))
	mux.HandleFunc("POST /api/device-token", s.withSession(s.handleDeviceToken))
	mux.HandleFunc("POST /api/checkin", s.withDevice(s.handleCheckin))
	srv := httptest.NewServer(mux)
	s.oidc = newOIDC(cfg.OIDC, srv.URL+"/oidc/callback")
	return srv, func() { srv.Close(); vpServer.Close(); provider.Close() }
}

// signIn follows the browser redirects and returns what reaches the client.
func signIn(t *testing.T, base string) url.Values {
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if req.URL.Hostname() == "127.0.0.1" && req.URL.Port() == "5555" {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	resp, err := client.Get(base + "/login?redirect_uri=" + url.QueryEscape("http://127.0.0.1:5555/callback") + "&state=0123456789abcdef0123")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	location, _ := url.Parse(resp.Header.Get("Location"))
	if location == nil || location.Port() != "5555" {
		t.Fatalf("no redirect to the client: %d %v", resp.StatusCode, resp.Header)
	}
	if location.Query().Get("state") != "0123456789abcdef0123" {
		t.Fatalf("state not passed back: %v", location)
	}
	return location.Query()
}

func post(t *testing.T, base, path, token string, body any) (int, map[string]any) {
	data, _ := json.Marshal(body)
	req, _ := http.NewRequest(http.MethodPost, base+path, strings.NewReader(string(data)))
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	answer := map[string]any{}
	json.NewDecoder(resp.Body).Decode(&answer)
	return resp.StatusCode, answer
}

func TestPairingFlow(t *testing.T) {
	vp := &fakeVibepollo{clients: []map[string]any{{"uuid": "old", "name": "PC screen 2", "perm": float64(0)}}}
	base, stop := newTestServer(t, vp, []string{"streaming"})
	defer stop()

	token := signIn(t, base.URL).Get("token")
	if token == "" {
		t.Fatal("no session token")
	}

	if code, _ := post(t, base.URL, "/api/pair/start", "wrong", map[string]string{"device_name": "x"}); code != 401 {
		t.Fatalf("unauthenticated start: %d", code)
	}

	code, start := post(t, base.URL, "/api/pair/start", token, map[string]string{"device_name": "PC screen 2"})
	if code != 200 || start["pin"] != "1234" || start["passphrase"] != vp.passphrase || vp.otpName != "PC screen 2" {
		t.Fatalf("start: %d %v", code, start)
	}
	if code, _ := post(t, base.URL, "/api/pair/start", token, map[string]string{"device_name": "other"}); code != 409 {
		t.Fatalf("second start while one is pending: %d", code)
	}

	vp.pair("new-uuid")
	code, finish := post(t, base.URL, "/api/pair/finish", token, map[string]any{"pairing_id": start["pairing_id"]})
	if code != 200 || finish["uuid"] != "new-uuid" {
		t.Fatalf("finish: %d %v", code, finish)
	}
	if len(vp.updates) != 1 {
		t.Fatalf("updates: %v", vp.updates)
	}
	update := vp.updates[0]
	perm := uint32(update["perm"].(float64))
	want := uint32(1<<24 | 1<<25 | 1<<26 | 1<<8 | 1<<9 | 1<<10 | 1<<11 | 1<<12)
	if update["uuid"] != "new-uuid" || perm != want || update["enabled"] != true {
		t.Fatalf("update: %v (perm %x, want %x)", update, perm, want)
	}
	if _, ok := update["connected"]; ok {
		t.Fatal("read-only field sent back")
	}

	// The pairing is used up.
	if code, _ := post(t, base.URL, "/api/pair/finish", token, map[string]any{"pairing_id": start["pairing_id"]}); code != 404 {
		t.Fatalf("finish twice: %d", code)
	}
	// Cancel frees the host for the next pairing.
	_, again := post(t, base.URL, "/api/pair/start", token, map[string]string{"device_name": "PC screen 3"})
	if code, _ := post(t, base.URL, "/api/pair/cancel", token, map[string]any{"pairing_id": again["pairing_id"]}); code != 200 {
		t.Fatalf("cancel: %d", code)
	}
	if code, _ := post(t, base.URL, "/api/pair/start", token, map[string]string{"device_name": "PC screen 3"}); code != 200 {
		t.Fatalf("start after cancel: %d", code)
	}
}

func TestUserNotAllowed(t *testing.T) {
	base, stop := newTestServer(t, &fakeVibepollo{}, []string{"family"})
	defer stop()
	answer := signIn(t, base.URL)
	if answer.Get("token") != "" || !strings.Contains(answer.Get("error"), "may not pair") {
		t.Fatalf("user outside the group got in: %v", answer)
	}
}

func TestClientRedirectMustBeLoopback(t *testing.T) {
	for _, raw := range []string{"http://evil.example:80/cb", "https://127.0.0.1:5/cb", "http://127.0.0.1/cb", "http://user@127.0.0.1:5/"} {
		if validClientRedirect(raw) {
			t.Errorf("%s accepted", raw)
		}
	}
	if !validClientRedirect("http://127.0.0.1:5555/callback") {
		t.Error("loopback refused")
	}
}

func TestLayout(t *testing.T) {
	vp := &fakeVibepollo{
		clients: []map[string]any{
			{"uuid": "main", "name": "desk"},
			{"uuid": "second", "name": "desk screen 2"},
			{"uuid": "other", "name": "laptop"},
		},
		layout: map[string]any{"version": float64(1), "placements": map[string]any{
			// Kept: another device.
			"other": map[string]any{"anchor_kind": "physical", "anchor_id": "DISPLAY1", "edge": "left", "alignment": "center", "gap_px": float64(0)},
			// Dropped: stream 1 anchored to stream 2 would make a cycle.
			"main": map[string]any{"anchor_kind": "client", "anchor_id": "second", "edge": "left", "alignment": "center", "gap_px": float64(0)},
		}},
	}
	base, stop := newTestServer(t, vp, []string{"streaming"})
	defer stop()
	token := signIn(t, base.URL).Get("token")

	code, answer := post(t, base.URL, "/api/layout", token, map[string]any{
		"devices":    []map[string]string{{"uuid": "main", "name": "x"}, {"uuid": "gone", "name": "desk screen 2"}},
		"placements": []map[string]any{{"device": 1, "anchor": 0, "edge": "right", "alignment": "start"}},
	})
	if code != 200 {
		t.Fatalf("layout: %d %v", code, answer)
	}
	if uuids := answer["uuids"].([]any); uuids[0] != "main" || uuids[1] != "second" {
		t.Fatalf("uuids: %v", uuids)
	}
	placements := vp.layout["placements"].(map[string]any)
	second := placements["second"].(map[string]any)
	if second["anchor_id"] != "main" || second["edge"] != "right" || second["alignment"] != "start" || second["anchor_kind"] != "client" {
		t.Fatalf("placement: %v", second)
	}
	if _, ok := placements["other"]; !ok {
		t.Fatal("other device's placement was dropped")
	}
	if _, ok := placements["main"]; ok {
		t.Fatal("cyclic placement of stream 1 kept")
	}

	if code, _ := post(t, base.URL, "/api/layout", token, map[string]any{
		"devices":    []map[string]string{{"name": "nobody"}, {"name": "desk screen 2"}},
		"placements": []map[string]any{{"device": 1, "anchor": 0, "edge": "right", "alignment": "start"}},
	}); code != 404 {
		t.Fatalf("unknown device: %d", code)
	}
	if code, _ := post(t, base.URL, "/api/layout", token, map[string]any{
		"devices":    []map[string]string{{"uuid": "main"}, {"uuid": "second"}},
		"placements": []map[string]any{{"device": 1, "anchor": 1, "edge": "right", "alignment": "start"}},
	}); code != 400 {
		t.Fatalf("self anchor: %d", code)
	}
}

func TestStatusPage(t *testing.T) {
	vp := &fakeVibepollo{}
	vpServer := httptest.NewTLSServer(vp.handler(t))
	defer vpServer.Close()
	provider := fakeProvider(t, nil)
	defer provider.Close()
	cfg := &Config{PublicURL: "http://10.8.0.2:47900", OIDC: OIDCConfig{Issuer: provider.URL, ClientID: "moonlight"},
		Vibepollo: VibepolloConfig{URL: vpServer.URL, Token: "vp-token"}}
	if err := cfg.validate(); err != nil {
		t.Fatal(err)
	}
	vibepollo, _ := newVibepollo(cfg.Vibepollo)
	s := &server{cfg: cfg, vibepollo: vibepollo, oidc: newOIDC(cfg.OIDC, "x"), started: time.Now()}
	s.event(eventOK, "desk gekoppelt", "desk paired", "")
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept-Language", "de-DE,de;q=0.9")
	rec := httptest.NewRecorder()
	s.handleIndex(rec, req)
	body := rec.Body.String()
	for _, want := range []string{"Kopplungsdienst", "0 gekoppelte Geräte", "desk gekoppelt", "http://10.8.0.2:47900/oidc/callback"} {
		if !strings.Contains(body, want) {
			t.Errorf("status page lacks %q", want)
		}
	}
}

func deviceTokenFor(t *testing.T, base, session, installation, label string) string {
	code, answer := post(t, base, "/api/device-token", session, map[string]string{"installation_id": installation, "label": label})
	if code != 200 || answer["device_token"] == "" {
		t.Fatalf("device token: %d %v", code, answer)
	}
	return answer["device_token"].(string)
}

func TestCheckinSwitchesActiveDevice(t *testing.T) {
	vp := &fakeVibepollo{
		clients: []map[string]any{
			{"uuid": "d1", "name": "desk", "enabled": true},
			{"uuid": "d2", "name": "desk screen 2", "enabled": true},
			{"uuid": "l1", "name": "laptop", "enabled": true},
			{"uuid": "l2", "name": "laptop screen 2", "enabled": true},
			{"uuid": "phone", "name": "Pixel", "enabled": true},
		},
		layout: map[string]any{"version": float64(1), "placements": map[string]any{
			"d2":    map[string]any{"anchor_kind": "client", "anchor_id": "d1", "edge": "right", "alignment": "start", "gap_px": float64(0)},
			"phone": map[string]any{"anchor_kind": "physical", "anchor_id": "DISPLAY1", "edge": "left", "alignment": "center", "gap_px": float64(0)},
		}},
	}
	base, stop := newTestServer(t, vp, []string{"streaming"})
	defer stop()
	session := signIn(t, base.URL).Get("token")
	desk := "00112233445566778899aabbccddeeff"
	laptop := "ffeeddccbbaa99887766554433221100"
	deskToken := deviceTokenFor(t, base.URL, session, desk, "DESK")
	laptopToken := deviceTokenFor(t, base.URL, session, laptop, "LAPTOP")

	checkin := func(token, installation, main, second string) map[string]any {
		code, answer := post(t, base.URL, "/api/checkin", token, map[string]any{
			"installation_id": installation, "label": strings.ToUpper(main),
			"devices":    []map[string]string{{"name": main}, {"name": second}},
			"placements": []map[string]any{{"device": 1, "anchor": 0, "edge": "right", "alignment": "start"}},
		})
		if code != 200 {
			t.Fatalf("check-in %s: %d %v", installation, code, answer)
		}
		return answer
	}
	enabled := func(uuid string) bool {
		for _, c := range vp.clients {
			if c["uuid"] == uuid {
				return c["enabled"].(bool)
			}
		}
		t.Fatalf("no client %s", uuid)
		return false
	}

	// The desk checks in first: nothing else is known yet.
	if answer := checkin(deskToken, desk, "desk", "desk screen 2"); len(answer["disabled"].([]any)) != 0 {
		t.Fatalf("first check-in disabled something: %v", answer)
	}
	// The laptop checks in: the desk's displays go.
	answer := checkin(laptopToken, laptop, "laptop", "laptop screen 2")
	if answer["switched"] != true || len(answer["disabled"].([]any)) != 2 {
		t.Fatalf("laptop check-in: %v", answer)
	}
	if enabled("d1") || enabled("d2") || !enabled("l1") || !enabled("phone") {
		t.Fatalf("enabled after laptop: %v", vp.clients)
	}
	if len(vp.disconnects) == 0 || vp.disconnects[0] == "phone" {
		t.Fatalf("disconnects: %v", vp.disconnects)
	}
	placements := vp.layout["placements"].(map[string]any)
	if _, ok := placements["d2"]; ok {
		t.Fatal("desk placement kept")
	}
	if p, ok := placements["l2"].(map[string]any); !ok || p["anchor_id"] != "l1" {
		t.Fatalf("laptop placement: %v", placements)
	}
	if _, ok := placements["phone"]; !ok {
		t.Fatal("phone placement (paired by hand) dropped")
	}

	// Back to the desk: enabled again without pairing, the laptop disabled.
	checkin(deskToken, desk, "desk", "desk screen 2")
	if !enabled("d1") || !enabled("d2") || enabled("l1") || enabled("l2") || !enabled("phone") {
		t.Fatalf("enabled after desk: %v", vp.clients)
	}

	// A device token checks in only for its own installation and cannot pair.
	if code, _ := post(t, base.URL, "/api/checkin", deskToken, map[string]any{"installation_id": laptop, "devices": []map[string]string{{"name": "laptop"}}}); code != 403 {
		t.Fatalf("foreign check-in: %d", code)
	}
	if code, _ := post(t, base.URL, "/api/pair/start", deskToken, map[string]string{"device_name": "x"}); code != 403 {
		t.Fatalf("device token paired: %d", code)
	}
}

func TestStatePersistsAndRevokes(t *testing.T) {
	path := t.TempDir() + "/state.json"
	st, _ := loadState(path)
	token, err := st.IssueDeviceToken("00112233445566778899aabbccddeeff", "DESK", &Identity{Subject: "u1", Name: "Lu"})
	if err != nil {
		t.Fatal(err)
	}
	st.AddDevice("00112233445566778899aabbccddeeff", "d1")

	again, err := loadState(path)
	if err != nil {
		t.Fatal(err)
	}
	if again.DeviceSession(token) == nil || len(again.Installations["00112233445566778899aabbccddeeff"].UUIDs) != 1 {
		t.Fatal("state lost across a restart")
	}
	if n, _ := again.Revoke("DESK"); n != 1 || again.DeviceSession(token) != nil {
		t.Fatalf("revoke: %d", n)
	}
}

func TestCheckinBlockedWhileAnotherStreams(t *testing.T) {
	vp := &fakeVibepollo{
		clients: []map[string]any{
			{"uuid": "d1", "name": "desk", "enabled": true},
			{"uuid": "l1", "name": "laptop", "enabled": true},
		},
		layout: map[string]any{"version": float64(1), "placements": map[string]any{}},
	}
	base, stop := newTestServer(t, vp, []string{"streaming"})
	defer stop()
	session := signIn(t, base.URL).Get("token")
	desk := "00112233445566778899aabbccddeeff"
	laptop := "ffeeddccbbaa99887766554433221100"
	deskToken := deviceTokenFor(t, base.URL, session, desk, "DESK")
	laptopToken := deviceTokenFor(t, base.URL, session, laptop, "LAPTOP")
	body := func(installation, name string, force bool) map[string]any {
		return map[string]any{"installation_id": installation, "label": strings.ToUpper(name),
			"devices": []map[string]string{{"name": name}}, "force": force}
	}
	if code, _ := post(t, base.URL, "/api/checkin", deskToken, body(desk, "desk", false)); code != 200 {
		t.Fatalf("desk: %d", code)
	}
	// The desk streams now.
	vp.clients[0]["connected"] = true

	code, answer := post(t, base.URL, "/api/checkin", laptopToken, body(laptop, "laptop", false))
	if code != 409 || answer["busy"] != true || answer["active_label"] != "DESK" {
		t.Fatalf("laptop while desk streams: %d %v", code, answer)
	}
	if vp.clients[0]["enabled"] != true || len(vp.disconnects) != 0 {
		t.Fatalf("blocked check-in changed something: %v %v", vp.clients, vp.disconnects)
	}
	// Taking over on purpose works.
	if code, answer := post(t, base.URL, "/api/checkin", laptopToken, body(laptop, "laptop", true)); code != 200 || len(answer["disabled"].([]any)) != 1 {
		t.Fatalf("forced take-over: %d %v", code, answer)
	}
	if vp.clients[0]["enabled"] != false || len(vp.disconnects) == 0 {
		t.Fatalf("desk still on: %v %v", vp.clients, vp.disconnects)
	}
}
