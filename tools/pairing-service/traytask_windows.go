//go:build windows

package main

import (
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

// ensureTrayTask registers the sign-in task that starts the tray icon for
// every user, when it is missing or points elsewhere, and starts it for the
// users signed in now. Installs that only ever updated themselves get the
// tray icon this way too.
func (s *server) ensureTrayTask() {
	if s.cfg.Tray != nil && !*s.cfg.Tray {
		return
	}
	self, err := os.Executable()
	if err != nil {
		return
	}
	dir := filepath.Dir(self)
	program := filepath.Join(dir, trayProgramName)
	if _, err := os.Stat(program); err != nil {
		return
	}
	task := trayTaskXML(program, dir, s.cfg.PublicURL)
	if current, err := hiddenCommand("schtasks.exe", "/query", "/tn", trayTaskName, "/xml").Output(); err == nil &&
		trayTaskMatches(utf8FromTaskXML(current), program, s.cfg.PublicURL) {
		return
	}
	file := filepath.Join(os.TempDir(), "moonlight-pairing-tray-task.xml")
	if err := os.WriteFile(file, utf16WithBOM(task), 0o600); err != nil {
		log.Printf("tray task: %v", err)
		return
	}
	defer os.Remove(file)
	if out, err := hiddenCommand("schtasks.exe", "/create", "/tn", trayTaskName, "/xml", file, "/f").CombinedOutput(); err != nil {
		log.Printf("tray task: %v: %s", err, strings.TrimSpace(string(out)))
		return
	}
	hiddenCommand("schtasks.exe", "/run", "/tn", trayTaskName).Run()
	log.Printf("tray icon task registered")
}

func hiddenCommand(name string, args ...string) *exec.Cmd {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd
}
