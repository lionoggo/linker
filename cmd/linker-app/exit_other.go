//go:build !windows

package main

import "os"

// exitApp ends the process (see exit_windows.go).
func exitApp(code int) {
	guardian.Disarm()
	os.Exit(code)
}
