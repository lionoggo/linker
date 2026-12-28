package singbox

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/compile"
)

// "Automatic" (url-test) leaves a node that stops answering at once, not
// at its next test (3 minutes by default): the connection that fails moves
// the group to the other node.
func TestURLTestLeavesADeadNode(t *testing.T) {
	if os.Getenv("LINKER_SKIP_E2E") != "" {
		t.Skip("LINKER_SKIP_E2E set")
	}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/generate_204" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_, _ = w.Write([]byte("hello"))
	}))
	defer backend.Close()
	portA, a := serverOnFreePort(t, "e2e-secret")
	portB, b := serverOnFreePort(t, "e2e-secret")
	mixed := freePort(t)
	c := New()
	if err := c.Start(compileProfile(t, fmt.Sprintf(`
mode: rule
listen: 127.0.0.1:%d
test_url: %s/generate_204
dns: {remote: [], direct: [system]}
proxies:
  - {name: A, type: shadowsocks, server: 127.0.0.1, port: %d, method: aes-128-gcm, password: e2e-secret}
  - {name: B, type: shadowsocks, server: 127.0.0.1, port: %d, method: aes-128-gcm, password: e2e-secret}
groups:
  - {name: Proxy, type: select, proxies: [Auto, A, B]}
  - {name: Auto, type: url-test, proxies: [A, B]}
rules:
  - MATCH,Proxy
`, mixed, backend.URL, portA, portB), compile.Options{})); err != nil {
		t.Fatal(err)
	}
	defer c.Stop()

	using := func() string {
		t.Helper()
		groups, err := c.Groups()
		if err != nil {
			t.Fatal(err)
		}
		for _, g := range groups {
			if g.Name == "Auto" {
				return g.Selected
			}
		}
		t.Fatalf("no Auto in %+v", groups)
		return ""
	}
	// Both nodes tested, so the group has somewhere to go.
	deadline := time.Now().Add(10 * time.Second)
	for {
		alive, ok := c.URLTestAlive("A")
		aliveB, okB := c.URLTestAlive("B")
		if ok && okB && alive && aliveB {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the nodes were not tested")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if body, err := get(t, mixed, backend.URL); err != nil || body != "hello" {
		t.Fatalf("before: %q, %v", body, err)
	}
	dead, other, srv := "A", "B", a
	if using() == "B" {
		dead, other, srv = "B", "A", b
	}
	if err := srv.Stop(); err != nil {
		t.Fatal(err)
	}
	_, _ = get(t, mixed, backend.URL) // may fail: it finds the node dead
	if body, err := get(t, mixed, backend.URL); err != nil || body != "hello" {
		t.Fatalf("after %s died: %q, %v (using %s)", dead, body, err, using())
	}
	if got := using(); got != other {
		t.Fatalf("using %s, want %s", got, other)
	}
}
