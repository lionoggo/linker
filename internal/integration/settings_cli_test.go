package integration

import (
	"encoding/json"
	"net"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/cli"
)

// settings set reaches what the Settings page sets: the browser
// extension's address, and on-off flags in their short forms.
func TestSettingsSetLikeTheApp(t *testing.T) {
	h := newHarness(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	if code, out, errs := h.run("settings", "set", "--browser-listen", addr, "--no-allow-lan"); code != cli.ExitOK {
		t.Fatalf("set: %d %s %s", code, out, errs)
	}
	code, out, _ := h.run("settings", "show")
	var st api.Settings
	if code != cli.ExitOK || json.Unmarshal([]byte(out), &st) != nil || st.BrowserListen != addr || st.AllowLAN {
		t.Fatalf("show: %d %s", code, out)
	}
	if code, _, _ := h.run("settings", "set", "--allow-lan"); code != cli.ExitOK {
		t.Fatalf("--allow-lan: %d", code)
	}
	_, out, _ = h.run("settings", "show")
	if json.Unmarshal([]byte(out), &st) != nil || !st.AllowLAN {
		t.Fatalf("allow-lan not on: %s", out)
	}
	// linker:// trust belongs to the app: elsewhere it is unsupported.
	if code, _, errs := h.run("settings", "set", "--quick-links-trusted", "none"); code != cli.ExitUnsupported {
		t.Fatalf("quick links outside the app: %d %s", code, errs)
	}
}

// settings set --ipv6-allow-ula saves the ULA switch, a later patch of
// another setting keeps it, and turning it off returns to the strict mode.
func TestSettingsIPv6AllowULA(t *testing.T) {
	h := newHarness(t)
	if code, out, errs := h.run("settings", "set", "--no-ipv6", "--ipv6-allow-ula"); code != cli.ExitOK {
		t.Fatalf("set: %d %s %s", code, out, errs)
	}
	show := func() api.Settings {
		t.Helper()
		code, out, errs := h.run("settings", "show")
		var st api.Settings
		if code != cli.ExitOK || json.Unmarshal([]byte(out), &st) != nil {
			t.Fatalf("show: %d %s %s", code, out, errs)
		}
		return st
	}
	st := show()
	if st.IPv6 == nil || *st.IPv6 || st.IPv6AllowULA == nil || !*st.IPv6AllowULA {
		t.Fatalf("settings = %+v, want ipv6 off and ipv6_allow_ula on", st)
	}
	if code, out, errs := h.run("settings", "set", "--allow-lan"); code != cli.ExitOK {
		t.Fatalf("patch other setting: %d %s %s", code, out, errs)
	}
	if st = show(); st.IPv6AllowULA == nil || !*st.IPv6AllowULA {
		t.Fatalf("ipv6_allow_ula lost after another patch: %+v", st)
	}
	if code, out, errs := h.run("settings", "set", "--no-ipv6-allow-ula"); code != cli.ExitOK {
		t.Fatalf("turn off: %d %s %s", code, out, errs)
	}
	if st = show(); st.IPv6AllowULA == nil || *st.IPv6AllowULA {
		t.Fatalf("ipv6_allow_ula = %v, want false", st.IPv6AllowULA)
	}
}
