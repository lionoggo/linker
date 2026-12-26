package main

import "os/exec"

// revealFile selects path in an Explorer window.
func revealFile(path string) error { return exec.Command("explorer", "/select,"+path).Start() }
