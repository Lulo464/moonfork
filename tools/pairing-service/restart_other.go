//go:build !windows

package main

import "os"

// restartAfterUpdate ends the process; the service manager starts it again.
func (s *server) restartAfterUpdate() {
	os.Exit(0)
}
