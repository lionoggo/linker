//go:build !windows

package elevation

// Supported: only Windows uses the elevated-app enhanced mode.
func Supported() bool { return false }

// IsElevated is meaningless here.
func IsElevated() bool { return false }
