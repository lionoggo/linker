//go:build !darwin && !linux

package daemon

// diskFree is not known here (enhanced mode with a tailnet runs on macOS
// and Linux only).
func diskFree(string) (uint64, bool) { return 0, false }
