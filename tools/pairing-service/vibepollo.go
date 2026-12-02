package main

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// Vibepollo talks to the host's admin API (the web UI port, 47990).
type Vibepollo struct {
	cfg    VibepolloConfig
	client *http.Client
}

func newVibepollo(cfg VibepolloConfig) (*Vibepollo, error) {
	tlsConfig := &tls.Config{}
	pin := strings.ToLower(strings.ReplaceAll(cfg.CertSHA256, ":", ""))
	// Vibepollo's web certificate is self-signed. Either pin it, or (for
	// localhost) skip the check.
	tlsConfig.InsecureSkipVerify = true
	if pin != "" {
		if len(pin) != 64 {
			return nil, errors.New("vibepollo.cert_sha256 must be a SHA-256 fingerprint")
		}
		tlsConfig.VerifyPeerCertificate = func(raw [][]byte, _ [][]*x509.Certificate) error {
			if len(raw) == 0 {
				return errors.New("no certificate")
			}
			sum := sha256.Sum256(raw[0])
			if hex.EncodeToString(sum[:]) != pin {
				return errors.New("Vibepollo certificate does not match vibepollo.cert_sha256")
			}
			return nil
		}
	}
	return &Vibepollo{
		cfg: cfg,
		client: &http.Client{
			Timeout:   15 * time.Second,
			Transport: &http.Transport{TLSClientConfig: tlsConfig, Proxy: nil},
		},
	}, nil
}

func (v *Vibepollo) call(method, path string, body any, out any) error {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, v.cfg.URL+path, reader)
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if v.cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+v.cfg.Token)
	} else {
		req.SetBasicAuth(v.cfg.Username, v.cfg.Password)
	}
	resp, err := v.client.Do(req)
	if err != nil {
		return fmt.Errorf("Vibepollo unreachable: %w", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return fmt.Errorf("Vibepollo refused %s %s (%d): check the API token or login", method, path, resp.StatusCode)
	}
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("Vibepollo %s %s: %d %s", method, path, resp.StatusCode, strings.TrimSpace(string(data)))
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("Vibepollo %s %s: unexpected answer: %w", method, path, err)
		}
	}
	return nil
}

// RequestOTP makes Vibepollo accept one pairing with this PIN and
// passphrase within the next 3 minutes. The device gets deviceName.
func (v *Vibepollo) RequestOTP(passphrase, deviceName string) (string, error) {
	var answer struct {
		OTP     string `json:"otp"`
		Status  bool   `json:"status"`
		Message string `json:"message"`
	}
	err := v.call(http.MethodPost, "/api/otp", map[string]string{"passphrase": passphrase, "deviceName": deviceName}, &answer)
	if err != nil {
		return "", err
	}
	if !answer.Status || answer.OTP == "" {
		return "", fmt.Errorf("Vibepollo made no one-time PIN: %s", answer.Message)
	}
	return answer.OTP, nil
}

// Clients lists the paired devices. Every entry is kept as Vibepollo sent it,
// because /api/clients/update replaces all of a device's settings.
func (v *Vibepollo) Clients() ([]map[string]any, error) {
	var answer struct {
		NamedCerts []map[string]any `json:"named_certs"`
	}
	if err := v.call(http.MethodGet, "/api/clients/list", nil, &answer); err != nil {
		return nil, err
	}
	return answer.NamedCerts, nil
}

// GrantPermissions adds perm to a device and keeps its other settings.
func (v *Vibepollo) GrantPermissions(device map[string]any, perm uint32) (uint32, error) {
	current := uint32(0)
	if value, ok := device["perm"].(float64); ok {
		current = uint32(value)
	}
	if err := v.UpdateClient(device, map[string]any{"perm": current | perm}); err != nil {
		return current, err
	}
	return current | perm, nil
}

// UpdateClient changes some settings of a device and keeps the others:
// Vibepollo's update replaces every field, so the listed entry is sent back
// with the changes applied.
func (v *Vibepollo) UpdateClient(device map[string]any, changes map[string]any) error {
	update := map[string]any{}
	for key, value := range device {
		switch key {
		// Read-only state from the list; "enabled" is changed on its own
		// (SetEnabled) and may be newer than this entry.
		case "connected", "last_seen", "requested_resolution_catalog_supported", "enabled":
			continue
		}
		update[key] = value
	}
	for key, value := range changes {
		update[key] = value
	}
	var answer struct {
		Status bool `json:"status"`
	}
	if err := v.call(http.MethodPost, "/api/clients/update", update, &answer); err != nil {
		return err
	}
	if !answer.Status {
		return fmt.Errorf("Vibepollo did not update device %s", clientUUID(device))
	}
	return nil
}

func clientUUID(device map[string]any) string {
	value, _ := device["uuid"].(string)
	return value
}

func clientName(device map[string]any) string {
	value, _ := device["name"].(string)
	return value
}

// DisplayLayout is Vibepollo's arrangement of client displays (Devices →
// Arrange client displays): {"version": 1, "placements": {uuid: {...}}},
// and the ids of the physical monitors it sees now (nil if it lists none).
func (v *Vibepollo) DisplayLayout() (map[string]any, map[string]bool, error) {
	var answer struct {
		Layout map[string]any `json:"layout"`
		Nodes  []struct {
			ID   string `json:"id"`
			Kind string `json:"kind"`
		} `json:"nodes"`
	}
	if err := v.call(http.MethodGet, "/api/clients/display-layout", nil, &answer); err != nil {
		return nil, nil, err
	}
	if answer.Layout == nil {
		answer.Layout = map[string]any{}
	}
	var physical map[string]bool
	for _, node := range answer.Nodes {
		if node.Kind == "physical" {
			if physical == nil {
				physical = map[string]bool{}
			}
			physical[node.ID] = true
		}
	}
	return answer.Layout, physical, nil
}

func (v *Vibepollo) SetDisplayLayout(layout map[string]any) error {
	return v.call(http.MethodPut, "/api/clients/display-layout", layout, nil)
}

// SetEnabled enables or disables a paired device without touching its other
// settings; a disabled device cannot stream.
func (v *Vibepollo) SetEnabled(uuid string, enabled bool) error {
	var answer struct {
		Status bool `json:"status"`
	}
	if err := v.call(http.MethodPost, "/api/clients/update", map[string]any{"uuid": uuid, "enabled": enabled}, &answer); err != nil {
		return err
	}
	if !answer.Status {
		return fmt.Errorf("Vibepollo did not change device %s", uuid)
	}
	return nil
}

// Disconnect ends a device's running streams.
func (v *Vibepollo) Disconnect(uuid string) error {
	return v.call(http.MethodPost, "/api/clients/disconnect", map[string]string{"uuid": uuid}, nil)
}
