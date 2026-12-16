package integration

import (
	"encoding/json"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/cli"
)

// The extra SOCKS and HTTP ports through the CLI and the real core: a
// dry run saves nothing, then both answer on their test ports.
func TestExtraPortsCLIAndCore(t *testing.T) {
	h := newHarness(t)
	socks := fmt.Sprintf("127.0.0.1:%d", freePort(t))
	httpL := fmt.Sprintf("127.0.0.1:%d", freePort(t))
	if code, out, errs := h.run("settings", "set", "--socks-listen", socks, "--http-listen", httpL, "--dry-run"); code != cli.ExitDryRun {
		t.Fatalf("dry run: %d %s %s", code, out, errs)
	}
	var st api.Settings
	_, out, _ := h.run("settings", "show")
	if json.Unmarshal([]byte(out), &st) != nil || st.SOCKSListen == nil || *st.SOCKSListen != "" {
		t.Fatalf("a dry run saved: %s", out)
	}
	if code, out, errs := h.run("settings", "set", "--socks-listen", socks, "--http-listen", httpL); code != cli.ExitOK {
		t.Fatalf("set: %d %s %s", code, out, errs)
	}
	h.ok(nil, "core", "start")
	for _, addr := range []string{socks, httpL} {
		var err error
		for i := 0; i < 50; i++ {
			var c net.Conn
			if c, err = net.DialTimeout("tcp", addr, time.Second); err == nil {
				c.Close()
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if err != nil {
			t.Fatalf("%s does not answer: %v", addr, err)
		}
	}
	// A clash is refused with its reason.
	code, _, errs := h.run("settings", "set", "--http-listen", socks)
	if code == cli.ExitOK {
		t.Fatal("a clashing port was accepted")
	}
	var e api.Error
	if json.Unmarshal([]byte(errs), &e) != nil || e.ReasonCode != api.ReasonListenConflict {
		t.Fatalf("error: %s", errs)
	}
}
