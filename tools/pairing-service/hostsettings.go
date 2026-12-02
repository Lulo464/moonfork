package main

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
)

// Vibepollo's defaults for keys its configuration file leaves out.
var hostSettingDefaults = map[string]string{
	"virtual_display_layout":      "exclusive",
	"remote_monitor_mute_audio":   "false",
	"virtual_display_max_clients": "4",
}

// The settings multi-screen streaming needs: only stream 1 should play sound
// and every stream needs its own virtual display. A value starting with ">="
// is a minimum. The layout is set per device at check-in unless
// physical_displays is "keep"; then the host-wide layout must extend.
func defaultHostSettings(physicalDisplays string) map[string]string {
	wanted := map[string]string{
		"remote_monitor_mute_audio":   "true",
		"virtual_display_max_clients": ">=2",
	}
	if physicalDisplays == "keep" {
		wanted["virtual_display_layout"] = "extended"
	}
	return wanted
}

type hostSetting struct {
	Key     string
	Want    string
	Current string
	OK      bool
	// The value "Fix" writes.
	Fix string
}

func settingMatches(want, current string) (bool, string) {
	if minimum, ok := strings.CutPrefix(want, ">="); ok {
		m, err1 := strconv.Atoi(strings.TrimSpace(minimum))
		c, err2 := strconv.Atoi(strings.TrimSpace(current))
		if err1 != nil {
			return false, ""
		}
		return err2 == nil && c >= m, strconv.Itoa(m)
	}
	if want == "true" || want == "false" {
		c := strings.ToLower(strings.TrimSpace(current))
		truthy := c == "true" || c == "enabled" || c == "1" || c == "on" || c == "yes"
		return truthy == (want == "true"), want
	}
	return strings.TrimSpace(current) == want, want
}

// hostSettings compares Vibepollo's configuration with the wanted settings.
func (s *server) hostSettings() ([]hostSetting, error) {
	wanted := s.cfg.HostSettings
	if wanted == nil {
		wanted = defaultHostSettings(s.cfg.PhysicalDisplays)
	}
	if len(wanted) == 0 {
		return nil, nil
	}
	config, err := s.vibepollo.Config()
	if err != nil {
		return nil, err
	}
	var list []hostSetting
	for key, want := range wanted {
		current, ok := config[key]
		if !ok {
			current = hostSettingDefaults[key]
		}
		match, fix := settingMatches(want, current)
		list = append(list, hostSetting{Key: key, Want: want, Current: current, OK: match, Fix: fix})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Key < list[j].Key })
	return list, nil
}

// fixHostSettings writes the settings that differ.
func (s *server) fixHostSettings() (restartRequired bool, changed []string, err error) {
	list, err := s.hostSettings()
	if err != nil {
		return false, nil, err
	}
	patch := map[string]any{}
	for _, setting := range list {
		if !setting.OK && setting.Fix != "" {
			patch[setting.Key] = setting.Fix
			changed = append(changed, setting.Key+" = "+setting.Fix)
		}
	}
	if len(patch) == 0 {
		return false, nil, nil
	}
	restartRequired, err = s.vibepollo.PatchConfig(patch)
	return restartRequired, changed, err
}

// Config is Vibepollo's configuration file as key/value strings.
func (v *Vibepollo) Config() (map[string]string, error) {
	var raw map[string]any
	if err := v.call(http.MethodGet, "/api/config", nil, &raw); err != nil {
		return nil, err
	}
	config := map[string]string{}
	for key, value := range raw {
		switch value.(type) {
		case string:
			config[key] = value.(string)
		case bool, float64:
			config[key] = fmt.Sprint(value)
		}
	}
	return config, nil
}

// PatchConfig changes some settings and keeps the rest.
func (v *Vibepollo) PatchConfig(patch map[string]any) (bool, error) {
	var answer struct {
		RestartRequired bool `json:"restartRequired"`
	}
	err := v.call(http.MethodPatch, "/api/config", patch, &answer)
	return answer.RestartRequired, err
}
