package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const (
	defaultUpdateRepo   = "Lulo464/moonfork"
	updateCheckInterval = 6 * time.Hour
	maxPackageSize      = 100 << 20
)

// releaseInfo is a newer release of the service.
type releaseInfo struct {
	Version  string
	URL      string // the release page
	AssetURL string
	Digest   string
}

var releaseVersionPattern = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)$`)

func parseReleaseVersion(v string) ([3]int, bool) {
	var parts [3]int
	m := releaseVersionPattern.FindStringSubmatch(strings.TrimSpace(v))
	if m == nil {
		return parts, false
	}
	for i := range parts {
		parts[i], _ = strconv.Atoi(m[i+1])
	}
	return parts, true
}

func newerVersion(candidate, current string) bool {
	c, ok1 := parseReleaseVersion(candidate)
	v, ok2 := parseReleaseVersion(current)
	if !ok1 || !ok2 {
		return false
	}
	for i := range c {
		if c[i] != v[i] {
			return c[i] > v[i]
		}
	}
	return false
}

func (s *server) updateRepo() string {
	if s.cfg.UpdateRepo == nil {
		return defaultUpdateRepo
	}
	return strings.TrimSpace(*s.cfg.UpdateRepo)
}

// updatesPossible: only a released Windows build can replace itself.
func (s *server) updatesPossible() bool {
	_, released := parseReleaseVersion(version)
	return s.updateRepo() != "" && released && runtime.GOOS == "windows"
}

func (s *server) watchUpdates() {
	if s.updateRepo() == "" {
		return
	}
	for {
		if err := s.checkUpdate(); err != nil {
			log.Printf("update check: %v", err)
		} else if release := s.availableUpdate(); release != nil && s.autoUpdate() {
			s.autoInstall(release)
		}
		time.Sleep(updateCheckInterval)
	}
}

// pickRelease finds the service package of a GitHub release newer than the
// running version.
func pickRelease(body []byte, current string) (*releaseInfo, error) {
	var release struct {
		TagName    string `json:"tag_name"`
		HTMLURL    string `json:"html_url"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
		Assets     []struct {
			Name   string `json:"name"`
			State  string `json:"state"`
			URL    string `json:"browser_download_url"`
			Digest string `json:"digest"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(body, &release); err != nil {
		return nil, err
	}
	if release.Draft || release.Prerelease || !newerVersion(release.TagName, current) {
		return nil, nil
	}
	v := strings.TrimPrefix(release.TagName, "v")
	want := "MoonlightPairingService-" + v + ".zip"
	for _, asset := range release.Assets {
		if asset.Name != want || asset.State != "uploaded" {
			continue
		}
		// Without a digest the download cannot be checked.
		if !strings.HasPrefix(asset.URL, "https://github.com/") || !strings.HasPrefix(asset.Digest, "sha256:") {
			return nil, nil
		}
		return &releaseInfo{Version: v, URL: release.HTMLURL, AssetURL: asset.URL, Digest: asset.Digest}, nil
	}
	return nil, nil
}

func (s *server) checkUpdate() error {
	req, err := http.NewRequest(http.MethodGet, "https://api.github.com/repos/"+s.updateRepo()+"/releases/latest", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "moonlight-pairing-service")
	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil // no release yet
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("GitHub: HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	release, err := pickRelease(body, version)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.update = release
	s.mu.Unlock()
	return nil
}

func (s *server) availableUpdate() *releaseInfo {
	if !s.updatesPossible() {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.update
}

func digestOK(data []byte, digest string) bool {
	want, ok := strings.CutPrefix(digest, "sha256:")
	sum := sha256.Sum256(data)
	return ok && strings.EqualFold(hex.EncodeToString(sum[:]), want)
}

// exeFromPackage takes pairing-service.exe out of the release ZIP.
func exeFromPackage(data []byte) ([]byte, error) {
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	for _, file := range archive.File {
		if file.Name != "pairing-service.exe" {
			continue
		}
		if file.UncompressedSize64 > maxPackageSize {
			return nil, errors.New("pairing-service.exe in the package is too large")
		}
		r, err := file.Open()
		if err != nil {
			return nil, err
		}
		defer r.Close()
		return io.ReadAll(io.LimitReader(r, maxPackageSize))
	}
	return nil, errors.New("the package holds no pairing-service.exe")
}

// installUpdate downloads the release, checks its digest and puts the new
// program in place of the running one (renaming a running exe is allowed on
// Windows); restartAfterUpdate then starts it.
func (s *server) installUpdate(release *releaseInfo) error {
	client := &http.Client{Timeout: 5 * time.Minute}
	resp, err := client.Get(release.AssetURL)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download: HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxPackageSize+1))
	if err != nil {
		return err
	}
	if len(data) > maxPackageSize {
		return errors.New("the package is too large")
	}
	if !digestOK(data, release.Digest) {
		return errors.New("the download does not match the checksum GitHub lists for it")
	}
	exe, err := exeFromPackage(data)
	if err != nil {
		return err
	}
	return replaceExecutable(exe)
}

func replaceExecutable(exe []byte) error {
	current, err := os.Executable()
	if err != nil {
		return err
	}
	current, _ = filepath.EvalSymlinks(current)
	return replaceExecutableAt(current, exe)
}

// replaceExecutableAt puts exe at current and keeps the old one as .old.
func replaceExecutableAt(current string, exe []byte) error {
	next := current + ".new"
	old := current + ".old"
	if err := os.WriteFile(next, exe, 0o755); err != nil {
		return err
	}
	os.Remove(old)
	if err := os.Rename(current, old); err != nil {
		os.Remove(next)
		return err
	}
	if err := os.Rename(next, current); err != nil {
		os.Rename(old, current)
		return err
	}
	return nil
}

// cleanupUpdate removes what the last update left behind.
func (s *server) cleanupUpdate() {
	if current, err := os.Executable(); err == nil {
		os.Remove(current + ".old")
	}
}

func (s *server) autoUpdate() bool {
	return s.cfg.AutoUpdate == nil || *s.cfg.AutoUpdate
}

// autoInstall installs a release without anyone asking and restarts the
// service. Streams are not affected: they do not pass through the service.
func (s *server) autoInstall(release *releaseInfo) {
	// Each version is tried once on its own: a release that fails or does
	// not start would otherwise be installed again after every restart.
	if tried, err := os.ReadFile(s.autoUpdateMarker()); err == nil && strings.TrimSpace(string(tried)) == release.Version {
		return
	}
	s.installNow(release)
}

func (s *server) autoUpdateMarker() string { return s.cfg.StateFile + ".auto-update" }

// installNow installs a release and restarts; it notes the version as tried.
func (s *server) installNow(release *releaseInfo) {
	if err := os.WriteFile(s.autoUpdateMarker(), []byte(release.Version), 0o600); err != nil {
		log.Printf("automatic update: %v", err)
		return
	}
	if err := s.installUpdate(release); err != nil {
		s.event(eventError, "Automatisches Update fehlgeschlagen", "Automatic update failed", err.Error())
		return
	}
	s.event(eventOK, "Automatisches Update auf "+release.Version+" – Neustart",
		"Updated automatically to "+release.Version+" – restarting", "")
	time.Sleep(500 * time.Millisecond)
	s.restartAfterUpdate()
}

// handleTrayUpdateCheck checks for a newer release now, for the tray icon's
// "Check for updates". With auto_update on, a release found is installed (the
// user asked, so even one tried before). Only a check and a verified release
// from update_repo can result, so it needs no sign-in; the custom header keeps
// web pages from sending it, and checks are at most one per 30 seconds.
func (s *server) handleTrayUpdateCheck(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("X-Moonfork-Tray") != "1" {
		apiError(w, http.StatusForbidden, "not allowed")
		return
	}
	answer := map[string]any{"current": version, "possible": s.updatesPossible()}
	if !s.updatesPossible() {
		writeJSON(w, http.StatusOK, answer)
		return
	}
	s.mu.Lock()
	recent := time.Since(s.lastTrayCheck) < 30*time.Second
	if !recent {
		s.lastTrayCheck = time.Now()
	}
	s.mu.Unlock()
	if !recent {
		if err := s.checkUpdate(); err != nil {
			apiError(w, http.StatusBadGateway, err.Error())
			return
		}
	}
	release := s.availableUpdate()
	answer["update"] = ""
	answer["installing"] = false
	if release != nil {
		answer["update"] = release.Version
		if s.autoUpdate() {
			answer["installing"] = true
			go s.installNow(release)
		}
	}
	writeJSON(w, http.StatusOK, answer)
}
