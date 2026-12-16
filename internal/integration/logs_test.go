package integration

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/cli"
)

// log list reads the daemon's log with its filters; settings set
// --log-level changes what is kept.
func TestLogList(t *testing.T) {
	h := newHarness(t)
	w := h.svc.LinkerLogWriter()
	fmt.Fprintln(w, "linkerd: subscription tokyo updated")
	fmt.Fprintln(w, "linkerd: web: wrong password from 192.0.2.1")
	var list api.LogList
	for i := 0; i < 100; i++ {
		h.ok(&list, "log", "list", "--source", "linker", "--q", "linkerd:")
		if len(list.Logs) >= 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(list.Logs) != 2 || list.Level != "info" {
		t.Fatalf("log list: %+v", list)
	}
	h.ok(&list, "log", "list", "--q", "TOKYO", "--limit", "1")
	if len(list.Logs) != 1 || !strings.Contains(list.Logs[0].Text, "tokyo") {
		t.Fatalf("--q: %+v", list)
	}
	if code, _, errs := h.run("log", "list", "--level", "loud"); code != cli.ExitUsage || !strings.Contains(errs, "trace") {
		t.Fatalf("bad level: exit %d %s", code, errs)
	}
	h.ok(nil, "settings", "set", "--log-level", "error")
	h.ok(&list, "log", "list")
	if list.Level != "error" {
		t.Fatalf("level after settings set: %q", list.Level)
	}
	var st api.Settings
	h.ok(&st, "settings", "show")
	if st.LogLevel != "error" {
		t.Fatalf("settings show: %q", st.LogLevel)
	}
}
