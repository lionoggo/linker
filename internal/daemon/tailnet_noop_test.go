package daemon

import (
	"bytes"
	"os"
	"testing"

	"github.com/chenhg5/linker/internal/api"
)

func TestUnchangedTailnetSettingsDoNotSaveOrRestart(t *testing.T) {
	s, f := tailnetService(t, tailnetProfile)
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(s.profilePath())
	if err != nil {
		t.Fatal(err)
	}
	rev, starts := s.rev, f.starts
	info, err := os.Stat(s.profilePath())
	if err != nil {
		t.Fatal(err)
	}
	for _, dry := range []bool{true, false} {
		ch, err := s.SetTailscale(api.TailscaleSet{Config: cloneTailscale(s.prof.Tailscale), ProfileRevision: rev, DryRun: dry})
		if err != nil || ch.Changed || ch.DryRun != dry || ch.Applied == dry || ch.Revision != rev {
			t.Fatalf("unchanged settings: %+v, %v", ch, err)
		}
	}
	after, _ := os.ReadFile(s.profilePath())
	newInfo, _ := os.Stat(s.profilePath())
	if !bytes.Equal(before, after) || !info.ModTime().Equal(newInfo.ModTime()) || f.starts != starts || s.rev != rev {
		t.Fatal("unchanged settings saved or restarted the core")
	}
}
