package helper

import (
	"errors"
	"slices"
	"testing"
	"time"
)

// fakeLaunchd answers launchctl for register: a job that takes a while to
// unload, and bootstraps that fail first.
type fakeLaunchd struct {
	loaded, unloading int // prints the job still answers after bootout
	bootstrapFails    int
	calls             []string
}

func (f *fakeLaunchd) ctl(args ...string) ([]byte, error) {
	switch args[0] {
	case "print":
		if f.loaded == 0 {
			return nil, errors.New("not found")
		}
		if f.unloading > 0 {
			f.unloading--
			if f.unloading == 0 {
				f.loaded = 0
			}
		}
		return nil, nil
	case "bootout":
		f.unloading = 3
	case "bootstrap":
		if f.loaded != 0 {
			return nil, errors.New("5: Input/output error")
		}
		if f.bootstrapFails > 0 {
			f.bootstrapFails--
			f.calls = append(f.calls, "bootstrap failed")
			return nil, errors.New("5: Input/output error")
		}
		f.loaded = 1
	}
	f.calls = append(f.calls, args[0])
	return nil, nil
}

func TestRegisterLoadsTheServiceAgain(t *testing.T) {
	for name, c := range map[string]struct {
		f    *fakeLaunchd
		want []string
	}{
		"first install": {&fakeLaunchd{}, []string{"bootstrap"}},
		// Never kickstart: it keeps the old binary's code signature.
		"upgrade":      {&fakeLaunchd{loaded: 1}, []string{"bootout", "bootstrap"}},
		"slow launchd": {&fakeLaunchd{loaded: 1, bootstrapFails: 2}, []string{"bootout", "bootstrap failed", "bootstrap failed", "bootstrap"}},
	} {
		if err := register("system/x", "x.plist", c.f.ctl, func(time.Duration) {}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if !slices.Equal(c.f.calls, c.want) {
			t.Errorf("%s: launchctl %v, want %v", name, c.f.calls, c.want)
		}
	}
	f := &fakeLaunchd{bootstrapFails: 100}
	if err := register("system/x", "x.plist", f.ctl, func(time.Duration) {}); err == nil {
		t.Error("a bootstrap that keeps failing is not reported")
	}
}
