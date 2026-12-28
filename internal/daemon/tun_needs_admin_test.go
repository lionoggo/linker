package daemon

import (
	"testing"

	"github.com/chenhg5/linker/internal/profile"
)

func TestTUNNeedsAdmin(t *testing.T) {
	for _, c := range []struct {
		name                string
		tun, supported, adm bool
		want                bool
	}{
		{"windows not elevated", true, true, false, true},
		{"windows elevated", true, true, true, false},
		{"windows tun off", false, true, false, false},
		{"macOS or linux", true, false, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := &profile.Profile{TUN: c.tun}
			if got := tunNeedsAdminFor(p, c.supported, c.adm); got != c.want {
				t.Fatalf("got %v, want %v", got, c.want)
			}
			if p.TUN != c.tun {
				t.Fatal("the saved profile was changed")
			}
		})
	}
}
