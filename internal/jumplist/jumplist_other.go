//go:build !windows

package jumplist

// Set does nothing: only Windows has jump lists.
func Set(appID, exe string, tasks []Task) error { return nil }

// Clear does nothing: only Windows has jump lists.
func Clear(appID string) error { return nil }
