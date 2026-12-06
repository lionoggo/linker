package integration

import (
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/cli"
	"github.com/chenhg5/linker/internal/core"
)

// TestFallbackGroupThroughCLI: a fallback group whose first member is down
// runs on the next one, and group list says which and why.
func TestFallbackGroupThroughCLI(t *testing.T) {
	h := newHarness(t)
	check := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer check.Close()
	// A port nothing listens on: the first member is down.
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	dead := l.Addr().(*net.TCPAddr).Port
	l.Close()
	prof := fmt.Sprintf(`mode: rule
listen: 127.0.0.1:%d
dns: {direct: [system]}
test_url: %s/generate_204
proxies:
  - {name: Dead, type: shadowsocks, server: 127.0.0.1, port: %d, method: aes-128-gcm, password: made-up}
groups:
  - {name: Backup, type: fallback, proxies: [Dead, DIRECT], interval: 1s, timeout: 1000}
rules:
  - MATCH,Backup
`, h.mixed, check.URL, dead)
	if err := os.WriteFile(filepath.Join(h.home, "profile.yaml"), []byte(prof), 0o600); err != nil {
		t.Fatal(err)
	}
	h.ok(nil, "profile", "set", "--file", filepath.Join(h.home, "profile.yaml"))
	h.ok(nil, "core", "start")
	defer h.run("core", "stop")
	deadline := time.Now().Add(15 * time.Second)
	var last []core.GroupState
	for time.Now().Before(deadline) {
		var gs []core.GroupState
		h.ok(&gs, "group", "list")
		last = gs
		for _, g := range gs {
			if g.Name == "Backup" && g.Type == "fallback" && g.Now == "DIRECT" && strings.Contains(g.Unhealthy["Dead"], "health check failed") {
				return
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	t.Fatalf("group list: %+v", last)
}

// TestSmartGroupThroughCLI: a smart group leaves a member that does not
// work, and group list shows the scores and why it switched.
func TestSmartGroupThroughCLI(t *testing.T) {
	h := newHarness(t)
	check := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	defer check.Close()
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	dead := l.Addr().(*net.TCPAddr).Port
	l.Close()
	prof := fmt.Sprintf(`mode: rule
listen: 127.0.0.1:%d
dns: {direct: [system]}
test_url: %s/generate_204
proxies:
  - {name: Dead, type: shadowsocks, server: 127.0.0.1, port: %d, method: aes-128-gcm, password: made-up}
groups:
  - {name: Auto, type: smart, proxies: [Dead, DIRECT], interval: 1s, timeout: 1000}
rules:
  - MATCH,Auto
`, h.mixed, check.URL, dead)
	if err := os.WriteFile(filepath.Join(h.home, "profile.yaml"), []byte(prof), 0o600); err != nil {
		t.Fatal(err)
	}
	h.ok(nil, "profile", "set", "--file", filepath.Join(h.home, "profile.yaml"))
	h.ok(nil, "core", "start")
	defer h.run("core", "stop")
	deadline := time.Now().Add(15 * time.Second)
	var last []core.GroupState
	ready := func() bool {
		var gs []core.GroupState
		h.ok(&gs, "group", "list")
		last = gs
		for _, g := range gs {
			sw := g.LastSwitch
			// The group never starts on Dead: it takes the first member
			// that tests good (a first choice, from nothing), and Dead is
			// down.
			if g.Name == "Auto" && g.Type == "smart" && g.Now == "DIRECT" && sw != nil && sw.From == "" && sw.To == "DIRECT" &&
				g.Scores["Dead"].Down && g.Scores["DIRECT"].Samples > 0 && !strings.Contains(sw.Reason, "127.0.0.1") {
				return true
			}
		}
		return false
	}
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatalf("group list: %+v", last)
		}
		time.Sleep(200 * time.Millisecond)
	}

	// group probe: a TLS handshake to one site through every member,
	// next to the member Auto uses for it.
	site := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer site.Close()
	dest := strings.TrimPrefix(site.URL, "https://")
	var p api.GroupProbe
	h.ok(&p, "group", "probe", "--group", "Auto", "--dest", dest)
	if p.Kind != "tls" || p.Pick != "DIRECT" || p.Fastest != "DIRECT" || len(p.Members) != 2 || p.Members[0].Member != "DIRECT" || p.Members[1].Error == "" {
		t.Fatalf("probe: %+v", p)
	}
	if strings.Contains(p.Members[1].Error, "127.0.0.1") {
		t.Fatalf("an error names an address: %q", p.Members[1].Error)
	}
	code, out, _ := h.run("group", "probe", "--group", "Auto", "--dest", dest, "--dry-run")
	p = api.GroupProbe{}
	if err := json.Unmarshal([]byte(out), &p); err != nil || code != cli.ExitDryRun || !p.DryRun || p.Fastest != "" || len(p.Members) != 2 || p.Members[0].MS != 0 {
		t.Fatalf("dry run: exit %d, %+v (%v)", code, p, err)
	}
	if code, _, _ := h.run("group", "probe", "--group", "Nope", "--dest", dest); code != 3 {
		t.Fatalf("unknown group: exit %d", code)
	}
	if code, _, _ := h.run("group", "probe", "--group", "Auto", "--dest", "no-port"); code != 2 {
		t.Fatalf("bad dest: exit %d", code)
	}
}
