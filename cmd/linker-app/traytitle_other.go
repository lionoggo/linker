//go:build !darwin || !cgo

package main

// steadyTitle: only the macOS menu bar shows the speed as text whose font
// can be set (see traytitle_darwin.go).
func steadyTitle() bool { return true }
