//go:build windows

package elevation

import "golang.org/x/sys/windows"

// Supported: Windows enhanced mode runs the app elevated, without a Helper.
func Supported() bool { return true }

// IsElevated reports whether this process's token is elevated (UAC).
func IsElevated() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}
