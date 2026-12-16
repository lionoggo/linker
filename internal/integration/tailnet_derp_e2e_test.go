//go:build linux || darwin

package integration

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/core/dual"
	"github.com/chenhg5/linker/internal/core/remote"
	"github.com/chenhg5/linker/internal/core/singbox"
	"github.com/chenhg5/linker/internal/daemon"
	"github.com/chenhg5/linker/internal/secretstore"
)

// TestTailnetForcedDERP drives the tailnet in enhanced mode against a real
// tailnet with direct UDP refused (scripts/tailscale-e2e, phase 4): the
// only path to the peer is the DERP relay, and the coordination server's
// DERP map gives that node by host name only. Every check therefore needs
// the core to resolve that name to a real address and to keep a relay
// connection open; without it the traffic has nowhere to go.
//
// The script does the peer-side checks once this test writes "derp-ready"
// (relay status, the allowed local port, the core's sockets) and answers
// with "peer-done"; the Taildrop exchange follows, and the test's own
// PASS/FAIL lines go to $LINKER_TAILNET_DERP_E2E/results.
func TestTailnetForcedDERP(t *testing.T) {
	shared := os.Getenv("LINKER_TAILNET_DERP_E2E")
	if shared == "" {
		t.Skip("set by scripts/tailscale-e2e")
	}
	results, err := os.OpenFile(filepath.Join(shared, "results"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer results.Close()
	check := func(name string, ok bool, detail ...any) bool {
		word := "PASS"
		if !ok {
			word = "FAIL"
			t.Errorf("%s: %s", name, fmt.Sprint(detail...))
		}
		fmt.Fprintf(results, "%s %s\n", word, name)
		return ok
	}
	hostname := os.Getenv("LINKER_TAILNET_DERP_HOSTNAME")
	if hostname == "" {
		hostname = "linker-derp"
	}
	home := filepath.Join(os.Getenv("HOME"), "linker-derp")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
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
tun: true
dns:
  direct: ["udp://127.0.0.11"]
tailscale:
  control_url: %s
  hostname: %s
  allow_local_ports: [18080]
rules: ["MATCH,DIRECT"]
`, os.Getenv("LINKER_TAILNET_CONTROL"), hostname)
	if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(y), 0o600); err != nil {
		t.Fatal(err)
	}
	both := dual.New(singbox.New(), remote.Dial(os.Getenv("LINKER_HELPER_SOCKET")))
	s, err := daemon.New(daemon.Config{Home: home, Core: both, Secrets: secretstore.NewFileStore(filepath.Join(home, "secrets"))})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.TailnetLoop(ctx)
	defer s.Shutdown()
	waitFor := func(d time.Duration, ok func(api.TailscaleStatus) bool) api.TailscaleStatus {
		var st api.TailscaleStatus
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(500 * time.Millisecond) {
			if st = s.Tailscale(ctx); ok(st) {
				break
			}
		}
		return st
	}
	up := func(st api.TailscaleStatus) bool {
		return st.State == core.TailnetRunning && st.Self != nil && len(st.Peers) > 0
	}
	marker := func(name string) {
		if err := os.WriteFile(filepath.Join(shared, name), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	waitMarker := func(name string, d time.Duration) bool {
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(time.Second) {
			if _, err := os.Stat(filepath.Join(shared, name)); err == nil {
				return true
			}
		}
		return false
	}

	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	check("forced DERP: the core runs in the Linker Helper", both.Remoted())
	if _, err := s.TailscaleLogin(ctx, api.TailscaleLogin{AuthKey: os.Getenv("LINKER_TAILNET_AUTHKEY")}); err != nil {
		t.Fatal(err)
	}
	st := waitFor(90*time.Second, up)
	if !check("forced DERP: logged in and the peer is listed", up(st), st.State, len(st.Peers)) {
		return
	}
	var peerIP, peerName string
	for _, p := range st.Peers {
		if p.Name() == "peer" && len(p.IPs) > 0 {
			peerIP, peerName = p.IPs[0], p.DNSName
		}
	}
	peerName = strings.TrimSuffix(peerName, ".")
	if !check("forced DERP: the peer has an address and a name", peerIP != "" && peerName != "", st.Peers) {
		return
	}

	// 1. Ordinary connections, no proxy: through the TUN interface, and so
	// through the relay, since direct UDP is refused.
	plain := &http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}, Timeout: 5 * time.Second}
	get := func(url string) string {
		for end := time.Now().Add(45 * time.Second); ; time.Sleep(time.Second) {
			resp, err := plain.Get(url)
			if err == nil {
				b, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				return string(b)
			}
			if time.Now().After(end) {
				return err.Error()
			}
		}
	}
	got := get("http://" + net.JoinHostPort(peerIP, "8000"))
	check("forced DERP: TCP to the peer's tailnet address", got == "peer", got)
	addrs, err := net.DefaultResolver.LookupHost(ctx, peerName)
	check("forced DERP: the system resolver answers the MagicDNS name", err == nil && len(addrs) > 0 && addrs[0] == peerIP, addrs, err)
	got = get("http://" + net.JoinHostPort(peerName, "8000"))
	check("forced DERP: TCP to the peer by MagicDNS name", got == "peer", got)
	check("forced DERP: UDP to the peer", udpEcho(net.JoinHostPort(peerIP, "8001")), peerIP)
	check("forced DERP: ICMP to the peer", icmpEcho(peerIP), peerIP)

	// 2. The script checks the peer side (relay only, the allowed local
	// port, the core's sockets) while this test is still serving.
	marker("derp-ready")
	waitMarker("peer-done", 180*time.Second)

	// 3. Taildrop, both ways, over the relay.
	// The coordination server may still report the peer as offline here
	// (it looks at the last poll): the send is tried anyway, with a
	// warning, and a real failure is retried for a minute.
	marker("want-file")
	drop := st.TaildropDir
	var data []byte
	for end := time.Now().Add(90 * time.Second); time.Now().Before(end); time.Sleep(time.Second) {
		if data, err = os.ReadFile(filepath.Join(drop, "hello.txt")); err == nil && string(data) == "from-peer" {
			break
		}
	}
	check("forced DERP: a file from the peer lands in the Taildrop folder", string(data) == "from-peer", string(data), err)
	var sendErr error
	for end := time.Now().Add(60 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Second) {
		_, sendErr = s.TaildropSend(ctx, "peer", "linker.txt", int64(len("from-linker")), strings.NewReader("from-linker"), false)
		if sendErr == nil {
			break
		}
	}
	check("forced DERP: a file sent to the peer through the Helper", sendErr == nil, sendErr)
	marker("sent-file")
	waitMarker("got-file", 120*time.Second)
}
