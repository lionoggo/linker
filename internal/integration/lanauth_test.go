package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/cli"
)

// settings set takes the LAN password from stdin or a file only; settings
// show and device setup never print it unless asked; clearing turns it off.
func TestLANPasswordCommands(t *testing.T) {
	h := newHarness(t)
	const pass = "cli-lan-pass:1"
	if code, _, errs := h.run("settings", "set", "--lan-user", "phone", "--lan-password", pass); code != cli.ExitUsage || !strings.Contains(errs, "stdin") {
		t.Fatalf("a password on the command line: exit %d %s", code, errs)
	}
	if code, out, errs := h.runIn(pass+"\n", "settings", "set", "--allow-lan", "--lan-user", "phone", "--lan-password", "-", "--dry-run"); code != cli.ExitDryRun || strings.Contains(out+errs, pass) {
		t.Fatalf("dry run: exit %d %s %s", code, out, errs)
	}
	if code, out, errs := h.runIn(pass+"\n", "settings", "set", "--allow-lan", "--lan-user", "phone", "--lan-password", "-"); code != 0 {
		t.Fatalf("set: exit %d %s %s", code, out, errs)
	}
	var st api.Settings
	h.ok(&st, "settings", "show")
	if st.LANUser == nil || *st.LANUser != "phone" || !st.LANPasswordSet {
		t.Fatalf("show: %+v", st)
	}
	for _, args := range [][]string{{"settings", "show"}, {"device", "setup"}, {"profile", "show"}} {
		if _, out, _ := h.run(args...); strings.Contains(out, pass) {
			t.Fatalf("%v prints the password: %s", args, out)
		}
	}
	var lan api.LAN
	h.ok(&lan, "device", "setup", "--secrets")
	if lan.Auth == nil || lan.Auth.Username != "phone" || lan.Auth.Password != pass || !strings.HasPrefix(lan.Listen, "127.0.0.1:") {
		t.Fatalf("setup --secrets: %+v %+v", lan, lan.Auth)
	}
	for _, a := range lan.Addresses {
		if strings.Contains(a.IP, ":") {
			t.Fatalf("an IPv6 address with a LAN password: %v", a)
		}
	}
	// A new password from a file keeps the username.
	f := filepath.Join(t.TempDir(), "pw")
	os.WriteFile(f, []byte("from-a-file\n"), 0o600)
	if code, out, errs := h.run("settings", "set", "--lan-password-file", f); code != 0 {
		t.Fatalf("password file: exit %d %s %s", code, out, errs)
	}
	h.ok(&lan, "device", "setup", "--secrets")
	if lan.Auth == nil || lan.Auth.Username != "phone" || lan.Auth.Password != "from-a-file" {
		t.Fatalf("after the file: %+v", lan.Auth)
	}
	if code, _, errs := h.run("settings", "set", "--lan-user", "a:b"); code == 0 || !strings.Contains(errs, "settings.lan_auth") && !strings.Contains(errs, "colon") {
		t.Fatalf("a colon in the username: exit %d %s", code, errs)
	}
	if code, _, errs := h.run("settings", "set", "--clear-lan-password", "--lan-user", "x"); code != cli.ExitUsage {
		t.Fatalf("clear with a username: exit %d %s", code, errs)
	}
	if code, out, errs := h.run("settings", "set", "--clear-lan-password"); code != 0 {
		t.Fatalf("clear: exit %d %s %s", code, out, errs)
	}
	var after api.Settings // a fresh one: false fields are left out
	h.ok(&after, "settings", "show")
	if after.LANUser == nil || *after.LANUser != "" || after.LANPasswordSet {
		t.Fatalf("after clear: %+v", after)
	}
	var off api.LAN
	h.ok(&off, "device", "setup")
	if off.Auth != nil {
		t.Fatalf("still a password: %+v", off.Auth)
	}
}
