package main

import (
	"bytes"
	"encoding/binary"
	"errors"
	"log"
	"os"
	"path/filepath"
	"runtime"
)

// The tray icon runs as pairing-tray.exe next to the service: the same
// program, marked as a Windows GUI program so no console window opens when
// it starts at sign-in. The service writes it at every start, so it always
// matches the service's version, also after an update.
const trayProgramName = "pairing-tray.exe"

// guiSubsystemCopy is a Windows program with its subsystem set to GUI.
func guiSubsystemCopy(exe []byte) ([]byte, error) {
	if len(exe) < 0x40 || exe[0] != 'M' || exe[1] != 'Z' {
		return nil, errors.New("not a Windows program")
	}
	pe := int(binary.LittleEndian.Uint32(exe[0x3c:]))
	// PE signature, file header (20 bytes), then the optional header; its
	// Subsystem field is at offset 68 for PE32 and PE32+ alike.
	subsystem := pe + 4 + 20 + 68
	if pe < 0x40 || subsystem+2 > len(exe) || !bytes.Equal(exe[pe:pe+4], []byte("PE\x00\x00")) {
		return nil, errors.New("not a Windows program")
	}
	out := bytes.Clone(exe)
	binary.LittleEndian.PutUint16(out[subsystem:], 2) // IMAGE_SUBSYSTEM_WINDOWS_GUI
	return out, nil
}

// ensureTrayProgram writes pairing-tray.exe when it is missing or older than
// this program.
func ensureTrayProgram() {
	if runtime.GOOS != "windows" {
		return
	}
	self, err := os.Executable()
	if err != nil {
		return
	}
	if err := writeTrayProgram(self, filepath.Join(filepath.Dir(self), trayProgramName)); err != nil {
		log.Printf("tray program: %v", err)
	}
}

func writeTrayProgram(self, tray string) error {
	exe, err := os.ReadFile(self)
	if err != nil {
		return err
	}
	gui, err := guiSubsystemCopy(exe)
	if err != nil {
		return err
	}
	os.Remove(tray + ".old") // left by the last update, unless still running
	if current, err := os.ReadFile(tray); err == nil && bytes.Equal(current, gui) {
		return nil
	}
	if _, err := os.Stat(tray); os.IsNotExist(err) {
		return os.WriteFile(tray, gui, 0o755)
	}
	// A running tray icon keeps its program open; renaming it is allowed.
	return replaceExecutableAt(tray, gui)
}
