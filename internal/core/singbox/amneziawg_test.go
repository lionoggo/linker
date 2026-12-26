package singbox

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/amnezia-vpn/amneziawg-go/v3/conn"
	"github.com/amnezia-vpn/amneziawg-go/v3/device"
	"github.com/amnezia-vpn/amneziawg-go/v3/tun/netstack"
	"github.com/chenhg5/linker/internal/compile"
	box "github.com/sagernet/sing-box"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
	"golang.org/x/crypto/curve25519"
)

type awgKey struct{ priv, pub []byte }

func newAWGKey(t *testing.T) awgKey {
	t.Helper()
	k := awgKey{priv: make([]byte, 32)}
	if _, err := rand.Read(k.priv); err != nil {
		t.Fatal(err)
	}
	k.priv[0] &= 248
	k.priv[31] = k.priv[31]&127 | 64
	pub, err := curve25519.X25519(k.priv, curve25519.Basepoint)
	if err != nil {
		t.Fatal(err)
	}
	k.pub = pub
	return k
}

func b64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }

// awgServer is a real amneziawg-go peer, in this process and in userspace
// (its own netstack): 10.9.0.1 inside, an echo service on port 7 that
// answers each line with "echo: <line>". uapi are its AmneziaWG settings.
func awgServer(t *testing.T, server, client awgKey, uapi string) (port int) {
	t.Helper()
	port, tnet := awgServerNet(t, server, client, uapi)
	l, err := tnet.ListenTCP(&net.TCPAddr{IP: net.IPv4(10, 9, 0, 1), Port: 7})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				r := bufio.NewReader(c)
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					fmt.Fprintf(c, "echo: %s", line)
				}
			}()
		}
	}()
	return port
}

