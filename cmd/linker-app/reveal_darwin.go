package main

import "os/exec"

// revealFile selects path in a Finder window.
func revealFile(path string) error { return exec.Command("open", "-R", path).Start() }
