package daemon

import (
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/profile"
)

// Changed says whether there was anything to do, so an agent that
// repeats a command can tell a no-op from a change.
func TestChangedSaysWhetherAnythingChanged(t *testing.T) {
	s := newGroupService(t)
	check := func(what string, ch api.Change, err error, want bool) {
		t.Helper()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if ch.Changed != want {
			t.Fatalf("%s: changed = %v, want %v (%s)", what, ch.Changed, want, ch.Summary)
		}
	}
	ch, err := s.SetMode(api.ModeRequest{Mode: profile.ModeGlobal, DryRun: true})
	check("dry run of a new mode", ch, err, true)
	ch, err = s.SetMode(api.ModeRequest{Mode: profile.ModeGlobal})
	check("new mode", ch, err, true)
	rev := ch.Revision
	ch, err = s.SetMode(api.ModeRequest{Mode: profile.ModeGlobal})
	check("same mode again", ch, err, false)
	if ch.Revision != rev || !ch.Applied {
		t.Fatalf("same mode: %+v", ch)
	}
	ch, err = s.SetMode(api.ModeRequest{Mode: profile.ModeGlobal, DryRun: true})
	check("dry run of the same mode", ch, err, false)

	ch, err = s.AddRule(api.RuleAdd{Rule: "DOMAIN,a.example,DIRECT"})
	check("new rule", ch, err, true)
	ch, err = s.AddRule(api.RuleAdd{Rule: "DOMAIN,a.example,DIRECT"})
	check("the same rule again", ch, err, false)

	ch, err = s.SetNickname(api.Nickname{Name: "hk", Nickname: "Hong Kong"})
	check("new nickname", ch, err, true)
	ch, err = s.SetNickname(api.Nickname{Name: "hk", Nickname: "Hong Kong"})
	check("same nickname", ch, err, false)

	ch, err = s.PatchSettings(api.SettingsPatch{})
	check("no settings", ch, err, false)

	ch, err = s.Select(api.SelectRequest{Group: "Proxy", Member: "jp"})
	check("new member", ch, err, true)
	ch, err = s.Select(api.SelectRequest{Group: "Proxy", Member: "jp"})
	check("same member", ch, err, false)
}
