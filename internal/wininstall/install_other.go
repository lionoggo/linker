//go:build !windows

package wininstall

// EnsureInstalled does nothing outside Windows: the fixed install
// location, shortcut and uninstall entry are Windows' (#294).
func EnsureInstalled(exe, home string) (to string, older bool, err error) { return "", false, nil }

// Uninstall does nothing outside Windows.
func Uninstall(exe, home string) error { return nil }
