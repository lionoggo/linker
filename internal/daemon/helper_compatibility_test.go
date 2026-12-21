package daemon

import (
	"context"
	"errors"
	"testing"

	"github.com/chenhg5/linker/internal/version"
)

type compatibleHelperCore struct {
	helperCore
	compatible bool
	err        error
}

func (c compatibleHelperCore) HelperCompatible(context.Context) (bool, error) {
	return c.compatible, c.err
}

func (compatibleHelperCore) HelperVersion() string { return "another-application-build" }

func TestHelperStatePrefersCompatibilityOverApplicationVersion(t *testing.T) {
	for _, tc := range []struct {
		name       string
		compatible bool
		err        error
		want       string
	}{
		{"compatible different build", true, nil, "ready"},
		{"incompatible contract", false, nil, "outdated"},
		{"unreachable", false, errors.New("unreachable"), "missing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			on := true
			c := compatibleHelperCore{helperCore: helperCore{fakeCore: fakeCore{on: &on}, ready: true}, compatible: tc.compatible, err: tc.err}
			s, err := New(Config{Home: t.TempDir(), Core: c, SystemProxy: nopProxy{}})
			if err != nil {
				t.Fatal(err)
			}
			if got := s.helperState(); got != tc.want {
				t.Fatalf("helper=%s, want %s", got, tc.want)
			}
			if !on {
				t.Fatal("compatibility probe stopped the running core")
			}
		})
	}
}

type releaseHelperCore struct {
	helperCore
	release string
}

func (c releaseHelperCore) HelperCompatibility(context.Context) (bool, string, error) {
	return true, c.release, nil
}

// A compatible Helper of another release stays ready, and is offered as an
// update; one that cannot say its release is not.
func TestHelperStatusOffersUpdateForAnotherRelease(t *testing.T) {
	for release, want := range map[string]bool{"another-build": true, version.Version: false, "": false} {
		on := true
		c := releaseHelperCore{helperCore: helperCore{fakeCore: fakeCore{on: &on}, ready: true}, release: release}
		s, err := New(Config{Home: t.TempDir(), Core: c, SystemProxy: nopProxy{}})
		if err != nil {
			t.Fatal(err)
		}
		if state, update := s.helperStatus(); state != "ready" || update != want {
			t.Fatalf("release %q: %s, update %t", release, state, update)
		}
	}
}
