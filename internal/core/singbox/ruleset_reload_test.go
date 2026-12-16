package singbox

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/ruleset"
)

// A local rule set file that changes is reloaded by the running core in
// place: the new rules apply to new connections within moments, and a
// connection already open keeps working. This is what lets Linker update
// rule lists and GeoIP / GeoSite data without restarting the core.
func TestLocalRuleSetReloadsInPlace(t *testing.T) {
	backend := func() (*httptest.Server, int) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "ok") }))
		u, _ := url.Parse(srv.URL)
		p, _ := strconv.Atoi(u.Port())
		return srv, p
	}
	a, portA := backend()
	defer a.Close()
	b, portB := backend()
	defer b.Close()
	// An echo server for the connection kept open across the reload.
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		for {
			c, err := echo.Accept()
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(c, c); c.Close() }()
		}
	}()

	blocks := func(port int) []byte {
		data, err := ruleset.CompileBinary(ruleset.Set{Rules: []ruleset.SetRule{{Port: []uint16{uint16(port)}}}})
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "geo.srs")
	if err := os.WriteFile(path, blocks(portA), 0o600); err != nil {
		t.Fatal(err)
	}
	mixed := freePort(t)
	cfg := fmt.Sprintf(`{
  "log": {"level": "error"},
  "inbounds": [{"type": "mixed", "listen": "127.0.0.1", "listen_port": %d}],
  "outbounds": [{"type": "direct", "tag": "direct"}],
  "route": {
    "rule_set": [{"type": "local", "tag": "geo", "format": "binary", "path": %q}],
    "rules": [{"rule_set": "geo", "action": "reject"}],
    "final": "direct"
  }
}`, mixed, path)
	c := New()
	if err := c.Start([]byte(cfg)); err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	reachable := func(srv *httptest.Server) bool {
		body, err := get(t, mixed, srv.URL)
		return err == nil && body == "ok"
	}
	if reachable(a) || !reachable(b) {
		t.Fatalf("before: A reachable %v (want false), B %v (want true)", reachable(a), reachable(b))
	}

	// A connection through the core, open before the file changes.
	conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", mixed))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", echo.Addr(), echo.Addr())
	rd := bufio.NewReader(conn)
	if line, err := rd.ReadString('\n'); err != nil || !strings.Contains(line, "200") {
		t.Fatalf("CONNECT: %q %v", line, err)
	}
	for {
		if l, _ := rd.ReadString('\n'); l == "\r\n" || l == "" {
			break
		}
	}
	roundTrip := func(msg string) error {
		_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
		if _, err := io.WriteString(conn, msg); err != nil {
			return err
		}
		got := make([]byte, len(msg))
		if _, err := io.ReadFull(rd, got); err != nil {
			return err
		}
		if string(got) != msg {
			return fmt.Errorf("echoed %q", got)
		}
		return nil
	}
	if err := roundTrip("before\n"); err != nil {
		t.Fatal(err)
	}

	// Replace the file as Linker does (write, then rename into place).
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, blocks(portB), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for !(reachable(a) && !reachable(b)) {
		if time.Now().After(deadline) {
			t.Fatalf("after the file changed: A reachable %v (want true), B %v (want false)", reachable(a), reachable(b))
		}
		time.Sleep(200 * time.Millisecond)
	}
	if err := roundTrip("after\n"); err != nil {
		t.Fatalf("the connection opened before the update broke: %v", err)
	}
}
