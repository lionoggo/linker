//go:build !darwin || !cgo

package main

// frontApp is the path of the app in front; only macOS tells it here.
func frontApp() string { return "" }
