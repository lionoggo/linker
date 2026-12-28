//go:build !darwin || !cgo

package main

import "github.com/chenhg5/linker/internal/appshell"

// smDaemon is SMAppService's Linker Helper: macOS (with cgo) only.
type smDaemon struct{}

func (smDaemon) Status() string  { return appshell.HelperUnavailable }
func (smDaemon) Register() error { return nil }
func (smDaemon) OpenSettings()   {}

func bundledHelper(string) *smDaemon { return nil }
