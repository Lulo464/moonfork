package main

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
)

type layoutDevice struct {
	UUID string `json:"uuid"`
	Name string `json:"name"`
}

type layoutPlacement struct {
	Device    int    `json:"device"`
	Anchor    int    `json:"anchor"`
	Edge      string `json:"edge"`
	Alignment string `json:"alignment"`
}

type layoutRequest struct {
	Devices    []layoutDevice    `json:"devices"`
	Placements []layoutPlacement `json:"placements"`
}

var (
	layoutEdges      = map[string]bool{"left": true, "right": true, "above": true, "below": true}
	layoutAlignments = map[string]bool{"start": true, "center": true, "end": true}
)

// resolveDevice finds a stream's device in Vibepollo: by UUID when it still
// exists, else by its unique name.
func resolveDevice(clients []map[string]any, d layoutDevice) (string, error) {
	if d.UUID != "" {
		for _, c := range clients {
			if clientUUID(c) == d.UUID {
				return d.UUID, nil
			}
		}
	}
	found := ""
	for _, c := range clients {
		if d.Name != "" && clientName(c) == d.Name {
			if found != "" {
				return "", fmt.Errorf("more than one device is named %q in Vibepollo", d.Name)
			}
			found = clientUUID(c)
		}
	}
	if found == "" {
		return "", fmt.Errorf("no device named %q in Vibepollo (rename it under Devices, or pair it automatically)", d.Name)
	}
	return found, nil
}

// mergeLayout replaces the placements of the placed devices, drops those
// of removed devices and every placement anchored to a placed or removed
// device that is not itself placed (an anchor of ours pointing back would
// make a cycle; one pointing at a removed device would dangle). Placements
// of other devices stay.
func mergeLayout(current map[string]any, placed map[string]map[string]any, removed map[string]bool) map[string]any {
	placements := map[string]any{}
	if existing, ok := current["placements"].(map[string]any); ok {
		for uuid, placement := range existing {
			if _, replaced := placed[uuid]; replaced || removed[uuid] {
				continue
			}
			if p, ok := placement.(map[string]any); ok && p["anchor_kind"] == "client" {
				if anchor, _ := p["anchor_id"].(string); placed[anchor] != nil || removed[anchor] {
					continue
				}
			}
			placements[uuid] = placement
		}
	}
	for uuid, placement := range placed {
		placements[uuid] = placement
	}
	return map[string]any{"version": 1, "placements": placements}
}

// handleLayout arranges the streams' displays in Vibepollo as the client's
// screens are arranged.
func (s *server) handleLayout(w http.ResponseWriter, r *http.Request, sess *session) {
	var body layoutRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Devices) == 0 || len(body.Devices) > 16 {
		apiError(w, http.StatusBadRequest, "invalid request")
		return
	}
	for _, p := range body.Placements {
		if p.Device < 0 || p.Device >= len(body.Devices) || p.Anchor < 0 || p.Anchor >= len(body.Devices) ||
			p.Device == p.Anchor || !layoutEdges[p.Edge] || !layoutAlignments[p.Alignment] {
			apiError(w, http.StatusBadRequest, "invalid placement")
			return
		}
	}

	clients, err := s.vibepollo.Clients()
	if err != nil {
		apiError(w, http.StatusBadGateway, err.Error())
		return
	}
	uuids := make([]string, len(body.Devices))
	resolve := func(index int) (string, error) {
		if uuids[index] != "" {
			return uuids[index], nil
		}
		uuid, err := resolveDevice(clients, body.Devices[index])
		if err != nil {
			return "", fmt.Errorf("stream %d: %w", index+1, err)
		}
		uuids[index] = uuid
		return uuid, nil
	}

	placed := map[string]map[string]any{}
	for _, p := range body.Placements {
		device, err := resolve(p.Device)
		if err == nil {
			var anchor string
			if anchor, err = resolve(p.Anchor); err == nil {
				placed[device] = map[string]any{
					"anchor_kind": "client", "anchor_id": anchor,
					"edge": p.Edge, "alignment": p.Alignment, "gap_px": 0,
				}
			}
		}
		if err != nil {
			apiError(w, http.StatusNotFound, err.Error())
			return
		}
	}

	current, err := s.vibepollo.DisplayLayout()
	if err != nil {
		apiError(w, http.StatusBadGateway, err.Error())
		return
	}
	if err := s.vibepollo.SetDisplayLayout(mergeLayout(current, placed, nil)); err != nil {
		log.Printf("layout: %v", err)
		s.event(eventError, "Anordnung fehlgeschlagen", "Arrangement failed", err.Error())
		apiError(w, http.StatusBadGateway, err.Error())
		return
	}
	log.Printf("display layout set for %d stream(s) by %s", len(placed)+1, sess.identity.Name)
	s.event(eventOK, fmt.Sprintf("Anordnung von %d Bildschirmen gesetzt", len(placed)+1),
		fmt.Sprintf("Arrangement of %d displays set", len(placed)+1), "")
	writeJSON(w, http.StatusOK, map[string]any{"uuids": uuids})
}
