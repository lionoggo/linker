//go:build !darwin

package helper

import (
	"context"
	"errors"
)

var errManagedDarwin = errors.New("the managed Linker Helper (SMAppService) is for macOS")

// ManagedOwner is macOS only.
func ManagedOwner(context.Context, string) (int, error) { return -1, errManagedDarwin }

// MigrateLegacy is macOS only.
func MigrateLegacy(string) error { return errManagedDarwin }

// SetOwner is macOS only.
func SetOwner(string, int) error { return errManagedDarwin }
