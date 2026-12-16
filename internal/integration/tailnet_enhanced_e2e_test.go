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
	"syscall"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/core/dual"
	"github.com/chenhg5/linker/internal/core/remote"
	"github.com/chenhg5/linker/internal/core/singbox"
	"github.com/chenhg5/linker/internal/daemon"
	"github.com/chenhg5/linker/internal/secretstore"
	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"
)

// TestTailnetEnhancedEndToEnd drives the tailnet in enhanced mode against
// a real tailnet (scripts/tailscale-e2e, phase 3): the core in a Linker
// Helper running as root (LINKER_HELPER_SOCKET), this test as its owner,
// a TUN interface, and the system resolver pointed into it. It checks
// that ordinary connections (no proxy) reach the peer by address and
// MagicDNS name over TCP, UDP and ICMP, that the node stays one node
// across enhanced -> normal -> enhanced, and Taildrop in enhanced mode:
// received files end up in the Taildrop folder, owned by this user, with
// nothing left in the Helper. One PASS or FAIL line per check goes to
// $LINKER_TAILNET_ENHANCED_E2E/results; the script sends the file when
// asked (want-file) and fetches the one sent (sent-file).
func TestTailnetEnhancedEndToEnd(t *testing.T) {
	shared := os.Getenv("LINKER_TAILNET_ENHANCED_E2E")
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
	home := filepath.Join(os.Getenv("HOME"), "linker")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	y := fmt.Sprintf(`
mode: rule
listen: 127.0.0.1:17890
tun: true
dns:
  direct: ["udp://127.0.0.11"]
tailscale:
  control_url: %s
  hostname: linker-enh
rules: ["MATCH,DIRECT"]
`, os.Getenv("LINKER_TAILNET_CONTROL"))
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

	// 1. Enhanced mode: the core runs in the Helper; log in there.
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	check("enhanced mode: the core runs in the Linker Helper", both.Remoted())
	if _, err := s.TailscaleLogin(ctx, api.TailscaleLogin{AuthKey: os.Getenv("LINKER_TAILNET_AUTHKEY")}); err != nil {
		t.Fatal(err)
	}
	st := waitFor(90*time.Second, func(st api.TailscaleStatus) bool { return up(st) && st.Joined && !st.KeySaved })
	if !check("enhanced: logged in; the identity is back with the daemon, the key deleted", up(st) && st.Joined && !st.KeySaved, st.State, st.Joined, st.KeySaved) {
		return
	}
	selfID := st.Self.ID
	var peerIP, peerName string
	for _, p := range st.Peers {
		if p.Name() == "peer" && len(p.IPs) > 0 {
			peerIP, peerName = p.IPs[0], p.DNSName
		}
	}
	peerName = strings.TrimSuffix(peerName, ".")
	if !check("the peer is listed", peerIP != "" && peerName != "", st.Peers) {
		return
	}

	// 2. Ordinary connections, no proxy: through the TUN interface.
	plain := &http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}, Timeout: 5 * time.Second}
	get := func(url string) string {
		for end := time.Now().Add(30 * time.Second); ; time.Sleep(time.Second) {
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
	check("TCP to the peer's tailnet address without a proxy", got == "peer", got)
	addrs, err := net.DefaultResolver.LookupHost(ctx, peerName)
	check("the system resolver answers the MagicDNS name", err == nil && len(addrs) > 0 && addrs[0] == peerIP, addrs, err)
	got = get("http://" + net.JoinHostPort(peerName, "8000"))
	check("TCP to the peer by MagicDNS name without a proxy", got == "peer", got)
	check("UDP to the peer", udpEcho(net.JoinHostPort(peerIP, "8001")), peerIP)
	check("ICMP to the peer", icmpEcho(peerIP), peerIP)

	// 3. Taildrop: files land in the Taildrop folder, as this user.
	if err := os.WriteFile(filepath.Join(shared, "want-file"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	drop := st.TaildropDir
	var data []byte
	for end := time.Now().Add(120 * time.Second); time.Now().Before(end); time.Sleep(time.Second) {
		if data, err = os.ReadFile(filepath.Join(drop, "hello.txt")); err == nil && string(data) == "from-peer" {
			break
		}
	}
	check("enhanced: a file from the peer lands in the Taildrop folder", string(data) == "from-peer", string(data), err)
	fi, err := os.Stat(filepath.Join(drop, "hello.txt"))
	owned := err == nil && int(fi.Sys().(*syscall.Stat_t).Uid) == os.Getuid() && fi.Mode().Perm()&0o077 == 0
	check("enhanced: the file belongs to this user, not to root", owned, fi, err)
	in, err := both.Helper().(core.Taildrop).TaildropInbox(ctx)
	check("enhanced: nothing is left in the Helper's inbox", err == nil && len(in.Files) == 0, in, err)
	list, err := s.Taildrop(ctx)
	check("enhanced: the file is listed", err == nil && len(list.Files) > 0 && list.Files[0].Name == "hello.txt", list, err)
	_, err = s.TaildropSend(ctx, "peer", "linker.txt", int64(len("from-linker")), strings.NewReader("from-linker"), false)
	check("enhanced: a file sent to the peer through the Helper", err == nil, err)
	_ = os.WriteFile(filepath.Join(shared, "sent-file"), nil, 0o644)
	for end := time.Now().Add(90 * time.Second); time.Now().Before(end); time.Sleep(time.Second) {
		if _, err := os.Stat(filepath.Join(shared, "got-file")); err == nil {
			break
		}
	}

	// 4. One node across modes: enhanced -> normal -> enhanced.
	if _, err := s.SetTUN(api.TUNRequest{Enabled: false}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	st = waitFor(90*time.Second, up)
	check("normal mode: the core runs in Linker", !both.Remoted())
	check("enhanced -> normal: the same node", up(st) && st.Self.ID == selfID, st.Self, selfID)
	if _, err := s.SetTUN(api.TUNRequest{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	st = waitFor(90*time.Second, up)
	check("normal -> enhanced: the same node", both.Remoted() && up(st) && st.Self.ID == selfID, st.Self, selfID)
	got = get("http://" + net.JoinHostPort(peerName, "8000"))
	check("enhanced again: the peer by name", got == "peer", got)
	_ = os.WriteFile(filepath.Join(shared, "count-nodes"), nil, 0o644)
	for end := time.Now().Add(60 * time.Second); time.Now().Before(end); time.Sleep(time.Second) {
		if _, err := os.Stat(filepath.Join(shared, "done")); err == nil {
			break
		}
	}
}

// udpEcho reports whether a datagram to addr comes back.
func udpEcho(addr string) bool {
	for i := 0; i < 10; i++ {
		c, err := net.Dial("udp", addr)
		if err != nil {
			return false
		}
		_ = c.SetDeadline(time.Now().Add(2 * time.Second))
		_, _ = c.Write([]byte("ping"))
		b := make([]byte, 16)
		n, err := c.Read(b)
		c.Close()
		if err == nil && string(b[:n]) == "ping" {
			return true
		}
	}
	return false
}

// icmpEcho reports whether an echo request to ip is answered (an
// unprivileged ICMP socket: net.ipv4.ping_group_range).
func icmpEcho(ip string) bool {
	c, err := icmp.ListenPacket("udp4", "0.0.0.0")
	if err != nil {
		return false
	}
	defer c.Close()
	dst := &net.UDPAddr{IP: net.ParseIP(ip)}
	for seq := 1; seq <= 10; seq++ {
		m := icmp.Message{Type: ipv4.ICMPTypeEcho, Body: &icmp.Echo{ID: 1, Seq: seq, Data: []byte("linker")}}
		b, _ := m.Marshal(nil)
		if _, err := c.WriteTo(b, dst); err != nil {
			return false
		}
		_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
		buf := make([]byte, 1500)
		n, _, err := c.ReadFrom(buf)
		if err != nil {
			continue
		}
		if r, err := icmp.ParseMessage(1, buf[:n]); err == nil && r.Type == ipv4.ICMPTypeEchoReply {
			return true
		}
	}
	return false
}
