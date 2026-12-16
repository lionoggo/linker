package dual

import (
	"context"
	"errors"
	"testing"

	"github.com/chenhg5/linker/internal/core"
)

type tailnetFake struct {
	fake
	state string
}

func (f *tailnetFake) TailnetStatus(context.Context) (core.TailnetStatus, error) {
	return core.TailnetStatus{State: f.state}, nil
}
func (f *tailnetFake) TailnetSetExitNode(context.Context, string) error { return nil }
func (f *tailnetFake) TailnetLogout(context.Context) error              { return nil }

func TestTailnetFollowsTheCoreInUse(t *testing.T) {
	local := &tailnetFake{state: "local"}
	remote := &fake{} // a Helper core without a tailnet
	d := New(local, remote)
	if st, err := d.TailnetStatus(t.Context()); err != nil || st.State != "local" {
		t.Fatalf("normal mode: %+v, %v", st, err)
	}
	if err := d.UseRemote(true); err != nil {
		t.Fatal(err)
	}
	if _, err := d.TailnetStatus(t.Context()); !errors.Is(err, core.ErrTailnetUnsupported) {
		t.Fatalf("enhanced mode, core without a tailnet: %v", err)
	}
	if _, err := d.TaildropInbox(t.Context()); !errors.Is(err, core.ErrTailnetUnsupported) {
		t.Fatalf("taildrop: %v", err)
	}
}
