package singbox

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"runtime"
	"testing"
	"time"

	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"

	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/profile"
)

// IPv6 off in enhanced mode (#359): the TUN checks each new connection
// before its stack answers the handshake (sing-box's pre-match). A TCP
// connection to public IPv6 must be refused there, so the app gets a
// reset to its SYN and falls back to IPv4 at once, instead of a handshake
// that succeeds and a reset on the first data. Private and ULA IPv6, and
// IPv4, go on to the rules as before; IPv6 on refuses nothing.
func TestIPv6OffRefusedBeforeHandshake(t *testing.T) {
	for _, c := range []struct {
		name, y string
		opt     compile.Options
	}{
		{"tun", "tun: true\n", compile.Options{TUNDNS: "127.0.0.1:53"}},
		{"tun gvisor", "tun: true\ntun_stack: gvisor\n", compile.Options{TUNDNS: "127.0.0.1:53"}},
		{"gateway", "gateway: {enabled: true, interfaces: [br-lan], exclude_mac: [\"aa:bb:cc:dd:ee:ff\"]}\n", compile.Options{}},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.name == "gateway" && runtime.GOOS != "linux" {
				// sing-box accepts auto_redirect on Linux only, and the
				// gateway is for Linux routers; internal/compile checks
				// its rules on every platform.
				t.Skip("the router gateway is Linux only")
			}
			pre, closed := preMatcher(t, c.y+"ipv6: false\n", c.opt)
			for _, k := range []struct {
				network, dst string
				want         adapter.PreMatchAction
			}{
				{N.NetworkTCP, "[2408:8000::1]:443", adapter.PreMatchReject}, // a public CDN address (WeChat's HTTPDNS)
				{N.NetworkTCP, "[2001:db8::1]:80", adapter.PreMatchReject},
				{N.NetworkUDP, "[2408:8000::1]:443", adapter.PreMatchReject},       // QUIC
				{N.NetworkTCP, "[fd7a:115c:a1e0::1]:22", adapter.PreMatchContinue}, // a tailnet
				{N.NetworkTCP, "[fe80::1]:80", adapter.PreMatchContinue},
				{N.NetworkTCP, "[fd00::5]:445", adapter.PreMatchContinue}, // ULA, the LAN
				{N.NetworkTCP, "1.1.1.1:443", adapter.PreMatchContinue},
			} {
				if got := pre(k.network, k.dst); got != k.want {
					t.Errorf("%s %s: pre-match %v, want %v", k.network, k.dst, got, k.want)
				}
			}
			// The refusals are requests: refused, "IPv6 is off". The app
			// retrying the same address at once adds nothing.
			pre(N.NetworkTCP, "[2408:8000::1]:443")
			got, _ := closed.since(0)
			if len(got) != 3 {
				t.Fatalf("%d refused requests, want 3 (one per refused target): %+v", len(got), got)
			}
			r := got[0]
			if r.DestIP != "2408:8000::1" || r.DestPort != "443" || r.Network != N.NetworkTCP || r.ErrorCode != core.ReasonConnIPv6Off ||
				r.Error != "IPv6 is off" || len(r.Chain) != 1 || r.Chain[0] != core.PolicyReject || r.Rule == "" ||
				r.Inbound != "tun/"+compile.TagTUNIn || r.Start.IsZero() || r.End.IsZero() {
				t.Fatalf("refused request %+v", r)
			}
		})
	}
	t.Run("ipv6 on", func(t *testing.T) {
		pre, closed := preMatcher(t, "tun: true\nipv6: true\n", compile.Options{TUNDNS: "127.0.0.1:53"})
		if got := pre(N.NetworkTCP, "[2408:8000::1]:443"); got == adapter.PreMatchReject {
			t.Fatal("IPv6 on: public IPv6 refused")
		}
		if got, _ := closed.since(0); len(got) != 0 {
			t.Fatalf("IPv6 on: refusals recorded %+v", got)
		}
	})
}

