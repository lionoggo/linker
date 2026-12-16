package singbox

import (
	"errors"
	"fmt"
	"testing"

	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/core"
)

func TestTailnetNeedsARunningTailnet(t *testing.T) {
	c := New()
	if _, err := c.TailnetStatus(t.Context()); !errors.Is(err, core.ErrNotRunning) {
		t.Fatalf("stopped core: %v", err)
	}
	if err := c.Start(compileProfile(t, fmt.Sprintf("mode: direct\nlisten: 127.0.0.1:%d\ndns: {remote: [], direct: [system]}\n", freePort(t)), compile.Options{})); err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	if _, err := c.TailnetStatus(t.Context()); !errors.Is(err, core.ErrNoTailnet) {
		t.Fatalf("config without a tailnet: %v", err)
	}
	if err := c.TailnetSetExitNode(t.Context(), ""); !errors.Is(err, core.ErrNoTailnet) {
		t.Fatalf("exit node without a tailnet: %v", err)
	}
	if _, err := c.TaildropInbox(t.Context()); !errors.Is(err, core.ErrNoTailnet) {
		t.Fatalf("taildrop without a tailnet: %v", err)
	}
}
