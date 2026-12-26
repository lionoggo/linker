package dual

import (
	"testing"

	"github.com/chenhg5/linker/internal/core"
)

type hookLog struct{ calls []string }

func (h *hookLog) BeforeHelperStart(Remote, []byte)       { h.calls = append(h.calls, "before") }
func (h *hookLog) AfterHelperStart(Remote, []byte, error) { h.calls = append(h.calls, "after") }
func (h *hookLog) BeforeHelperStop(Remote)                {}

type forwardingFake struct{ fake }

func (f *forwardingFake) StartForwarding(c []byte, _ bool) (string, error) {
	return core.ForwardingOn, f.Start(c)
}

// Both ways to start the Helper's core run the hooks, once each.
func TestEveryHelperStartRunsTheHooks(t *testing.T) {
	for _, remote := range []Remote{&fake{}, &forwardingFake{}} {
		h := &hookLog{}
		d := New(&fake{}, remote)
		d.SetHelperHooks(h)
		if fw, err := d.StartForwarding(nil, true); err != nil || fw != "local" || len(h.calls) != 0 {
			t.Fatalf("local start: %q %v %v", fw, err, h.calls)
		}
		if err := d.UseRemote(true); err != nil {
			t.Fatal(err)
		}
		if _, err := d.StartForwarding(nil, true); err != nil || len(h.calls) != 2 || h.calls[0] != "before" || h.calls[1] != "after" {
			t.Fatalf("forwarding start: %v %v", err, h.calls)
		}
		h.calls = nil
		if err := d.Start(nil); err != nil || len(h.calls) != 2 {
			t.Fatalf("start: %v %v", err, h.calls)
		}
	}
}
