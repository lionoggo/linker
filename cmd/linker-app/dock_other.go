//go:build !darwin || !cgo

package main

// The Dock is macOS's: elsewhere there is nothing to hide.
func setDockIcon(bool) {}

func activateApp() {}
