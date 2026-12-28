package appshell

import (
	"errors"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/i18n"
)

func TestStartFailMessage(t *testing.T) {
	busy := errors.New("daemon: listen tcp 127.0.0.1:9097: bind: Only one usage of each socket address (protocol/network address/port) is normally permitted.")
	holder := func(name string) func(int) string {
		return func(port int) string {
			if port != 9097 {
				t.Fatalf("holder asked about port %d", port)
			}
			return name
		}
	}

	msg := StartFailMessage(busy, i18n.En, "app.log", holder("clash-verge.exe"))
	for _, want := range []string{"9097", "clash-verge.exe", "external controller"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message %q lacks %q", msg, want)
		}
	}
	if msg := StartFailMessage(busy, i18n.En, "app.log", holder("other.exe")); strings.Contains(msg, "external controller") {
		t.Errorf("Clash hint for another program: %q", msg)
	}
	if msg := StartFailMessage(busy, i18n.Zh, "app.log", holder("")); !strings.Contains(msg, "9097") || !strings.Contains(msg, "另一个程序") {
		t.Errorf("unknown holder: %q", msg)
	}
	if msg := StartFailMessage(busy, i18n.ZhTW, "app.log", holder("clash-verge.exe")); !strings.Contains(msg, "9097 連接埠") || strings.Count(msg, "clash-verge.exe") != 2 || !strings.Contains(msg, "外部控制") {
		t.Errorf("zh-TW: %s", msg)
	}
	if msg := StartFailMessage(errors.New("boom"), i18n.En, `C:\x\app.log`, holder("x")); !strings.Contains(msg, "boom") || !strings.Contains(msg, `C:\x\app.log`) {
		t.Errorf("generic: %q", msg)
	}
}
