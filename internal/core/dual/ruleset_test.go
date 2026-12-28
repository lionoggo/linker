package dual

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/chenhg5/linker/internal/core"
)

type updatingFake struct {
	fake
	tags []string
}

func (f *updatingFake) UpdateRuleSet(_ context.Context, tag, _ string, _ int64, _ io.Reader) error {
	f.tags = append(f.tags, tag)
	return nil
}

// ownFilesFake is the elevated core on Windows: it reads the files itself.
type ownFilesFake struct{ fake }

func (*ownFilesFake) PrivateRuleSets() bool { return false }

func TestPrivateRuleSets(t *testing.T) {
	d := New(&fake{}, &fake{})
	if d.PrivateRuleSets() {
		t.Error("normal mode: the core watches the files")
	}
	if err := d.UseRemote(true); err != nil || !d.PrivateRuleSets() {
		t.Errorf("in the Helper: private copies (%v)", err)
	}
	d = New(&fake{}, &ownFilesFake{})
	if err := d.UseRemote(true); err != nil || d.PrivateRuleSets() {
		t.Errorf("elevated core: no private copies (%v)", err)
	}
}

func TestUpdateRuleSetGoesToTheCoreInUse(t *testing.T) {
	r := &updatingFake{}
	d := New(&fake{}, r)
	if err := d.UpdateRuleSet(t.Context(), "a", "binary", 0, nil); !errors.Is(err, core.ErrRuleSetUpdateUnsupported) {
		t.Errorf("normal mode: %v", err)
	}
	if err := d.UseRemote(true); err != nil {
		t.Fatal(err)
	}
	if err := d.UpdateRuleSet(t.Context(), "b", "binary", 0, nil); err != nil || len(r.tags) != 1 || r.tags[0] != "b" {
		t.Errorf("in the Helper: %v, updated %q", err, r.tags)
	}
}
