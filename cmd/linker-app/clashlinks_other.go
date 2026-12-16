//go:build !windows && !linux && !(darwin && cgo)

package main

import "errors"

// clashSystem: this build cannot change the clash:// handler.
type clashSystem struct{}

func (clashSystem) Supported() bool          { return false }
func (clashSystem) ID() string               { return "" }
func (clashSystem) Current() (string, error) { return "", nil }
func (clashSystem) Snapshot() (string, error) {
	return "", nil
}
func (clashSystem) TakeOver() error {
	return errors.New("this build cannot open clash:// links")
}
func (clashSystem) Restore(string) error { return nil }
