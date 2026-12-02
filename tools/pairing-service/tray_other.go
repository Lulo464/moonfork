//go:build !windows

package main

import "errors"

func runTray(string) error {
	return errors.New("the tray icon exists on Windows only")
}

func (s *server) ensureTrayTask() {}
