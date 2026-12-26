//go:build !windows

package main

// dispatchGuard: only Windows runs the guardian in this executable.
func dispatchGuard([]string) bool { return false }
