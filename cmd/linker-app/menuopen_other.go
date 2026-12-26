//go:build !darwin || !cgo

package main

// menuOpen is only asked on macOS (tray.retire).
func menuOpen() bool { return false }
