//go:build !windows

package remote

func serviceAbsent(error) bool { return false }
