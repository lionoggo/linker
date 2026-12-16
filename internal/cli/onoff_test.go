package cli

import (
	"strings"
	"testing"
)

func TestOnOffArgs(t *testing.T) {
	var cmd *Command
	for _, c := range commands {
		if c.name() == "settings set" {
			cmd = c
		}
	}
	for in, want := range map[string]string{
		"--allow-lan":                   "--allow-lan",
		"--allow-lan false":             "--allow-lan=false",
		"--allow-lan true --listen x":   "--allow-lan=true --listen x",
		"--no-allow-lan":                "--allow-lan=false",
		"--allow-lan=false":             "--allow-lan=false",
		"--menu-bar-speed --dry-run":    "--menu-bar-speed --dry-run",
		"--listen false":                "--listen false", // not an on-off flag
		"--no-listen":                   "--no-listen",    // nor this
		"--allow-lan -- --no-allow-lan": "--allow-lan -- --no-allow-lan",
	} {
		if got := strings.Join(onOffArgs(cmd, strings.Fields(in)), " "); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}

// The forms an on-off flag takes all reach the command as true or false;
// a word that is neither is a usage error. No daemon runs: a good value
// gets as far as asking it (exit 6).
func TestOnOffFlags(t *testing.T) {
	for _, args := range [][]string{
		{"--failover"}, {"--failover=true"}, {"--failover", "true"}, {"--no-failover"}, {"--failover", "false", "--no-smart"},
	} {
		code, _, errs := mainOut(append([]string{"--home", t.TempDir(), "notification", "set"}, args...)...)
		if code != ExitUnavailable {
			t.Errorf("%v: exit %d %s", args, code, errs)
		}
	}
	if code, _, _ := mainOut("--home", t.TempDir(), "notification", "set", "--failover=maybe"); code != ExitUsage {
		t.Errorf("maybe: exit %d", code)
	}
	_, out, _ := mainOut("settings", "set", "--help")
	if !strings.Contains(out, "--allow-lan[=true|false], --no-allow-lan") || !strings.Contains(out, "--browser-listen") || !strings.Contains(out, "--quick-links-trusted <mode|select|route|none, repeatable>") {
		t.Fatal(out)
	}
	if code, _, errs := mainOut("--home", t.TempDir(), "settings", "set", "--quick-links-trusted", "shell"); code != ExitUsage || !strings.Contains(errs, "mode|select|route|none") {
		t.Fatalf("unknown kind: %d %s", code, errs)
	}
}
