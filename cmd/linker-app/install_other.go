//go:build !windows

package main

// ensureInstalled: the fixed install location, Start menu shortcut and
// uninstall entry are Windows' (#294).
func ensureInstalled(exe, home string, preview bool) (string, bool, error) { return "", false, nil }

// noticeOlderCopy is only used on Windows.
func noticeOlderCopy(home, exe string) {}

// startInstalled is only used on Windows.
func startInstalled(exe string) error { return nil }

// dispatchFinishUpdate is only used on Windows.
func dispatchFinishUpdate(args []string) (bool, error) { return false, nil }

// dispatchUninstall is only used on Windows.
func dispatchUninstall(args []string) (bool, error) { return false, nil }