// A refusal repeated within refusedRepeat is recorded once; after it, or
// to another target, again.
func TestRefusedRepeat(t *testing.T) {
	l := newClosedLog()
	c := core.Connection{Network: "tcp", DestIP: "2408:8000::1", DestPort: "443", Process: "WeChat.exe"}
	t0 := time.Now()
	l.refused(c, t0)
	l.refused(c, t0.Add(refusedRepeat/2))
	d := c
	d.DestPort = "80"
	l.refused(d, t0.Add(refusedRepeat/2))
	l.refused(c, t0.Add(refusedRepeat))
	if got, _ := l.since(0); len(got) != 3 {
		t.Fatalf("%d recorded, want 3", len(got))
	}
}

// preMatcher builds the router of the compiled profile (without starting
// it: no TUN is opened), with the refusals recorded as Start does, and
// returns its pre-match verdict for a new connection arriving on the TUN.
func preMatcher(t *testing.T, y string, opt compile.Options) (func(network, dst string) adapter.PreMatchAction, *closedLog) {
	t.Helper()
	b, opts := unstartedBox(t, y, opt)
	closed := newClosedLog()
	recordRefusals(b.Router().Rules(), ipv6OffRules(opts), closed, nil)
	return func(network, dst string) adapter.PreMatchAction {
		return preMatch(b, compile.TagTUNIn, C.TypeTun, network, "[fdfe:dcba:9876::2]:50000", dst)
	}, closed
}

// unstartedBox is the core built, not started, for a small profile with y
// added: its rules can be checked without listening anywhere.
func unstartedBox(t *testing.T, y string, opt compile.Options) (*box.Box, option.Options) {
	t.Helper()
	p, err := profile.Parse([]byte("mode: rule\nproxies:\n  - {name: hk, type: socks, server: 10.0.0.1, port: 1080}\ngroups:\n  - {name: Proxy, type: select, proxies: [hk]}\n" + y + "rules: [\"DOMAIN-SUFFIX,cn,DIRECT\", \"MATCH,Proxy\"]\n"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := compile.SingBox(r, opt)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(New().baseContext())
	t.Cleanup(cancel)
	opts, err := parse(ctx, res.JSON())
	if err != nil {
		t.Fatal(err)
	}
	b, err := box.New(box.Options{Options: opts, Context: ctx})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	return b, opts
}

// preMatch is the core's verdict, before the handshake, on a connection
// that came in on inbound from src.
func preMatch(b *box.Box, inbound, inboundType, network, src, dst string) adapter.PreMatchAction {
	return b.Router().PreMatch(adapter.InboundContext{
		Inbound:     inbound,
		InboundType: inboundType,
		Network:     network,
		Source:      M.SocksaddrFromNetIP(netip.MustParseAddrPort(src)),
		Destination: M.SocksaddrFromNetIP(netip.MustParseAddrPort(dst)),
	}, nil).Action
}

// A running core records what IPv6 off refuses among its closed
// connections (Start installs the recorder), here through the proxy port;
// a connection to IPv4 is not affected.
func TestIPv6OffRefusalIsARequest(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	defer backend.Close()
	mixed := freePort(t)
	cfg := compileProfile(t, fmt.Sprintf("mode: rule\nlisten: 127.0.0.1:%d\nipv6: false\ndns: {remote: [], direct: [system]}\nrules: [\"MATCH,DIRECT\"]\n", mixed), compile.Options{})
	c := New()
	if err := c.Start(cfg); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer c.Stop()
	if _, err := get(t, mixed, "http://[2408:8000::1]:80/"); err == nil {
		t.Fatal("public IPv6 reached")
	}
	if body, err := get(t, mixed, backend.URL); err != nil || body != "ok" {
		t.Fatalf("IPv4: %q %v", body, err)
	}
	var refused []core.Connection
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		got, _, err := c.ClosedConnections(0)
		if err != nil {
			t.Fatal(err)
		}
		refused = refused[:0]
		for _, r := range got {
			if r.ErrorCode == core.ReasonConnIPv6Off {
				refused = append(refused, r)
			}
		}
		if len(refused) > 0 {
			break
		}
	}
	if len(refused) != 1 || refused[0].DestIP != "2408:8000::1" || refused[0].DestPort != "80" || refused[0].Inbound == "" {
		t.Fatalf("refused requests %+v", refused)
	}
}
