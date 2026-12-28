//go:build !darwin || !cgo

package main

// watchMenu is macOS only: elsewhere the menu is rebuilt as it changes.
func watchMenu(func()) bool { return false }
