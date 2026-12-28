package helper

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/profile"
)

// tailnetConfig is what Linker's compiler makes of a profile with a
// tailnet, in enhanced mode, with folders in the person's home.
func tailnetConfig(t *testing.T) []byte {
	t.Helper()
	p, err := profile.Parse([]byte(`mode: rule
tun: true
tailscale:
  control_url: https://hs.example.com
  hostname: mac
  accept_routes: true
  accept_search_domain: true
  advertise_routes: [192.168.7.0/24]
  advertise_tags: ["tag:a"]
  allow_local_ports: [8080]
rules: ["MATCH,DIRECT"]
`))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	none := ""
	res, err := compile.SingBox(r, compile.Options{Platform: compile.PlatformDarwin, TUNDNS: "127.0.0.1:53", Tailnet: compile.TailnetOptions{
		StateDir: "/Users/me/state", TaildropDir: "/Users/me/Taildrop", AuthKey: "tskey-auth-x", ExitNode: &none, ReservedPorts: []int{9090}}})
	if err != nil {
		t.Fatal(err)
	}
	return res.JSON()
}

func TestHelperTailnetConfigForcesItsOwnFolders(t *testing.T) {
	dir := t.TempDir()
	b, err := sanitizeConfig(tailnetConfig(t), dir, 501, func(p string) (string, error) {
		t.Fatalf("the tailnet asked for a file input: %s", p)
		return p, nil
	})
	if err != nil {
		t.Fatal("compiled tailnet rejected:", err)
	}
	var cfg struct {
		Endpoints []map[string]any `json:"endpoints"`
		DNS       struct {
			Servers []map[string]any `json:"servers"`
		} `json:"dns"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Endpoints) != 1 {
		t.Fatalf("endpoints %v", cfg.Endpoints)
	}
	e := cfg.Endpoints[0]
	root := filepath.Join(dir, "tailscale", "501", "tailnet")
	if e["state_directory"] != filepath.Join(root, "state") || e["taildrop_directory"] != filepath.Join(root, "taildrop") {
		t.Fatalf("folders not the helper's: %v %v", e["state_directory"], e["taildrop_directory"])
	}
	if e["auth_key"] != "tskey-auth-x" || e["control_url"] != "https://hs.example.com" {
		t.Fatalf("settings lost: %v", e)
	}
	seenDNS := false
	for _, s := range cfg.DNS.Servers {
		seenDNS = seenDNS || s["type"] == "tailscale"
	}
	if !seenDNS {
		t.Fatal("tailnet DNS server missing")
	}
	if !strings.Contains(string(b), `"preferred_by"`) {
		t.Fatal("tailnet route rule missing")
	}
	// Another owner, another node.
	b, _ = sanitizeConfig(tailnetConfig(t), dir, 502, func(p string) (string, error) { return p, nil })
	// As JSON writes it (Windows paths have escaped backslashes).
	other, _ := json.Marshal(filepath.Join(dir, "tailscale", "502", "tailnet", "state"))
	if !strings.Contains(string(b), string(other)) {
		t.Fatal("owners share a tailnet folder")
	}
}

func TestHelperTailnetRejectsUnreviewedFields(t *testing.T) {
	for name, config := range map[string]string{
		"SSH server":         `{"endpoints":[{"type":"tailscale","tag":"T","ssh":{"enabled":true}}]}`,
		"system interface":   `{"endpoints":[{"type":"tailscale","tag":"T","system_interface":true}]}`,
		"interface name":     `{"endpoints":[{"type":"tailscale","tag":"T","system_interface_name":"utun9"}]}`,
		"relay server":       `{"endpoints":[{"type":"tailscale","tag":"T","relay_server_port":3478}]}`,
		"listen port":        `{"endpoints":[{"type":"tailscale","tag":"T","udp_port":41641}]}`,
		"dialer":             `{"endpoints":[{"type":"tailscale","tag":"T","detour":"x"}]}`,
		"domain resolver":    `{"endpoints":[{"type":"tailscale","tag":"T","domain_resolver":"x"}]}`,
		"bind interface":     `{"endpoints":[{"type":"tailscale","tag":"T","bind_interface":"en0"}]}`,
		"options object":     `{"endpoints":[{"type":"tailscale","tag":"T","hostname":{"a":1}}]}`,
		"two tailnets":       `{"endpoints":[{"type":"tailscale","tag":"A"},{"type":"tailscale","tag":"B"}]}`,
		"DNS dialer":         `{"dns":{"servers":[{"type":"tailscale","tag":"d","endpoint":"T","detour":"x"}]}}`,
		"DNS server address": `{"dns":{"servers":[{"type":"tailscale","tag":"d","endpoint":"T","server":"1.1.1.1"}]}}`,
		"rule options":       `{"route":{"rules":[{"preferred_by":["T"],"action":"route","outbound":"T","options":{}}]}}`,
	} {
		t.Run(name, func(t *testing.T) {
			reads := 0
			if _, err := sanitizeConfig([]byte(config), t.TempDir(), 501, func(p string) (string, error) { reads++; return p, nil }); err == nil || reads != 0 {
				t.Fatalf("accepted: err=%v reads=%d", err, reads)
			}
		})
	}
}

func TestHelperTailnetStateHandOver(t *testing.T) {
	dir := t.TempDir()
	fc := &fakeCore{}
	f := &filtered{Core: fc, home: t.TempDir(), dir: dir, ownerUID: 501, flush: func() {},
		prepare: func(_ context.Context, b []byte) (preparedConfig, error) { return preparedConfig{data: b}, nil }}
	// Nothing handed over yet.
	st, err := f.ExportTailnetState("tailnet")
	if err != nil || st.Generation != 0 || len(st.Files) != 0 {
		t.Fatalf("empty export: %+v %v", st, err)
	}
	id := map[string][]byte{core.TailnetStateFile: []byte(`{"_current-profile":"cDE="}`), "tka-profiles/p1/chonk": []byte("lock")}
	cfg := []byte(`{"endpoints":[{"type":"tailscale","tag":"TAILNET"}]}`)
	if _, err := f.StartWithTailnetState(context.Background(), cfg, core.TailnetState{Name: "tailnet", Generation: 3, Files: id}, false); err != nil {
		t.Fatal(err)
	}
	if f.tailnet != "tailnet" {
		t.Fatalf("running tailnet %q", f.tailnet)
	}
	if err := f.Stop(); err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(dir, "tailscale", "501", "tailnet", "state")
	if fi, err := os.Stat(stateDir); err != nil || !fi.IsDir() || (runtime.GOOS != "windows" && fi.Mode().Perm() != 0o700) {
		t.Fatalf("state folder: %v %v", fi, err)
	}
	st, err = f.ExportTailnetState("tailnet")
	if err != nil || st.Generation != 3 || !core.SameTailnetState(st.Files, id) {
		t.Fatalf("export: %+v %v", st, err)
	}
	// Names are folder names: nothing else reaches the file system.
	for _, bad := range []string{"", "../x", "Tailnet", "a/b", "x y"} {
		if _, err := f.StartWithTailnetState(context.Background(), cfg, core.TailnetState{Name: bad, Generation: 1}, false); err == nil {
			t.Errorf("import %q accepted", bad)
		}
		if _, err := f.ExportTailnetState(bad); err == nil {
			t.Errorf("export %q accepted", bad)
		}
	}
	if _, err := f.StartWithTailnetState(context.Background(), cfg, core.TailnetState{Name: "tailnet", Generation: 4, Files: map[string][]byte{"../../etc/x": nil}}, false); err == nil {
		t.Fatal("a file outside the state folder was accepted")
	}
	if fc.started != nil {
		t.Fatal("the core started although the identity was refused")
	}
	// A config the helper refuses: nothing is written either.
	f.beforeConfig = func([]byte) error { return errors.New("refused") }
	if _, err := f.StartWithTailnetState(context.Background(), cfg, core.TailnetState{Name: "tailnet", Generation: 5}, false); err == nil {
		t.Fatal("refused config started")
	}
	f.beforeConfig = nil
	if st, _ := f.ExportTailnetState("tailnet"); st.Generation != 3 {
		t.Fatalf("a refused config replaced the identity: %+v", st)
	}

	// While the core runs that tailnet, its identity is in use: kept.
	if err := f.StartContext(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := f.StartWithTailnetState(context.Background(), cfg, core.TailnetState{Name: "tailnet", Generation: 9}, false); err != nil {
		t.Fatal(err)
	}
	if st, _ := f.ExportTailnetState("tailnet"); st.Generation != 3 || len(st.Files) != 2 {
		t.Fatalf("a running identity was replaced: %+v", st)
	}
	// Stopped: replaced (here by none, as after a logout).
	if err := f.Stop(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.StartWithTailnetState(context.Background(), cfg, core.TailnetState{Name: "tailnet", Generation: 10, Files: map[string][]byte{}}, false); err != nil {
		t.Fatal(err)
	}
	if st, _ := f.ExportTailnetState("tailnet"); st.Generation != 10 || len(st.Files) != 0 {
		t.Fatalf("after stop: %+v", st)
	}
}

func TestHelperPassesTheTailnetOn(t *testing.T) {
	var c core.Core = &filtered{Core: &fakeCore{}}
	if _, ok := c.(core.Tailnet); !ok {
		t.Fatal("the helper hides the core's tailnet")
	}
	if _, ok := c.(core.Taildrop); !ok {
		t.Fatal("the helper hides the core's Taildrop")
	}
	// A core without one says so.
	if _, err := c.(core.Tailnet).TailnetStatus(context.Background()); err != core.ErrTailnetUnsupported {
		t.Fatalf("status: %v", err)
	}
	if c.(core.TailnetCapability).SupportsTailnet() {
		t.Fatal("a core without a tailnet supports one")
	}
}
