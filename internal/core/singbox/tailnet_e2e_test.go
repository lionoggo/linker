package singbox

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/compile"
)

// TestTailnetEndToEnd joins a real tailnet with the compiler's output and
// the embedded core. It needs a coordination server and a peer, so it runs
// only from scripts/tailscale-e2e (Docker + Headscale), which sets:
//
//	LINKER_TAILNET_E2E      the shared folder (ready/done files, results)
//	LINKER_TAILNET_CONTROL  the control URL
//	LINKER_TAILNET_AUTHKEY  a pre-auth key
//	LINKER_TAILNET_PEER     the peer's MagicDNS name; it serves HTTP on :8000
//
// It checks outbound TCP by address and by MagicDNS name through the local
// proxy port, then waits while the script checks inbound from the peer.
func TestTailnetEndToEnd(t *testing.T) {
	shared := os.Getenv("LINKER_TAILNET_E2E")
	if shared == "" {
		t.Skip("set by scripts/tailscale-e2e")
	}
	peer := os.Getenv("LINKER_TAILNET_PEER")
	// Local services: one peers may reach (allow_local_ports), one not.
	for port, body := range map[int]string{18080: "allowed", 18081: "private"} {
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		go http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, body) }))
	}
	y := fmt.Sprintf(`
mode: rule
listen: 127.0.0.1:17890
browser_listen: 127.0.0.1:17891
tailscale:
  control_url: %s
  hostname: linker
  allow_local_ports: [18080]
rules: ["MATCH,DIRECT"]
`, os.Getenv("LINKER_TAILNET_CONTROL"))
	state := filepath.Join(shared, "state")
	opt := compile.Options{LogLevel: "info", Tailnet: compile.TailnetOptions{
		StateDir: state, TaildropDir: filepath.Join(shared, "taildrop"), AuthKey: os.Getenv("LINKER_TAILNET_AUTHKEY")}}
	cfg := compileProfile(t, y, opt)
	if err := os.WriteFile(filepath.Join(shared, "config.json"), cfg, 0o600); err != nil {
		t.Fatal(err)
	}
	c := New()
	if err := c.Start(cfg); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer c.Stop()

	proxy, _ := url.Parse("http://127.0.0.1:17890")
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}, Timeout: 5 * time.Second}
	get := func(target string) (string, error) {
		resp, err := client.Get(target)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		return string(b), err
	}
	// The peer's address comes from the script once both are up.
	var peerIP string
	deadline := time.Now().Add(2 * time.Minute)
	for peerIP == "" && time.Now().Before(deadline) {
		if b, err := os.ReadFile(filepath.Join(shared, "peer-ip")); err == nil {
			peerIP = strings.TrimSpace(string(b))
		}
		time.Sleep(time.Second)
	}
	if peerIP == "" {
		t.Fatal("no peer address from the script")
	}
	var body string
	var err error
	for time.Now().Before(deadline) {
		if body, err = get("http://" + peerIP + ":8000/"); err == nil {
			break
		}
		time.Sleep(2 * time.Second)
	}
	if err != nil || body != "peer" {
		t.Fatalf("outbound to %s: %q, %v", peerIP, body, err)
	}
	t.Logf("outbound by address: ok")
	if body, err = get("http://" + peer + ":8000/"); err != nil || body != "peer" {
		t.Fatalf("outbound to MagicDNS %s: %q, %v", peer, body, err)
	}
	t.Logf("outbound by MagicDNS name: ok")
	// Non-tailnet traffic still follows the rules (DIRECT here): the
	// tailnet does not take what is not its own.
	if err := os.WriteFile(filepath.Join(shared, "ready"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(3 * time.Minute); time.Now().Before(end); time.Sleep(time.Second) {
		if _, err := os.Stat(filepath.Join(shared, "done")); err == nil {
			return
		}
	}
	t.Fatal("the script did not finish the inbound checks")
}
