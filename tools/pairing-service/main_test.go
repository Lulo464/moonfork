package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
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
	config      map[string]any
	patches     []map[string]any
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
		for _, c := range f.clients {
			if c["uuid"] != body["uuid"] {
				continue
			}
			if enabled, ok := body["enabled"].(bool); ok {
				c["enabled"] = enabled
			}
			for _, key := range []string{"virtual_display_layout", "always_use_virtual_display", "config_overrides"} {
				if value, ok := body[key]; ok {
					c[key] = value
				}
			}
		}
		f.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{"status": true})
	})
	mux.HandleFunc("GET /api/config", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		answer := map[string]any{"status": true, "platform": "windows"}
		for k, v := range f.config {
			answer[k] = v
		}
		json.NewEncoder(w).Encode(answer)
	})
	mux.HandleFunc("PATCH /api/config", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.patches = append(f.patches, body)
		if f.config == nil {
			f.config = map[string]any{}
		}
		for k, v := range body {
			f.config[k] = v
		}
		f.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{"status": true, "restartRequired": true})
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
		// Like Vibepollo: every placement must name a paired client, and a
		// client anchor must be one too.
		known := map[string]bool{}
		for _, c := range f.clients {
			known[c["uuid"].(string)] = true
		}
		placements, _ := body["placements"].(map[string]any)
		for uuid, raw := range placements {
			p := raw.(map[string]any)
			if !known[uuid] || (p["anchor_kind"] == "client" && !known[p["anchor_id"].(string)]) {
				f.mu.Unlock()
				w.WriteHeader(http.StatusBadRequest)
				json.NewEncoder(w).Encode(map[string]string{"error": "Every placement must name a paired client."})
				return
			}
		}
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
	mux := s.routes()
	srv := httptest.NewServer(mux)
	cfg.PublicURL = srv.URL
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
	if update["uuid"] != "new-uuid" || perm != want {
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

// browser follows redirects and keeps cookies, like the status page's user.
func browser(t *testing.T) *http.Client {
	jar, _ := cookiejar.New(nil)
	return &http.Client{Jar: jar}
}

func webPost(t *testing.T, c *http.Client, base, path, origin string) int {
	req, _ := http.NewRequest(http.MethodPost, base+path, nil)
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	defer func() { c.CheckRedirect = nil }()
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func getPage(t *testing.T, c *http.Client, url string) string {
	req, _ := http.NewRequest(http.MethodGet, url, nil)
	req.Header.Set("Accept-Language", "de")
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return string(body)
}

func TestStatusPageSignInAndActions(t *testing.T) {
	vp := &fakeVibepollo{
		clients: []map[string]any{
			{"uuid": "d1", "name": "desk", "enabled": true, "connected": true},
			{"uuid": "d2", "name": "desk screen 2", "enabled": true, "connected": true},
			{"uuid": "p", "name": "Pixel", "enabled": true},
		},
		config: map[string]any{"virtual_display_max_clients": float64(1)},
	}
	base, stop := newTestServer(t, vp, []string{"streaming"})
	defer stop()
	c := browser(t)

	page := getPage(t, c, base.URL+"/")
	for _, want := range []string{"Anmelden", "desk screen 2", "weicht ab: 1", "remote_monitor_mute_audio"} {
		if !strings.Contains(page, want) {
			t.Errorf("signed-out page lacks %q", want)
		}
	}
	if strings.Contains(page, "Alle Streams beenden") {
		t.Error("stop button shown while signed out")
	}
	// Signed out: actions go to the sign-in.
	if code := webPost(t, c, base.URL, "/web/stop-all", base.URL); code != http.StatusSeeOther || len(vp.disconnects) != 0 {
		t.Fatalf("signed-out stop: %d %v", code, vp.disconnects)
	}

	// Sign in through the OIDC provider; the cookie comes back with "/".
	page = getPage(t, c, base.URL+"/login?web=1")
	if !strings.Contains(page, "Angemeldet als") || !strings.Contains(page, "Alle Streams beenden") || !strings.Contains(page, "Korrigieren") {
		t.Fatalf("signed-in page: %s", page)
	}

	// Another site cannot trigger actions.
	if code := webPost(t, c, base.URL, "/web/stop-all", "https://evil.example"); code != http.StatusForbidden {
		t.Fatalf("cross-site stop: %d", code)
	}
	if code := webPost(t, c, base.URL, "/web/stop-all", ""); code != http.StatusForbidden {
		t.Fatalf("stop without origin: %d", code)
	}
	if len(vp.disconnects) != 0 {
		t.Fatalf("refused action disconnected: %v", vp.disconnects)
	}

	if code := webPost(t, c, base.URL, "/web/stop-all", base.URL); code != http.StatusSeeOther || len(vp.disconnects) != 2 {
		t.Fatalf("stop all: %d %v", code, vp.disconnects)
	}

	if code := webPost(t, c, base.URL, "/web/fix-settings", base.URL); code != http.StatusSeeOther || len(vp.patches) != 1 {
		t.Fatalf("fix: %d %v", code, vp.patches)
	}
	patch := vp.patches[0]
	if patch["virtual_display_max_clients"] != "2" || patch["remote_monitor_mute_audio"] != "true" || patch["virtual_display_layout"] != nil {
		t.Fatalf("patch: %v", patch)
	}
	page = getPage(t, c, base.URL+"/")
	if strings.Contains(page, "weicht ab") || !strings.Contains(page, "neu starten") {
		t.Fatalf("after fix: %s", page)
	}

	// Live view.
	resp, err := c.Get(base.URL + "/status.json")
	if err != nil {
		t.Fatal(err)
	}
	var live struct {
		Running []runningStream `json:"running"`
	}
	json.NewDecoder(resp.Body).Decode(&live)
	resp.Body.Close()
	if len(live.Running) != 2 || live.Running[0].Name != "desk" {
		t.Fatalf("status.json: %v", live)
	}

	if code := webPost(t, c, base.URL, "/web/logout", base.URL); code != http.StatusSeeOther {
		t.Fatalf("logout: %d", code)
	}
	if page := getPage(t, c, base.URL+"/"); strings.Contains(page, "Angemeldet als") {
		t.Fatal("still signed in after logout")
	}
}

func TestUpdateHelpers(t *testing.T) {
	if !newerVersion("v6.3.1", "6.3.0") || newerVersion("v6.3.0", "6.3.0") || newerVersion("v6.2.9", "6.3.0") || newerVersion("v7.0.0", "dev") {
		t.Fatal("version comparison")
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	f, _ := zw.Create("pairing-service.exe")
	f.Write([]byte("NEW PROGRAM"))
	f, _ = zw.Create("LIESMICH.txt")
	f.Write([]byte("text"))
	zw.Close()
	pkg := buf.Bytes()
	sum := sha256.Sum256(pkg)
	digest := "sha256:" + hex.EncodeToString(sum[:])

	release := fmt.Sprintf(`{"tag_name":"v6.4.0","html_url":"https://github.com/Lulo464/moonfork/releases/tag/v6.4.0","draft":false,"prerelease":false,
		"assets":[{"name":"MoonlightSetup-6.4.0.exe","state":"uploaded","browser_download_url":"https://github.com/x","digest":"sha256:00"},
		          {"name":"MoonlightPairingService-6.4.0.zip","state":"uploaded","browser_download_url":"https://github.com/Lulo464/moonfork/releases/download/v6.4.0/MoonlightPairingService-6.4.0.zip","digest":%q}]}`, digest)
	info, err := pickRelease([]byte(release), "6.3.0")
	if err != nil || info == nil || info.Version != "6.4.0" || info.Digest != digest {
		t.Fatalf("pick: %v %v", info, err)
	}
	if info, _ := pickRelease([]byte(release), "6.4.0"); info != nil {
		t.Fatal("same version offered")
	}
	if info, _ := pickRelease([]byte(strings.Replace(release, digest, "", 1)), "6.3.0"); info != nil {
		t.Fatal("release without digest offered")
	}

	if !digestOK(pkg, digest) || digestOK(append(pkg, 0), digest) {
		t.Fatal("digest check")
	}
	exe, err := exeFromPackage(pkg)
	if err != nil || string(exe) != "NEW PROGRAM" {
		t.Fatalf("exe from package: %q %v", exe, err)
	}

	dir := t.TempDir()
	current := dir + "/pairing-service.exe"
	os.WriteFile(current, []byte("OLD"), 0o755)
	if err := replaceExecutableAt(current, exe); err != nil {
		t.Fatal(err)
	}
	if now, _ := os.ReadFile(current); string(now) != "NEW PROGRAM" {
		t.Fatalf("replaced: %q", now)
	}
	if old, _ := os.ReadFile(current + ".old"); string(old) != "OLD" {
		t.Fatalf("kept old: %q", old)
	}
}

// Browsers send "Origin: null" on form posts under some referrer policies;
// the Referer then decides. The address the page was opened on counts too.
func TestSameOriginFallbacks(t *testing.T) {
	s := &server{cfg: &Config{PublicURL: "http://10.8.0.2:47900"}}
	req := func(host, origin, referer string) *http.Request {
		r := httptest.NewRequest(http.MethodPost, "http://"+host+"/web/stop-all", nil)
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if referer != "" {
			r.Header.Set("Referer", referer)
		}
		return r
	}
	cases := []struct {
		r    *http.Request
		want bool
	}{
		{req("10.8.0.2:47900", "http://10.8.0.2:47900", ""), true},
		{req("10.8.0.2:47900", "null", "http://10.8.0.2:47900/"), true},
		{req("localhost:47900", "http://localhost:47900", ""), true},
		{req("10.10.10.5:47900", "null", "http://10.10.10.5:47900/"), true},
		{req("10.8.0.2:47900", "null", ""), false},
		{req("10.8.0.2:47900", "https://evil.example", ""), false},
		{req("10.8.0.2:47900", "null", "https://evil.example/"), false},
		{req("10.8.0.2:47900", "http://10.8.0.2:47900.evil.example", ""), false},
	}
	for i, c := range cases {
		if got := s.sameOrigin(c.r); got != c.want {
			t.Errorf("case %d: got %v, want %v", i, got, c.want)
		}
	}
}

func TestStatusPageReferrerPolicy(t *testing.T) {
	rec := httptest.NewRecorder()
	securityHeaders(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if got := rec.Header().Get("Referrer-Policy"); got != "same-origin" {
		t.Fatalf("Referrer-Policy %q", got)
	}
}

// The client's leftmost stream loses its placement, so Vibepollo puts it
// right of the physical monitors and the other streams cannot overlap them.
func TestCheckinUnplacesTheLeftmostStream(t *testing.T) {
	vp := &fakeVibepollo{
		clients: []map[string]any{
			{"uuid": "d1", "name": "desk", "enabled": true},
			{"uuid": "d2", "name": "desk screen 2", "enabled": true},
		},
		layout: map[string]any{"version": float64(1), "placements": map[string]any{
			// From an older Moonfork: stream 2 left of stream 1.
			"d2": map[string]any{"anchor_kind": "client", "anchor_id": "d1", "edge": "left", "alignment": "start", "gap_px": float64(0)},
		}},
	}
	base, stop := newTestServer(t, vp, []string{"streaming"})
	defer stop()
	session := signIn(t, base.URL).Get("token")
	token := deviceTokenFor(t, base.URL, session, "00112233445566778899aabbccddeeff", "DESK")
	code, answer := post(t, base.URL, "/api/checkin", token, map[string]any{
		"installation_id": "00112233445566778899aabbccddeeff", "label": "DESK",
		"devices":    []map[string]string{{"name": "desk"}, {"name": "desk screen 2"}},
		"placements": []map[string]any{{"device": 0, "anchor": 1, "edge": "right", "alignment": "start"}},
		"unplaced":   []int{1},
	})
	if code != 200 {
		t.Fatalf("check-in: %d %v", code, answer)
	}
	placements := vp.layout["placements"].(map[string]any)
	if _, ok := placements["d2"]; ok {
		t.Fatalf("leftmost stream kept a placement: %v", placements)
	}
	if p, ok := placements["d1"].(map[string]any); !ok || p["anchor_id"] != "d2" || p["edge"] != "right" {
		t.Fatalf("stream 1: %v", placements)
	}
}

// Placements of devices that are no longer paired made Vibepollo refuse the
// whole layout; they are dropped now.
func TestCheckinDropsStalePlacements(t *testing.T) {
	vp := &fakeVibepollo{
		clients: []map[string]any{
			{"uuid": "d1", "name": "desk", "enabled": true},
			{"uuid": "d2", "name": "desk screen 2", "enabled": true},
			{"uuid": "p", "name": "Pixel", "enabled": true},
		},
		layout: map[string]any{"version": float64(1), "placements": map[string]any{
			"gone": map[string]any{"anchor_kind": "client", "anchor_id": "d1", "edge": "right", "alignment": "start", "gap_px": float64(0)},
			"p":    map[string]any{"anchor_kind": "client", "anchor_id": "gone", "edge": "right", "alignment": "start", "gap_px": float64(0)},
			"keep": map[string]any{"anchor_kind": "physical", "anchor_id": "DISPLAY1", "edge": "left", "alignment": "center", "gap_px": float64(0)},
		}},
	}
	// "keep" names no paired device either.
	base, stop := newTestServer(t, vp, []string{"streaming"})
	defer stop()
	session := signIn(t, base.URL).Get("token")
	token := deviceTokenFor(t, base.URL, session, "00112233445566778899aabbccddeeff", "DESK")
	code, answer := post(t, base.URL, "/api/checkin", token, map[string]any{
		"installation_id": "00112233445566778899aabbccddeeff", "label": "DESK",
		"devices":    []map[string]string{{"name": "desk"}, {"name": "desk screen 2"}},
		"placements": []map[string]any{{"device": 1, "anchor": 0, "edge": "right", "alignment": "end"}},
		"unplaced":   []int{0},
	})
	if code != 200 || answer["warnings"] != nil {
		t.Fatalf("check-in: %d %v", code, answer)
	}
	placements := vp.layout["placements"].(map[string]any)
	if len(placements) != 1 || placements["d2"] == nil {
		t.Fatalf("layout: %v", placements)
	}
}

func TestAutoInstallTriesAVersionOnce(t *testing.T) {
	dir := t.TempDir()
	s := &server{cfg: &Config{StateFile: dir + "/state.json"}}
	release := &releaseInfo{Version: "9.9.9", AssetURL: "http://127.0.0.1:1/none.zip", Digest: "sha256:00"}
	s.autoInstall(release) // the download fails
	data, err := os.ReadFile(dir + "/state.json.auto-update")
	if err != nil || string(data) != "9.9.9" {
		t.Fatalf("marker: %q %v", data, err)
	}
	if len(s.events) != 1 {
		t.Fatalf("events after a failed try: %v", s.events)
	}
	s.autoInstall(release)
	if len(s.events) != 1 {
		t.Fatalf("tried the same version again: %v", s.events)
	}
}

func TestCheckinTurnsHostMonitorsOff(t *testing.T) {
	vp := &fakeVibepollo{clients: []map[string]any{
		{"uuid": "d1", "name": "desk", "enabled": false, "perm": float64(1 << 26), "virtual_display_layout": ""},
		{"uuid": "d2", "name": "desk screen 2", "enabled": true},
	}}
	base, stop := newTestServer(t, vp, []string{"streaming"})
	defer stop()
	session := signIn(t, base.URL).Get("token")
	desk := "00112233445566778899aabbccddeeff"
	token := deviceTokenFor(t, base.URL, session, desk, "DESK")
	checkin := func() {
		code, answer := post(t, base.URL, "/api/checkin", token, map[string]any{
			"installation_id": desk, "devices": []map[string]string{{"name": "desk"}, {"name": "desk screen 2"}},
		})
		if code != 200 || answer["warnings"] != nil {
			t.Fatalf("check-in: %d %v", code, answer)
		}
	}
	checkin()
	var changed []map[string]any
	for _, u := range vp.updates {
		if _, ok := u["virtual_display_layout"]; ok {
			changed = append(changed, u)
		}
	}
	if len(changed) != 1 {
		t.Fatalf("layout updates: %v", vp.updates)
	}
	u := changed[0]
	if u["uuid"] != "d1" || u["virtual_display_layout"] != "exclusive" || u["always_use_virtual_display"] != true ||
		u["perm"] != float64(1<<26) || u["name"] != "desk" {
		t.Fatalf("stream 1 update: %v", u)
	}
	if _, ok := u["enabled"]; ok {
		t.Fatalf("update sent a stale enabled: %v", u)
	}
	if vp.clients[0]["enabled"] != true {
		t.Fatal("stream 1 not enabled")
	}
	// Nothing to change the second time.
	before := len(vp.updates)
	checkin()
	if len(vp.updates) != before {
		t.Fatalf("second check-in updated: %v", vp.updates[before:])
	}
}

func TestPhysicalDisplayChanges(t *testing.T) {
	device := map[string]any{"virtual_display_layout": "exclusive", "always_use_virtual_display": true}
	if c := physicalDisplayChanges(device, "off"); len(c) != 0 {
		t.Fatalf("off, already set: %v", c)
	}
	if c := physicalDisplayChanges(device, "on"); len(c) != 1 || c["virtual_display_layout"] != "extended" {
		t.Fatalf("on: %v", c)
	}
	if c := physicalDisplayChanges(map[string]any{}, "keep"); len(c) != 0 {
		t.Fatalf("keep: %v", c)
	}
	cfg := Config{PhysicalDisplays: "sometimes", PublicURL: "http://10.8.0.2:47900"}
	cfg.OIDC = OIDCConfig{Issuer: "https://id", ClientID: "x"}
	cfg.Vibepollo.Token = "t"
	if err := cfg.validate(); err == nil || !strings.Contains(err.Error(), "physical_displays") {
		t.Fatalf("bad value accepted: %v", err)
	}
}

func TestCheckinUncapsGames(t *testing.T) {
	vp := &fakeVibepollo{clients: []map[string]any{
		{"uuid": "d1", "name": "desk", "enabled": true, "config_overrides": map[string]any{"nvenc_preset": "p4"}},
		{"uuid": "d2", "name": "desk screen 2", "enabled": true},
		{"uuid": "phone", "name": "Pixel", "enabled": true},
	}}
	base, stop := newTestServer(t, vp, []string{"streaming"})
	defer stop()
	session := signIn(t, base.URL).Get("token")
	desk := "00112233445566778899aabbccddeeff"
	token := deviceTokenFor(t, base.URL, session, desk, "DESK")
	checkin := func() {
		code, answer := post(t, base.URL, "/api/checkin", token, map[string]any{
			"installation_id": desk, "devices": []map[string]string{{"name": "desk"}, {"name": "desk screen 2"}},
		})
		if code != 200 || answer["warnings"] != nil {
			t.Fatalf("check-in: %d %v", code, answer)
		}
	}
	checkin()
	overrides := func(uuid string) map[string]any {
		for _, c := range vp.clients {
			if c["uuid"] == uuid {
				o, _ := c["config_overrides"].(map[string]any)
				return o
			}
		}
		return nil
	}
	d1 := overrides("d1")
	if d1["frame_limiter_enable"] != "false" || d1["frame_limiter_auto_virtual_framegen"] != "disabled" || d1["nvenc_preset"] != "p4" {
		t.Fatalf("stream 1 overrides: %v", d1)
	}
	if d2 := overrides("d2"); d2["frame_limiter_auto_virtual_framegen"] != "disabled" {
		t.Fatalf("stream 2 overrides: %v", d2)
	}
	if overrides("phone") != nil {
		t.Fatal("a device paired by hand was changed")
	}
	// The layout update of stream 1 must not drop the overrides.
	for _, u := range vp.updates {
		if u["uuid"] == "d1" {
			if o, _ := u["config_overrides"].(map[string]any); o["frame_limiter_enable"] != "false" {
				t.Fatalf("update without the overrides: %v", u)
			}
		}
	}
	before := len(vp.updates)
	checkin()
	if len(vp.updates) != before {
		t.Fatalf("second check-in updated: %v", vp.updates[before:])
	}
}

func fakeProgram(subsystem uint16) []byte {
	exe := make([]byte, 0x200)
	exe[0], exe[1] = 'M', 'Z'
	binary.LittleEndian.PutUint32(exe[0x3c:], 0x80)
	copy(exe[0x80:], "PE\x00\x00")
	binary.LittleEndian.PutUint16(exe[0x80+4+20+68:], subsystem)
	return exe
}

func TestTrayProgramIsAGUICopy(t *testing.T) {
	gui, err := guiSubsystemCopy(fakeProgram(3))
	if err != nil {
		t.Fatal(err)
	}
	if got := binary.LittleEndian.Uint16(gui[0x80+4+20+68:]); got != 2 {
		t.Fatalf("subsystem %d", got)
	}
	if _, err := guiSubsystemCopy([]byte("#!/bin/sh\n")); err == nil {
		t.Fatal("a non-Windows file was accepted")
	}

	dir := t.TempDir()
	self, tray := dir+"/pairing-service.exe", dir+"/pairing-tray.exe"
	os.WriteFile(self, fakeProgram(3), 0o755)
	if err := writeTrayProgram(self, tray); err != nil {
		t.Fatal(err)
	}
	first, _ := os.ReadFile(tray)
	if !bytes.Equal(first, gui) {
		t.Fatal("tray program differs from the GUI copy")
	}
	// Unchanged service: nothing is rewritten.
	if err := writeTrayProgram(self, tray); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tray + ".old"); err == nil {
		t.Fatal("rewrote an up-to-date tray program")
	}
	// A new service version replaces it.
	next := fakeProgram(3)
	next[0x1ff] = 1
	os.WriteFile(self, next, 0o755)
	if err := writeTrayProgram(self, tray); err != nil {
		t.Fatal(err)
	}
	if now, _ := os.ReadFile(tray); now[0x1ff] != 1 {
		t.Fatal("tray program not updated")
	}
}

func TestStatusJSONHasVersion(t *testing.T) {
	base, stop := newTestServer(t, &fakeVibepollo{}, []string{"streaming"})
	defer stop()
	resp, err := http.Get(base.URL + "/status.json")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var answer map[string]any
	json.NewDecoder(resp.Body).Decode(&answer)
	if answer["version"] != version || answer["vibepollo"] != true {
		t.Fatalf("status: %v", answer)
	}
}

func TestTrayTaskXMLRoundTrip(t *testing.T) {
	program := `C:\Program Files\MoonlightPairingService\pairing-tray.exe`
	url := "http://10.10.10.87:47900"
	task := trayTaskXML(program, `C:\Program Files\MoonlightPairingService`, url)
	data := utf8FromTaskXML(utf16WithBOM(task))
	if !trayTaskMatches(data, program, url) {
		t.Fatalf("own task not recognised:\n%s", data)
	}
	if trayTaskMatches(data, program, "http://10.10.10.50:47900") {
		t.Fatal("task for another address matched")
	}
	// schtasks may print the program in quotes.
	quoted := bytes.Replace(data, []byte("<Command>"), []byte("<Command>&#34;"), 1)
	quoted = bytes.Replace(quoted, []byte("</Command>"), []byte("&#34;</Command>"), 1)
	if !trayTaskMatches(quoted, program, url) {
		t.Fatal("quoted program not recognised")
	}
}

func TestTrayUpdateCheck(t *testing.T) {
	base, stop := newTestServer(t, &fakeVibepollo{}, []string{"streaming"})
	defer stop()
	// Without the tray's header (for example from a web page): refused.
	resp, err := http.Post(base.URL+"/tray/update-check", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("without header: %d", resp.StatusCode)
	}
	req, _ := http.NewRequest(http.MethodPost, base.URL+"/tray/update-check", nil)
	req.Header.Set("X-Moonfork-Tray", "1")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var answer map[string]any
	json.NewDecoder(resp.Body).Decode(&answer)
	// A development build does not update itself.
	if resp.StatusCode != http.StatusOK || answer["possible"] != false || answer["current"] != version {
		t.Fatalf("check: %d %v", resp.StatusCode, answer)
	}
}
