package daemon

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core/singbox"
	"github.com/chenhg5/linker/internal/secretstore"
)

// The core's stats API port is picked free when Linker starts, but the core
// binds it only when it starts: another program may take it in between.
// The start then moves to a free port instead of failing with "address
// already in use" (seen in CI).
func TestCoreStartsWhenTheStatsPortIsTaken(t *testing.T) {
	home := t.TempDir()
	mixed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listen := mixed.Addr().String()
	mixed.Close()
	prof := fmt.Sprintf("mode: rule\nlisten: %s\ndns: {direct: [system]}\ngroups:\n  - {name: Proxy, type: select, proxies: [DIRECT]}\nrules:\n  - MATCH,Proxy\n", listen)
	if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(prof), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := New(Config{Home: home, Core: singbox.New(), SystemProxy: nopProxy{}, Secrets: secretstore.NewFileStore(filepath.Join(home, "secrets")), NoUpdates: "test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Shutdown() })

	taken := s.ctrl
	other, err := net.Listen("tcp", taken) // another program takes it
	if err != nil {
		t.Fatalf("hold %s: %v", taken, err)
	}
	defer other.Close()

	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatalf("start with the stats port taken: %v", err)
	}
	if !s.core.Running() {
		t.Fatal("core not running")
	}
	if s.ctrl == taken || s.ctrl == "" {
		t.Fatalf("stats address still %s", s.ctrl)
	}
	// The core serves its stats on the new address, with the secret.
	req, _ := http.NewRequest("GET", "http://"+s.ctrl+"/version", nil)
	req.Header.Set("Authorization", "Bearer "+s.secret)
	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("stats API on %s: %v", s.ctrl, err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stats API on %s: %s", s.ctrl, resp.Status)
	}
	found := false
	for _, e := range s.Events(0).Events {
		if strings.Contains(e.Text, "the stats port "+taken+" was taken by another program; using "+s.ctrl) {
			found = true
		}
	}
	if !found {
		t.Fatalf("no event about the move: %+v", s.Events(0).Events)
	}

	// Later builds use the new address: a restart works with the old port
	// still held.
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatalf("restart: %v", err)
	}
}

// The same for the port of Linker's own retries (V2EX #327).
func TestCoreStartsWhenTheFetchPortIsTaken(t *testing.T) {
	home := t.TempDir()
	mixed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listen := mixed.Addr().String()
	mixed.Close()
	prof := fmt.Sprintf("mode: rule\nlisten: %s\ndns: {direct: [system]}\nproxies:\n  - {name: Line, type: http, server: 127.0.0.1, port: 9}\ngroups:\n  - {name: Proxy, type: select, proxies: [Line, DIRECT]}\nrules:\n  - MATCH,DIRECT\n", listen)
	if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(prof), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := New(Config{Home: home, Core: singbox.New(), SystemProxy: nopProxy{}, Secrets: secretstore.NewFileStore(filepath.Join(home, "secrets")), NoUpdates: "test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Shutdown() })
	if s.fetchPort == "" || s.fetchPort == s.fetchPortTUN || s.fetchPort == s.ctrl || s.fetchPort == s.ctrlTUN {
		t.Fatalf("fetch ports %q %q, stats %q %q", s.fetchPort, s.fetchPortTUN, s.ctrl, s.ctrlTUN)
	}
	if s.retryProxy().User != nil {
		t.Fatal("the fetch port is used while the core is stopped")
	}

	taken := s.fetchPort
	other, err := net.Listen("tcp", taken) // another program takes it
	if err != nil {
		t.Fatalf("hold %s: %v", taken, err)
	}
	defer other.Close()

	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatalf("start with the fetch port taken: %v", err)
	}
	if s.fetchPort == taken || s.fetchPort == "" {
		t.Fatalf("fetch port still %s", s.fetchPort)
	}
	u := s.retryProxy()
	if pw, _ := u.User.Password(); u.Host != s.fetchPort || u.User.Username() != "linker" || pw != s.fetchPass {
		t.Fatalf("retry through %v, want %s", u.Redacted(), s.fetchPort)
	}
	// The core listens there and wants the password.
	c, err := net.DialTimeout("tcp", s.fetchPort, 5*time.Second)
	if err != nil {
		t.Fatalf("fetch port %s: %v", s.fetchPort, err)
	}
	fmt.Fprintf(c, "CONNECT example.com:443 HTTP/1.1\r\nHost: example.com:443\r\n\r\n")
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	b := make([]byte, 64)
	n, _ := c.Read(b)
	c.Close()
	if !strings.Contains(string(b[:n]), "407") {
		t.Fatalf("fetch port without the password answered %q", b[:n])
	}
	found := false
	for _, e := range s.Events(0).Events {
		if strings.Contains(e.Text, "the port for Linker's own downloads "+taken+" was taken by another program; using "+s.fetchPort) {
			found = true
		}
	}
	if !found {
		t.Fatalf("no event about the move: %+v", s.Events(0).Events)
	}
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatalf("restart: %v", err)
	}
	if _, err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	if s.retryProxy().User != nil {
		t.Fatal("the fetch port is still used after a stop")
	}
}
