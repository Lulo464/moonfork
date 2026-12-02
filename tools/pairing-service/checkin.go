package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"
)

var installationIDPattern = regexp.MustCompile(`^[0-9a-f]{16,64}$`)

// handleDeviceToken gives a signed-in installation a long-lived token that
// lets it check in without the browser. It cannot pair.
func (s *server) handleDeviceToken(w http.ResponseWriter, r *http.Request, sess *session) {
	var body struct {
		InstallationID string `json:"installation_id"`
		Label          string `json:"label"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !installationIDPattern.MatchString(body.InstallationID) {
		apiError(w, http.StatusBadRequest, "installation_id is missing or invalid")
		return
	}
	token, err := s.state.IssueDeviceToken(body.InstallationID, cleanDeviceName(body.Label), sess.identity)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "could not store the device token: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"device_token": token, "expires_in": int(deviceTokenLifetime.Seconds())})
}

type checkinRequest struct {
	InstallationID string            `json:"installation_id"`
	Label          string            `json:"label"`
	Devices        []layoutDevice    `json:"devices"`
	Placements     []layoutPlacement `json:"placements"`
	// Take over even while another device streams.
	Force bool `json:"force"`
	// Devices whose placement is removed, so Vibepollo puts them right of
	// the physical monitors (the client's leftmost stream).
	Unplaced []int `json:"unplaced"`
}

// handleCheckin makes the calling installation the active one: the streams of
// every other known installation are disconnected and disabled in Vibepollo,
// its own devices enabled, and the display arrangement rebuilt from its
// placements alone. Devices nobody checked in with (paired by hand) stay as
// they are.
func (s *server) handleCheckin(w http.ResponseWriter, r *http.Request, sess *session) {
	var body checkinRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !installationIDPattern.MatchString(body.InstallationID) ||
		len(body.Devices) > 16 {
		apiError(w, http.StatusBadRequest, "invalid request")
		return
	}
	if sess.installation != "" && sess.installation != body.InstallationID {
		apiError(w, http.StatusForbidden, "this device token belongs to another installation")
		return
	}
	for _, p := range body.Placements {
		if p.Device < 0 || p.Device >= len(body.Devices) || p.Anchor < 0 || p.Anchor >= len(body.Devices) ||
			p.Device == p.Anchor || !layoutEdges[p.Edge] || !layoutAlignments[p.Alignment] {
			apiError(w, http.StatusBadRequest, "invalid placement")
			return
		}
	}
	label := cleanDeviceName(body.Label)

	clients, err := s.vibepollo.Clients()
	if err != nil {
		apiError(w, http.StatusBadGateway, err.Error())
		return
	}
	byUUID := map[string]map[string]any{}
	for _, c := range clients {
		byUUID[clientUUID(c)] = c
	}

	// This installation's devices; a stream that is not paired yet has none.
	uuids := make([]string, len(body.Devices))
	for i, d := range body.Devices {
		if uuid, err := resolveDevice(clients, d); err == nil {
			uuids[i] = uuid
		}
	}

	s.state.mu.Lock()
	// Another Moonlight device streaming right now keeps the host unless the
	// user explicitly takes over.
	if !body.Force {
		claimed := map[string]bool{}
		for _, u := range uuids {
			claimed[u] = true
		}
		for id, other := range s.state.Installations {
			if id == body.InstallationID {
				continue
			}
			for _, u := range other.UUIDs {
				if c := byUUID[u]; c != nil && !claimed[u] {
					if connected, _ := c["connected"].(bool); connected {
						s.state.mu.Unlock()
						writeJSON(w, http.StatusConflict, map[string]any{
							"error": "another device is streaming", "busy": true, "active_label": other.Label,
						})
						return
					}
				}
			}
		}
	}
	previous := s.state.Active
	s.state.claim(body.InstallationID, uuids, false)
	inst := s.state.installation(body.InstallationID)
	if label != "" {
		inst.Label = label
	}
	inst.LastSeen = time.Now()
	inst.Subject = sess.identity.Subject
	mine := map[string]bool{}
	for _, u := range inst.UUIDs {
		mine[u] = true
	}
	others := map[string]string{} // uuid -> installation label
	for id, other := range s.state.Installations {
		if id == body.InstallationID {
			continue
		}
		for _, u := range other.UUIDs {
			others[u] = other.Label
		}
	}
	s.state.Active = body.InstallationID
	saveErr := s.state.save()
	s.state.mu.Unlock()
	if saveErr != nil {
		log.Printf("check-in: saving state: %v", saveErr)
	}

	disabled := []string{}
	var problems []string
	for uuid := range others {
		c := byUUID[uuid]
		if c == nil {
			continue
		}
		enabled, _ := c["enabled"].(bool)
		connected, _ := c["connected"].(bool)
		if connected || enabled {
			if err := s.vibepollo.Disconnect(uuid); err != nil && connected {
				problems = append(problems, err.Error())
			}
		}
		if enabled {
			if err := s.vibepollo.SetEnabled(uuid, false); err != nil {
				problems = append(problems, err.Error())
				continue
			}
			disabled = append(disabled, clientName(c))
		}
	}
	for uuid := range mine {
		if c := byUUID[uuid]; c != nil {
			if enabled, ok := c["enabled"].(bool); ok && !enabled {
				if err := s.vibepollo.SetEnabled(uuid, true); err != nil {
					problems = append(problems, err.Error())
				}
			}
		}
	}

	// This installation's devices in Vibepollo: no frame cap on any of them,
	// and stream 1 (device 0, the normal stream) decides with its virtual
	// display layout whether the host's monitors stay on. Remote Monitor
	// streams extend it. One update per device, as each sends every field.
	for i, uuid := range uuids {
		c := byUUID[uuid]
		if c == nil {
			continue
		}
		changes := map[string]any{}
		if s.cfg.GameFrameCap == "off" {
			if overrides, changed := uncappedOverrides(c); changed {
				changes["config_overrides"] = overrides
			}
		}
		if i == 0 && s.cfg.PhysicalDisplays != "keep" {
			for key, value := range physicalDisplayChanges(c, s.cfg.PhysicalDisplays) {
				changes[key] = value
			}
		}
		if len(changes) > 0 {
			if err := s.vibepollo.UpdateClient(c, changes); err != nil {
				problems = append(problems, err.Error())
			}
		}
	}

	// The arrangement: this installation's placements, nothing of the others.
	placed := map[string]map[string]any{}
	for _, p := range body.Placements {
		device, anchor := uuids[p.Device], uuids[p.Anchor]
		if device == "" || anchor == "" {
			continue
		}
		placed[device] = map[string]any{
			"anchor_kind": "client", "anchor_id": anchor,
			"edge": p.Edge, "alignment": p.Alignment, "gap_px": 0,
		}
	}
	removed := map[string]bool{}
	for uuid := range others {
		removed[uuid] = true
	}
	for _, index := range body.Unplaced {
		if index >= 0 && index < len(uuids) && uuids[index] != "" {
			if _, isPlaced := placed[uuids[index]]; !isPlaced {
				removed[uuids[index]] = true
			}
		}
	}
	if len(placed) > 0 || len(removed) > 0 {
		current, physical, err := s.vibepollo.DisplayLayout()
		if err == nil {
			err = s.vibepollo.SetDisplayLayout(mergeLayout(current, placed, removed, newKnownDisplays(clients, physical)))
		}
		if err != nil {
			problems = append(problems, err.Error())
		}
	}

	switched := previous != body.InstallationID
	name := label
	if name == "" {
		name = body.InstallationID[:8]
	}
	if switched || len(disabled) > 0 {
		de := name + " ist jetzt aktiv"
		en := name + " is active now"
		if len(disabled) > 0 {
			de += fmt.Sprintf(" – %d Bildschirm(e) anderer Geräte deaktiviert", len(disabled))
			en += fmt.Sprintf(" – %d display(s) of other devices disabled", len(disabled))
		}
		s.event(eventOK, de, en, strings.Join(disabled, ", "))
	}
	if len(problems) > 0 {
		s.event(eventError, "Meldung von "+name+" unvollständig", "Check-in of "+name+" incomplete", strings.Join(problems, "; "))
	}

	answer := map[string]any{"uuids": uuids, "disabled": disabled, "switched": switched}
	if len(problems) > 0 {
		answer["warnings"] = problems
	}
	writeJSON(w, http.StatusOK, answer)
}

// physicalDisplayChanges is what stream 1's device needs so the host's own
// monitors are off ("off": only virtual displays, the stream on one of its
// own) or stay on ("on": the virtual display extends the desktop).
func physicalDisplayChanges(device map[string]any, mode string) map[string]any {
	changes := map[string]any{}
	layout, _ := device["virtual_display_layout"].(string)
	switch mode {
	case "off":
		if layout != "exclusive" {
			changes["virtual_display_layout"] = "exclusive"
		}
		if always, _ := device["always_use_virtual_display"].(bool); !always {
			changes["always_use_virtual_display"] = true
		}
	case "on":
		if layout != "extended" {
			changes["virtual_display_layout"] = "extended"
		}
	}
	return changes
}

// Per-device Vibepollo settings that leave games uncapped: the frame limiter
// (NVIDIA control panel or RTSS limit) off, and the virtual display at the
// stream rate without its matching game cap.
var uncappedSettings = map[string]string{
	"frame_limiter_enable":                "false",
	"frame_limiter_auto_virtual_framegen": "disabled",
}

// uncappedOverrides is the device's config_overrides with uncappedSettings
// added, and whether that changes anything. Other overrides stay.
func uncappedOverrides(device map[string]any) (map[string]any, bool) {
	overrides := map[string]any{}
	if current, ok := device["config_overrides"].(map[string]any); ok {
		for key, value := range current {
			overrides[key] = value
		}
	}
	changed := false
	for key, want := range uncappedSettings {
		if current, _ := overrides[key].(string); current != want {
			overrides[key] = want
			changed = true
		}
	}
	return overrides, changed
}
