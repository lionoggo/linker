package singbox

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	box "github.com/sagernet/sing-box"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"

	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/core"
)

// startBox starts a raw sing-box config in this core's context.
func startBox(t *testing.T, cfg []byte) *box.Box {
	t.Helper()
	ctx, cancel := context.WithCancel(New().baseContext())
	t.Cleanup(cancel)
	opts, err := parse(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	b, err := box.New(box.Options{Options: opts, Context: ctx})
	if err != nil {
		t.Fatal(err)
	}
	if err := b.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	return b
}

// A plain WireGuard line as Android compiles it (the AmneziaWG endpoint
// with every setting off) talks to a WireGuard server: sing-box's own
// endpoint, on its wireguard-go, as the server.
func TestAndroidWireGuardLineTalksToWireGuard(t *testing.T) {
	echoLn, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = echoLn.Close() })
	go func() {
		for {
			c, err := echoLn.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				line, _ := bufio.NewReader(c).ReadString('\n')
				_, _ = io.WriteString(c, "echo: "+line)
			}()
		}
	}()
	udp, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := udp.LocalAddr().(*net.UDPAddr).Port
	_ = udp.Close()

	serverPriv, serverPub := wgKey(t)
	clientPriv, clientPub := wgKey(t)
	startBox(t, []byte(fmt.Sprintf(`{"log": {"level": "error"},
	"endpoints": [{"type": "wireguard", "tag": "server", "address": ["10.9.0.1/32"], "private_key": %q, "listen_port": %d,
		"peers": [{"public_key": %q, "allowed_ips": ["10.9.0.2/32"]}]}],
	"outbounds": [{"type": "direct", "tag": "direct"}],
	"route": {"rules": [{"action": "route-options", "override_address": "127.0.0.1"}], "final": "direct"}}`, serverPriv, port, clientPub)))

	cfg := compileProfile(t, fmt.Sprintf(`mode: rule
proxies:
  - {name: WG, type: wireguard, server: 127.0.0.1, port: %d, wireguard: {private_key: %q, local_address: [10.9.0.2/32], peers: [{public_key: %q, allowed_ips: [0.0.0.0/0]}]}}
groups:
  - {name: P, type: select, proxies: [WG]}
rules:
  - MATCH,P
`, port, clientPriv, serverPub), compile.Options{Platform: compile.PlatformAndroid})
	var m map[string]any
	if err := json.Unmarshal(cfg, &m); err != nil {
		t.Fatal(err)
	}
	if eps, _ := m["endpoints"].([]any); len(eps) != 1 || eps[0].(map[string]any)["type"] != core.TypeAmneziaWG {
		t.Fatalf("Android endpoints: %v", m["endpoints"])
	}
	// The phone's TUN inbound cannot open here, and only the line is under test.
	delete(m, "inbounds")
	cfg, err = json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	b := startBox(t, cfg)
	ep, ok := b.Endpoint().Get("WG")
	if !ok {
		t.Fatal("no WG endpoint")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	addr := echoLn.Addr().(*net.TCPAddr)
	// A loopback destination inside the tunnel is a martian packet to the
	// server's stack: dial a documentation address, which the server's
	// router sends to the local echo.
	c, err := ep.DialContext(ctx, N.NetworkTCP, M.ParseSocksaddrHostPort("192.0.2.10", uint16(addr.Port)))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	_, _ = io.WriteString(c, "android\n")
	if line, err := bufio.NewReader(c).ReadString('\n'); err != nil || strings.TrimSpace(line) != "echo: android" {
		t.Fatalf("answer %q %v", line, err)
	}
}
