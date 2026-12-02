package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

// Config is read from a JSON file (see config.example.json).
type Config struct {
	// Address to listen on, e.g. "10.8.0.2:47900" (the WireGuard address of
	// this PC) or ":47900".
	Listen string `json:"listen"`
	// How clients and the OIDC provider reach this service, e.g.
	// "http://10.8.0.2:47900". The OIDC redirect URI is <public_url>/oidc/callback.
	PublicURL string `json:"public_url"`
	// Optional TLS certificate and key (PEM). Without them the service speaks
	// plain HTTP, which is fine inside WireGuard only.
	TLSCert string `json:"tls_cert"`
	TLSKey  string `json:"tls_key"`

	OIDC      OIDCConfig      `json:"oidc"`
	Vibepollo VibepolloConfig `json:"vibepollo"`

	// Where the service keeps installations and device tokens. Default:
	// pairing-service-state.json next to the configuration file.
	StateFile string `json:"state_file"`

	// Vibepollo settings the status page checks and can fix. Default:
	// remote_monitor_mute_audio = true, virtual_display_max_clients >= 2 (and
	// virtual_display_layout = extended with physical_displays "keep"). An
	// empty object checks nothing.
	HostSettings map[string]string `json:"host_settings"`

	// The GitHub repository whose releases update the service. Default:
	// Lulo464/moonfork; "" turns update checks off.
	UpdateRepo *string `json:"update_repo"`

	// Install a newer release on its own (at start and every 6 hours) and
	// restart. Default true; false only shows it on the status page.
	AutoUpdate *bool `json:"auto_update"`

	// Windows: a tray icon for every signed-in user (pairing-tray.exe, from
	// a sign-in task the service registers). Default true.
	Tray *bool `json:"tray"`

	// Permissions a newly paired device gets. Names: list, view, launch,
	// controller, touch, pen, mouse, keyboard, clipboard_set, clipboard_read,
	// file_upload, file_download, server_cmd.
	Permissions []string `json:"permissions"`

	// What the host's own monitors do while the active device streams:
	// "off" (default) turns them off, "on" keeps them on, "keep" leaves the
	// device settings in Vibepollo alone. The service sets this on stream 1's
	// device at check-in (Vibepollo: virtual display layout of the device);
	// Remote Monitor streams extend stream 1's virtual display.
	PhysicalDisplays string `json:"physical_displays"`

	// Whether Vibepollo caps games to the stream's frame rate for this
	// service's devices. "off" (default): the service sets per-device
	// overrides that turn Vibepollo's frame limiter and its virtual-display
	// game cap off, so the host renders as fast as it can and the stream
	// sends the frame rate the client asked for. "keep": Vibepollo's own
	// settings apply.
	GameFrameCap string `json:"game_frame_cap"`
}

type OIDCConfig struct {
	// Issuer URL, e.g. "https://id.example.com" (Pocket ID).
	Issuer       string `json:"issuer"`
	ClientID     string `json:"client_id"`
	ClientSecret string `json:"client_secret"` // empty for a public client (PKCE only)
	// Scopes to request. Default: openid profile email groups.
	Scopes []string `json:"scopes"`
	// Who may pair. A user passes when any list matches; with all three
	// empty, every user of the provider passes.
	AllowedSubjects []string `json:"allowed_subjects"`
	AllowedEmails   []string `json:"allowed_emails"`
	AllowedGroups   []string `json:"allowed_groups"`
}

type VibepolloConfig struct {
	// Web UI / API address. Default: https://localhost:47990
	URL string `json:"url"`
	// An API token from Vibepollo (preferred) allowed to use
	// POST /api/otp, GET /api/clients/list and POST /api/clients/update.
	Token string `json:"token"`
	// Or the web UI login.
	Username string `json:"username"`
	Password string `json:"password"`
	// SHA-256 fingerprint of Vibepollo's web certificate (hex, colons
	// allowed). Empty: the certificate is not checked, which is only safe
	// when url points to this PC (localhost).
	CertSHA256 string `json:"cert_sha256"`
}

// Vibepollo's crypto::PERM bits.
var permissionBits = map[string]uint32{
	"controller":     1 << 8,
	"touch":          1 << 9,
	"pen":            1 << 10,
	"mouse":          1 << 11,
	"keyboard":       1 << 12,
	"clipboard_set":  1 << 16,
	"clipboard_read": 1 << 17,
	"file_upload":    1 << 18,
	"file_download":  1 << 19,
	"server_cmd":     1 << 20,
	"list":           1 << 24,
	"view":           1 << 25,
	"launch":         1 << 26,
}

func loadConfig(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	cfg := &Config{}
	if err := json.Unmarshal(data, cfg); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if cfg.StateFile == "" {
		cfg.StateFile = filepath.Join(filepath.Dir(path), "pairing-service-state.json")
	}
	return cfg, cfg.validate()
}

func (c *Config) validate() error {
	if c.Listen == "" {
		c.Listen = ":47900"
	}
	c.PublicURL = strings.TrimRight(c.PublicURL, "/")
	if u, err := url.Parse(c.PublicURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("public_url must be an http(s) URL, e.g. http://10.8.0.2:47900")
	}
	if (c.TLSCert == "") != (c.TLSKey == "") {
		return errors.New("tls_cert and tls_key go together")
	}
	c.OIDC.Issuer = strings.TrimRight(c.OIDC.Issuer, "/")
	if c.OIDC.Issuer == "" || c.OIDC.ClientID == "" {
		return errors.New("oidc.issuer and oidc.client_id are required")
	}
	if len(c.OIDC.Scopes) == 0 {
		c.OIDC.Scopes = []string{"openid", "profile", "email", "groups"}
	}
	if c.Vibepollo.URL == "" {
		c.Vibepollo.URL = "https://localhost:47990"
	}
	c.Vibepollo.URL = strings.TrimRight(c.Vibepollo.URL, "/")
	if c.Vibepollo.Token == "" && (c.Vibepollo.Username == "" || c.Vibepollo.Password == "") {
		return errors.New("vibepollo.token, or vibepollo.username and vibepollo.password, are required")
	}
	switch c.PhysicalDisplays {
	case "":
		c.PhysicalDisplays = "off"
	case "off", "on", "keep":
	default:
		return errors.New(`physical_displays must be "off", "on" or "keep"`)
	}
	switch c.GameFrameCap {
	case "":
		c.GameFrameCap = "off"
	case "off", "keep":
	default:
		return errors.New(`game_frame_cap must be "off" or "keep"`)
	}
	if len(c.Permissions) == 0 {
		c.Permissions = []string{"list", "view", "launch", "controller", "touch", "pen", "mouse", "keyboard"}
	}
	_, err := c.permissionMask()
	return err
}

func (c *Config) permissionMask() (uint32, error) {
	var mask uint32
	for _, name := range c.Permissions {
		bit, ok := permissionBits[strings.ToLower(strings.TrimSpace(name))]
		if !ok {
			return 0, fmt.Errorf("unknown permission %q", name)
		}
		mask |= bit
	}
	return mask, nil
}
