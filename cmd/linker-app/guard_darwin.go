package main

import (
	"path/filepath"
	"strings"

	"github.com/chenhg5/linker/internal/autostart"
)

// crashRelaunch opens the bundle through Launch Services, as a login
// does, into the menu bar (autostart.HiddenArg, when Settings allow a
// silent start). Outside a bundle (a dev build) it runs the binary.
func crashRelaunch(exe string) []string {
	bundle := filepath.Clean(filepath.Join(filepath.Dir(exe), "..", ".."))
	if !strings.HasSuffix(bundle, ".app") {
		return []string{exe, autostart.HiddenArg}
	}
	return []string{"/usr/bin/open", "-a", bundle, "--args", autostart.HiddenArg}
}
