//go:build !darwin && !windows && !linux

package autostart

func enabled() (bool, error)       { return false, nil }
func set(bool, string, bool) error { return ErrUnsupported }
