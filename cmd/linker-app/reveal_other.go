//go:build !darwin && !windows

package main

import (
	"os/exec"
	"path/filepath"
)

// revealFile opens the folder that holds path.
func revealFile(path string) error { return exec.Command("xdg-open", filepath.Dir(path)).Start() }
