package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
)

// TestTailnetCLIWithoutABlock drives the tailnet and Taildrop commands
// against a daemon whose profile has no tailscale block: the commands
// exist, the schema describes them, a login key never comes back out, and
// every change is refused with the reason code for it.
func TestTailnetCLIWithoutABlock(t *testing.T) {
	h := newHarness(t)
	h.ok(nil, "core", "start")
	// A client that knows nothing of source and tailnet still reads the
	// device list.
	var old struct {
		Devices []struct {
			IP     string `json:"ip"`
			Name   string `json:"name"`
			Up     int64  `json:"up"`
			Down   int64  `json:"down"`
			Active int    `json:"active"`
			Route  string `json:"route"`
		} `json:"devices"`
		Days int `json:"days"`
	}
	h.ok(&old, "device", "list")
	if old.Days != 90 {
		t.Fatalf("device list: %+v", old)
	}
	var st api.TailscaleStatus
	h.ok(&st, "tailscale", "status")
	if st.Configured {
		t.Fatalf("configured without a block: %+v", st)
	}
	for _, args := range [][]string{
		{"tailscale", "set", "--off"},
		{"tailscale", "login"},
		{"tailscale", "logout"},
		{"tailscale", "exit-node", "--peer", "x"},
		{"taildrop", "list"},
		{"taildrop", "delete", "--name", "x"},
		{"taildrop", "cancel", "--name", "x"},
	} {
		code, out, errs := h.run(args...)
		if code == 0 || !strings.Contains(out+errs, api.ReasonTailscaleNotConfigured) {
			t.Errorf("linker %s: exit %d\n%s%s", strings.Join(args, " "), code, out, errs)
		}
	}
	// exit-node takes exactly one of --peer and --none.
	for _, args := range [][]string{{"tailscale", "exit-node"}, {"tailscale", "exit-node", "--peer", "x", "--none"}} {
		if code, out, errs := h.run(args...); code == 0 || !strings.Contains(out+errs, "exactly one") {
			t.Errorf("linker %s: exit %d\n%s%s", strings.Join(args, " "), code, out, errs)
		}
	}
	// A login key goes in on stdin and never comes back out.
	code, out, errs := h.runIn("tskey-auth-SECRET\n", "tailscale", "login", "--auth-key-stdin")
	if code == 0 || strings.Contains(out+errs, "SECRET") {
		t.Fatalf("login with a key: exit %d\n%s%s", code, out, errs)
	}
	// An empty key is refused before the daemon is asked.
	if code, _, errs = h.runIn("\n", "tailscale", "login", "--auth-key-stdin"); code == 0 || !strings.Contains(errs, "no login key") {
		t.Fatalf("empty key: exit %d\n%s", code, errs)
	}
	// taildrop send takes a regular file.
	if code, _, _ := h.run("taildrop", "send", "--peer", "p", "--file", filepath.Join(t.TempDir(), "nope")); code == 0 {
		t.Fatal("a missing file was accepted")
	}
	if code, _, _ := h.run("taildrop", "send", "--peer", "p", "--file", t.TempDir()); code == 0 {
		t.Fatal("a folder was accepted")
	}
	file := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(file, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, errs = h.run("taildrop", "send", "--peer", "p", "--file", file, "--dry-run"); code == 0 ||
		!strings.Contains(out+errs, api.ReasonTailscaleNotConfigured) {
		t.Fatalf("send: exit %d\n%s%s", code, out, errs)
	}
	// The schema describes every command, with its flags.
	type schemaCommand struct {
		Noun   string `json:"noun"`
		Verb   string `json:"verb"`
		DryRun bool   `json:"dry_run"`
		Flags  []struct {
			Name string `json:"name"`
		} `json:"flags"`
	}
	for noun, want := range map[string][]string{
		"tailscale": {"tailscale status", "tailscale set", "tailscale login", "tailscale logout", "tailscale exit-node"},
		"taildrop":  {"taildrop list", "taildrop send", "taildrop delete", "taildrop cancel"},
	} {
		var schema struct {
			Commands []schemaCommand `json:"commands"`
		}
		h.ok(&schema, "schema", "--noun", noun)
		names := map[string]schemaCommand{}
		for _, c := range schema.Commands {
			names[c.Noun+" "+c.Verb] = c
		}
		for _, name := range want {
			c, ok := names[name]
			if !ok {
				t.Errorf("schema lacks %q", name)
				continue
			}
			if name == "tailscale status" || name == "taildrop list" {
				if c.DryRun {
					t.Errorf("%s is not a change", name)
				}
				continue
			}
			if !c.DryRun {
				t.Errorf("%s has no --dry-run", name)
			}
		}
		var has bool
		for _, f := range names["tailscale login"].Flags {
			has = has || f.Name == "auth-key-stdin"
		}
		if noun == "tailscale" && !has {
			t.Error("tailscale login has no --auth-key-stdin")
		}
	}
}
