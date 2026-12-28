package autostart

import (
	"errors"

	"golang.org/x/sys/windows/registry"
)

// runKey is the user's Run key; tests point it at a key of their own.
var runKey = `Software\Microsoft\Windows\CurrentVersion\Run`

// A user's Run key can be missing (a new profile, a clean CI runner):
// there is no login item then, and turning one on creates the key.

func enabled() (bool, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer k.Close()
	_, _, err = k.GetStringValue(Label)
	if errors.Is(err, registry.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func set(on bool, exe string, hidden bool) error {
	if !on {
		k, err := registry.OpenKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE|registry.SET_VALUE)
		if errors.Is(err, registry.ErrNotExist) {
			return nil // no Run key: nothing to remove
		}
		if err != nil {
			return err
		}
		defer k.Close()
		if err := k.DeleteValue(Label); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return err
		}
		return nil
	}
	k, _, err := registry.CreateKey(registry.CURRENT_USER, runKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	cmd := `"` + exe + `"`
	if hidden {
		cmd += " " + HiddenArg
	}
	if cur, _, err := k.GetStringValue(Label); err == nil && cur == cmd {
		return nil // already so
	}
	return k.SetStringValue(Label, cmd)
}
