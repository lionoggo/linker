//go:build !darwin && !windows

package main

import "github.com/chenhg5/linker/internal/autostart"

// crashRelaunch starts Linker into the tray (autostart.HiddenArg, when
// Settings allow a silent start), as a login does.
func crashRelaunch(exe string) []string { return []string{exe, autostart.HiddenArg} }
