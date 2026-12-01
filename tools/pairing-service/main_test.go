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
	mu         sync.Mutex
	clients    []map[string]any
	otpName    string
	otp        string
	passphrase string
	updates    []map[string]any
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
		f.mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{"status": true})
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
	s := &server{cfg: cfg, vibepollo: vibepollo, perm: perm, logins: map[string]*login{}, sessions: map[string]*session{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /login", s.handleLogin)
	mux.HandleFunc("GET /oidc/callback", s.handleCallback)
	mux.HandleFunc("POST /api/pair/start", s.withSession(s.handlePairStart))
	mux.HandleFunc("POST /api/pair/finish", s.withSession(s.handlePairFinish))
	mux.HandleFunc("POST /api/pair/cancel", s.withSession(s.handlePairCancel))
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
