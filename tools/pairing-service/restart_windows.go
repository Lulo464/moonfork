//go:build windows

package main

import (
	"log"
	"os"
	"os/exec"
	"syscall"
)

// restartAfterUpdate starts the scheduled task again a moment after this
// process has ended, then ends it.
func (s *server) restartAfterUpdate() {
	cmd := exec.Command("cmd.exe")
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CmdLine:       `cmd.exe /c "ping -n 4 127.0.0.1 >nul & schtasks /run /tn "Moonlight Pairing Service""`,
		CreationFlags: 0x00000008 | 0x00000200, // DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP
		HideWindow:    true,
	}
	if err := cmd.Start(); err != nil {
		log.Printf("restart: %v", err)
	}
	os.Exit(0)
}
