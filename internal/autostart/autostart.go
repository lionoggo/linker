// Package autostart opens the Linker app when the user logs in: a
// LaunchAgent on macOS, the Run registry key on Windows, an XDG autostart
// entry on Linux.
package autostart

import "errors"

// ErrUnsupported is returned where launch at login is not implemented.
var ErrUnsupported = errors.New("launch at login is not supported on this platform")

// Label identifies Linker's login item (the preview app sets its own).
var Label = "dev.linker.app"

// Enabled reports whether Linker opens at login.
func Enabled() (bool, error) { return enabled() }

// HiddenArg is the argument the login entry passes when Linker starts
// silently at login: the app starts in the tray (menu bar) without its
// window.
const HiddenArg = "--hidden"

// Set turns launch at login on or off for the app at exe (the app's
// executable; on macOS the bundle is opened, so the window and tray behave
// as when the user opens it). With hidden the entry passes HiddenArg.
func Set(on bool, exe string, hidden bool) error { return set(on, exe, hidden) }