// awgServerNet is the server alone: its port on loopback and its inside
// network (10.9.0.1).
func awgServerNet(t *testing.T, server, client awgKey, uapi string) (port int, tnet *netstack.Net) {
	t.Helper()
	tunDev, tnet, err := netstack.CreateNetTUN([]netip.Addr{netip.MustParseAddr("10.9.0.1")}, nil, 1420)
	if err != nil {
		t.Fatal(err)
	}
	// A free UDP port on loopback for the server's bind.
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port = pc.LocalAddr().(*net.UDPAddr).Port
	pc.Close()
	dev := device.NewDevice(tunDev, conn.NewDefaultBind(), device.NewLogger(device.LogLevelError, "awg-server: "))
	conf := fmt.Sprintf("private_key=%s\nlisten_port=%d\n%spublic_key=%s\nallowed_ip=10.9.0.2/32\n",
		hex.EncodeToString(server.priv), port, uapi, hex.EncodeToString(client.pub))
	if err := dev.IpcSet(conf); err != nil {
		t.Fatalf("server: %v", err)
	}
	if err := dev.Up(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(dev.Close)
	return port, tnet
}

// awgClient is the core with one AmneziaWG line to 127.0.0.1:port.
func awgClient(t *testing.T, client, server awgKey, port int, amnezia string) *box.Box {
	t.Helper()
	conf := fmt.Sprintf(`{"log": {"level": "error"},
	"endpoints": [{"type": %q, "tag": "awg", "address": ["10.9.0.2/32"], "private_key": %q, "mtu": 1380,
		"peers": [{"address": "127.0.0.1", "port": %d, "public_key": %q, "allowed_ips": ["0.0.0.0/0"]}],
		"amnezia": {%s}}],
	"outbounds": [{"type": "direct", "tag": "direct"}]}`, "linker-amneziawg", b64(client.priv), port, b64(server.pub), amnezia)
	ctx, cancel := context.WithCancel(New().baseContext())
	t.Cleanup(cancel)
	opts, err := parse(ctx, []byte(conf))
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

// echo dials 10.9.0.1:7 through the line and checks one answer.
func echo(b *box.Box, wait time.Duration) error {
	ep, ok := b.Endpoint().Get("awg")
	if !ok {
		return fmt.Errorf("no endpoint")
	}
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	c, err := ep.DialContext(ctx, N.NetworkTCP, M.ParseSocksaddrHostPort("10.9.0.1", 7))
	if err != nil {
		return err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(wait))
	if _, err := fmt.Fprintf(c, "hello\n"); err != nil {
		return err
	}
	line, err := bufio.NewReader(c).ReadString('\n')
	if err != nil {
		return err
	}
	if line != "echo: hello\n" {
		return fmt.Errorf("answer %q", line)
	}
	return nil
}

// Each AmneziaWG version's settings, the same on the core and on a real
// amneziawg-go server: a TCP connection goes through the tunnel.
func TestAmneziaWGConnectsToAmneziaWGGo(t *testing.T) {
	hpk := make([]byte, 32)
	_, _ = rand.Read(hpk)
	hpkB64, hpkHex := b64(hpk), hex.EncodeToString(hpk)
	for _, c := range []struct{ name, server, client string }{
		{"plain WireGuard", "", ``},
		{"1.0",
			"jc=4\njmin=40\njmax=70\ns1=52\ns2=39\nh1=1307406231\nh2=849390193\nh3=1975549003\nh4=530617155\n",
			`"jc": 4, "jmin": 40, "jmax": 70, "s1": 52, "s2": 39, "h1": "1307406231", "h2": "849390193", "h3": "1975549003", "h4": "530617155"`},
		{"1.5 signature packets",
			"jc=3\njmin=10\njmax=50\ns1=15\ns2=18\nh1=11\nh2=22\nh3=33\nh4=44\ni1=<b 0xc2000000011122><r 16><t>\ni2=<rc 8><rd 4>\n",
			`"jc": 3, "jmin": 10, "jmax": 50, "s1": 15, "s2": 18, "h1": "11", "h2": "22", "h3": "33", "h4": "44", "i1": "<b 0xc2000000011122><r 16><t>", "i2": "<rc 8><rd 4>"`},
		{"2.0",
			"jc=5\njmin=50\njmax=1000\ns1=30\ns2=40\ns3=20\ns4=16\nh1=1020000000-1029999999\nh2=2020000000-2029999999\nh3=3020000000-3029999999\nh4=4020000000-4029999999\n",
			`"jc": 5, "jmin": 50, "jmax": 1000, "s1": 30, "s2": 40, "s3": 20, "s4": 16, "h1": "1020000000-1029999999", "h2": "2020000000-2029999999", "h3": "3020000000-3029999999", "h4": "4020000000-4029999999"`},
		{"3.1",
			"jc=4\njmin=40\njmax=70\ns1=24\ns2=24\ns3=24\ns4=24\nh1=100-200\nh2=300-400\nh3=500-600\nh4=700-800\nheader_protection_key=" + hpkHex + "\ncontent_padding_addition=0-32\nrandom_trailers=true\n",
			`"jc": 4, "jmin": 40, "jmax": 70, "s1": 24, "s2": 24, "s3": 24, "s4": 24, "h1": "100-200", "h2": "300-400", "h3": "500-600", "h4": "700-800", "header_protection_key": "` + hpkB64 + `", "content_padding_addition": "0-32", "random_trailers": true, "rekey_timeout": "4-6"`},
	} {
		t.Run(c.name, func(t *testing.T) {
			server, client := newAWGKey(t), newAWGKey(t)
			port := awgServer(t, server, client, c.server)
			b := awgClient(t, client, server, port, c.client)
			if err := echo(b, 10*time.Second); err != nil {
				t.Fatalf("through the tunnel: %v", err)
			}
		})
	}
}

// The settings are really used: a core without them gets no answer from
// an AmneziaWG server, nor one with other message types.
func TestAmneziaWGSettingsMustMatchTheServer(t *testing.T) {
	serverConf := "jc=4\njmin=40\njmax=70\ns1=52\ns2=39\nh1=1307406231\nh2=849390193\nh3=1975549003\nh4=530617155\n"
	for name, client := range map[string]string{
		"plain WireGuard":  ``,
		"other H1":         `"jc": 4, "jmin": 40, "jmax": 70, "s1": 52, "s2": 39, "h1": "1307406232", "h2": "849390193", "h3": "1975549003", "h4": "530617155"`,
		"other S1 padding": `"jc": 4, "jmin": 40, "jmax": 70, "s1": 51, "s2": 39, "h1": "1307406231", "h2": "849390193", "h3": "1975549003", "h4": "530617155"`,
	} {
		t.Run(name, func(t *testing.T) {
			server, ck := newAWGKey(t), newAWGKey(t)
			port := awgServer(t, server, ck, serverConf)
			b := awgClient(t, ck, server, port, client)
			if err := echo(b, 3*time.Second); err == nil {
				t.Fatal("connected with settings the server does not use")
			}
		})
	}
}

func TestAmneziaOptionsUAPI(t *testing.T) {
	lines, err := amneziaOptions{Jc: 4, S1: 0, H1: "5-10", I1: "<r 2>", RandomTrailers: true}.uapi()
	if err != nil || strings.Join(lines, ";") != "jc=4;h1=5-10;i1=<r 2>;random_trailers=true" {
		t.Errorf("uapi: %q %v", lines, err)
	}
	for name, o := range map[string]amneziaOptions{
		"line break in I1": {I1: "<r 2>\nprivate_key=00"},
		"short key":        {HeaderProtectionKey: b64([]byte("short"))},
	} {
		if _, err := o.uapi(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// A profile's AmneziaWG line, through the compiler, connects to a real
// amneziawg-go server.
func TestAmneziaWGLineFromProfile(t *testing.T) {
	server, client := newAWGKey(t), newAWGKey(t)
	port := awgServer(t, server, client, "jc=3\njmin=10\njmax=50\ns1=15\ns2=68\ns3=20\ns4=10\nh1=1020-1040\nh2=2020-2040\nh3=3020-3040\nh4=4020-4040\ni1=<b 0xc2000000><r 8>\n")
	y := fmt.Sprintf(`mode: rule
listen: 127.0.0.1:%d
proxies:
  - {name: AWG, type: wireguard, server: 127.0.0.1, port: %d, wireguard: {private_key: %q, local_address: [10.9.0.2/32], mtu: 1380, peers: [{public_key: %q, allowed_ips: [0.0.0.0/0]}],
      amnezia: {jc: 3, jmin: 10, jmax: 50, s1: 15, s2: 68, s3: 20, s4: 10, h1: "1020-1040", h2: "2020-2040", h3: "3020-3040", h4: "4020-4040", i1: "<b 0xc2000000><r 8>"}}}
groups:
  - {name: P, type: select, proxies: [AWG]}
rules:
  - MATCH,P
`, freePort(t), port, b64(client.priv), b64(server.pub))
	cfg := compileProfile(t, y, compile.Options{})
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
	ep, ok := b.Endpoint().Get("AWG")
	if !ok {
		t.Fatal("no AWG endpoint")
	}
	c, err := ep.DialContext(ctx, N.NetworkTCP, M.ParseSocksaddrHostPort("10.9.0.1", 7))
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	fmt.Fprintf(c, "via profile\n")
	if line, err := bufio.NewReader(c).ReadString('\n'); err != nil || line != "echo: via profile\n" {
		t.Fatalf("answer %q %v", line, err)
	}
}
