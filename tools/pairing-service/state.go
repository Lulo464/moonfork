package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// How long a device token lets an installation check in without a browser
// sign-in.
const deviceTokenLifetime = 90 * 24 * time.Hour

// Installation is one Moonlight installation (one client computer) and the
// Vibepollo devices its streams pair as.
type Installation struct {
	ID       string    `json:"id"`
	Label    string    `json:"label"`
	Subject  string    `json:"subject"`
	UUIDs    []string  `json:"uuids"`
	LastSeen time.Time `json:"last_seen"`
}

type deviceToken struct {
	Hash         string    `json:"hash"`
	Installation string    `json:"installation"`
	Subject      string    `json:"subject"`
	Name         string    `json:"name"`
	Expires      time.Time `json:"expires"`
}

// State is what the service keeps across restarts.
type State struct {
	mu   sync.Mutex
	path string

	Installations map[string]*Installation `json:"installations"`
	Tokens        []deviceToken            `json:"tokens"`
	// The installation that checked in last; only its devices are enabled.
	Active string `json:"active"`
}

func loadState(path string) (*State, error) {
	st := &State{path: path, Installations: map[string]*Installation{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(data, st); err != nil {
		return nil, err
	}
	if st.Installations == nil {
		st.Installations = map[string]*Installation{}
	}
	return st, nil
}

// save writes the state atomically. Callers hold mu.
func (st *State) save() error {
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	if dir := filepath.Dir(st.path); dir != "" {
		os.MkdirAll(dir, 0o700)
	}
	tmp := st.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, st.path)
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// IssueDeviceToken replaces the installation's device token with a new one.
func (st *State) IssueDeviceToken(installation, label string, id *Identity) (string, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	token := randomToken(32)
	kept := st.Tokens[:0]
	for _, t := range st.Tokens {
		if t.Installation != installation && time.Now().Before(t.Expires) {
			kept = append(kept, t)
		}
	}
	st.Tokens = append(kept, deviceToken{
		Hash: hashToken(token), Installation: installation, Subject: id.Subject, Name: id.Name,
		Expires: time.Now().Add(deviceTokenLifetime),
	})
	inst := st.installation(installation)
	inst.Subject = id.Subject
	if label != "" {
		inst.Label = label
	}
	return token, st.save()
}

// DeviceSession resolves a device token, or nil.
func (st *State) DeviceSession(token string) *session {
	hash := hashToken(token)
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, t := range st.Tokens {
		if t.Hash == hash && time.Now().Before(t.Expires) {
			return &session{
				identity:     &Identity{Subject: t.Subject, Name: t.Name},
				expires:      t.Expires,
				installation: t.Installation,
			}
		}
	}
	return nil
}

// Revoke drops the device tokens of the installations with this ID or label.
func (st *State) Revoke(idOrLabel string) (int, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	targets := map[string]bool{}
	for id, inst := range st.Installations {
		if id == idOrLabel || inst.Label == idOrLabel {
			targets[id] = true
		}
	}
	kept := st.Tokens[:0]
	removed := 0
	for _, t := range st.Tokens {
		if targets[t.Installation] || t.Installation == idOrLabel {
			removed++
			continue
		}
		kept = append(kept, t)
	}
	st.Tokens = kept
	return removed, st.save()
}

// installation returns the record for id, creating it. Callers hold mu.
func (st *State) installation(id string) *Installation {
	inst := st.Installations[id]
	if inst == nil {
		inst = &Installation{ID: id}
		st.Installations[id] = inst
	}
	return inst
}

// AddDevice records that uuid is one of the installation's streams.
func (st *State) AddDevice(installation, uuid string) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.claim(installation, []string{uuid}, false)
	return st.save()
}

// claim gives uuids to the installation and takes them from all others. With
// replace, the installation's list becomes exactly uuids. Callers hold mu.
func (st *State) claim(installation string, uuids []string, replace bool) {
	mine := map[string]bool{}
	for _, u := range uuids {
		if u != "" {
			mine[u] = true
		}
	}
	for id, inst := range st.Installations {
		if id == installation {
			continue
		}
		kept := inst.UUIDs[:0]
		for _, u := range inst.UUIDs {
			if !mine[u] {
				kept = append(kept, u)
			}
		}
		inst.UUIDs = kept
	}
	inst := st.installation(installation)
	if !replace {
		for _, u := range inst.UUIDs {
			mine[u] = true
		}
	}
	inst.UUIDs = inst.UUIDs[:0]
	for u := range mine {
		inst.UUIDs = append(inst.UUIDs, u)
	}
	sort.Strings(inst.UUIDs)
}

// List returns the installations, the active one first.
func (st *State) List() (list []Installation, active string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, inst := range st.Installations {
		list = append(list, *inst)
	}
	sort.Slice(list, func(i, j int) bool {
		if (list[i].ID == st.Active) != (list[j].ID == st.Active) {
			return list[i].ID == st.Active
		}
		return list[i].LastSeen.After(list[j].LastSeen)
	})
	return list, st.Active
}
