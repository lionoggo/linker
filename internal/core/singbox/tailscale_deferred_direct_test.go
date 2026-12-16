package singbox

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/outbound"
	"github.com/sagernet/sing-box/log"
	N "github.com/sagernet/sing/common/network"
	"github.com/sagernet/sing/service"

	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/core"
)

func TestDeferredDirectPolicyAfterRouteSelection(t *testing.T) {
	for _, fakeIP := range []bool{false, true} {
		t.Run(fmt.Sprintf("fake-ip=%v", fakeIP), func(t *testing.T) {
			testDeferredDirectPolicyAfterRouteSelection(t, fakeIP)
		})
	}
}

func testDeferredDirectPolicyAfterRouteSelection(t *testing.T, fakeIP bool) {
	t.Helper()
	direct := dnsStub(t, "127.0.0.2") // deliberately cannot reach either local server
	corp := dnsStub(t, "127.0.0.1")
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "policy answer kept the selected route")
	}))
	defer web.Close()
	echo, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	_ = echo.SetDeadline(time.Now().Add(8 * time.Second))
	done := make(chan error, 1)
	go func() {
		b := make([]byte, 1024)
		n, peer, err := echo.ReadFrom(b)
		if err == nil {
			_, err = echo.WriteTo(b[:n], peer)
		}
		done <- err
	}()
	proxyPort := freePort(t)
	cfg := compileProfile(t, fmt.Sprintf(`
listen: 127.0.0.1:%d
tun: %t
tun_preserve_tailscale: true
dns:
  direct: ["%s"]
  policy: [{match: corp.test, server: "%s"}]
rules:
  - DOMAIN,blocked.corp.test,REJECT
  - NOT,((IP-CIDR,127.0.0.0/8,no-resolve)),DIRECT
  - MATCH,REJECT
`, proxyPort, fakeIP, direct, corp), compile.Options{Platform: compile.PlatformDarwin})
	if fakeIP {
		cfg = withoutTUN(t, cfg)
	}
	c := New()
	if err := c.Check(cfg); err != nil {
		t.Fatalf("validate deferred outbound config: %v", err)
	}
	if err := c.Start(cfg); err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	port := mustPort(t, web.URL)
	if _, err := get(t, proxyPort, fmt.Sprintf("http://blocked.corp.test:%d/", port)); err == nil {
		t.Fatal("deferred resolution bypassed an earlier reject")
	}
	body, err := get(t, proxyPort, fmt.Sprintf("http://tcp.corp.test:%d/", port))
	if err != nil || body != "policy answer kept the selected route" {
		t.Fatalf("DNS answer must dial loopback without reopening NOT: %q, %v", body, err)
	}
	socksUDPRoundTrip(t, proxyPort, "udp.corp.test", uint16(echo.LocalAddr().(*net.UDPAddr).Port))
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	connection := waitConn(t, c, "udp.corp.test", func(conn core.Connection) bool { return conn.DestIP != "" })
	if connection.DestIP != "127.0.0.1" || connection.Network != "udp" ||
		len(connection.Chain) != 1 || connection.Chain[0] != "DIRECT" {
		t.Fatalf("deferred ordinary UDP history changed: %+v", connection)
	}
	for _, record := range append(c.totals.Connections(), c.totals.ClosedConnections()...) {
		if record.ID.String() == connection.ID {
			if record.OutboundType != compile.TypeTailscaleDirect {
				t.Fatalf("real UDP request did not select the deferred outbound: %q", record.OutboundType)
			}
			return
		}
	}
	t.Fatal("deferred UDP tracker not found")
}

type deferredDNSStub struct {
	adapter.DNSRouter
	lookup func(context.Context, string, adapter.DNSQueryOptions) ([]netip.Addr, error)
}

func (s deferredDNSStub) Lookup(ctx context.Context, name string, options adapter.DNSQueryOptions) ([]netip.Addr, error) {
	return s.lookup(ctx, name, options)
}

type deferredTransportStub struct {
	adapter.DNSTransport
	kind string
}

func (t deferredTransportStub) Type() string { return t.kind }

type deferredTransports struct {
	adapter.DNSTransportManager
	next adapter.DNSTransport
}

func (t deferredTransports) Transport(tag string) (adapter.DNSTransport, bool) {
	return t.next, tag == compile.TagDNSDirect
}

func TestDeferredDirectDispatchKeepsProtectedCandidates(t *testing.T) {
	public, tailIP := netip.MustParseAddr("203.0.113.10"), netip.MustParseAddr("100.70.0.1")
	for _, network := range []string{"tcp", "udp"} {
		t.Run(network, func(t *testing.T) {
			ctx, md, bound, direct := mixedRouteContext(t, network, nil)
			destination := md.Destination
			selected := &deferredTailscaleDirect{tailscaleDirect: bound, resolve: compile.TailscaleResolveDirect}
			md.OutboundChain[0] = selected
			ctx = service.ContextWith[adapter.OutboundManager](ctx, &mixedDirectManager{direct: direct, tail: selected})
			ctx = service.ContextWith[adapter.DNSTransportManager](ctx, deferredTransports{next: deferredTransportStub{kind: compile.TypeTailscaleDNS}})
			calls := 0
			answers := []netip.Addr{tailIP}
			ctx = service.ContextWith[adapter.DNSRouter](ctx, deferredDNSStub{lookup: func(_ context.Context, host string, options adapter.DNSQueryOptions) ([]netip.Addr, error) {
				calls++
				if host != destination.Fqdn || options.Transport == nil || options.Transport.Type() != compile.TypeTailscaleDNS ||
					!options.DisableCache || !options.DisableOptimisticCache {
					t.Fatalf("default Quad100 lookup lacks scoped bypass: %q / %+v", host, options)
				}
				return answers, nil
			}})
			run := func(wantPublic bool) {
				t.Helper()
				resolved, addresses, _, err := selected.resolveRoute(ctx, network, destination, nil)
				if err != nil || len(md.DestinationAddresses) != 0 {
					t.Fatalf("resolution changed route metadata or failed: %v", err)
				}
				direct.metadata = adapter.ContextFrom(resolved)
				d := &mixedCandidateDialer{outbound: bound, bindFail: true}
				if network == "tcp" {
					conn, err := N.DialSerial(resolved, d, network, destination, addresses)
					if (err == nil) != wantPublic || wantPublic && conn != direct.conn {
						t.Fatalf("TCP candidate result: %v, %v", conn, err)
					}
				} else {
					conn, ip, err := N.ListenSerial(resolved, d, destination, addresses)
					if (err == nil) != wantPublic || wantPublic && (conn == nil || ip != public) {
						t.Fatalf("UDP candidate result: %v, %v, %v", conn, ip, err)
					}
				}
				if len(d.bound) != 1 || d.bound[0] != tailIP {
					t.Fatalf("expected one strict binding attempt, got %v", d.bound)
				}
			}
			run(false)
			if len(direct.calls) != 0 {
				t.Fatalf("failed tailnet address went unbound: %v", direct.calls)
			}
			answers = []netip.Addr{tailIP, public}
			run(true)
			if calls != 2 || len(direct.calls) != 1 || direct.calls[0].Addr != public {
				t.Fatalf("mixed candidate dispatch: lookups=%d, ordinary=%v", calls, direct.calls)
			}
		})
	}
}

func TestDeferredDirectDoesNotResolveUnselectedRoutes(t *testing.T) {
	ctx, md, bound, direct := mixedRouteContext(t, "tcp", nil)
	selected := &deferredTailscaleDirect{tailscaleDirect: bound, resolve: compile.TailscaleResolvePolicy}
	ctx = service.ContextWith[adapter.OutboundManager](ctx, &mixedDirectManager{direct: direct, tail: selected})
	ctx = service.ContextWith[adapter.DNSRouter](ctx, deferredDNSStub{lookup: func(context.Context, string, adapter.DNSQueryOptions) ([]netip.Addr, error) {
		t.Fatal("DNS called for an unselected or already resolved route")
		return nil, errors.New("unexpected DNS lookup")
	}})
	if _, _, _, err := selected.resolveRoute(ctx, "tcp", md.Destination, nil); err == nil {
		t.Fatal("accepted a different outbound")
	}
	md.OutboundChain[0] = selected
	if _, _, _, err := selected.resolveRoute(ctx, "tcp", md.Destination, []netip.Addr{netip.MustParseAddr("127.0.0.1")}); err == nil {
		t.Fatal("accepted an already-resolved destination")
	}
}

func TestOldHelperRejectsDeferredOptions(t *testing.T) {
	ctx := boxContext(context.Background(), nil)
	registry := service.FromContext[adapter.OutboundRegistry](ctx).(*outbound.Registry)
	// The installed 2ec8d30 Helper registered the same type with no options.
	type oldOptions struct{}
	outbound.Register[oldOptions](registry, compile.TypeTailscaleDirect,
		func(context.Context, adapter.Router, log.ContextLogger, string, oldOptions) (adapter.Outbound, error) {
			return nil, errors.New("must reject the unsupported option before creating an outbound")
		})
	cfg := compileProfile(t, `
tun_preserve_tailscale: true
rules: ['NOT,((IP-CIDR,10.0.0.0/8,no-resolve)),DIRECT', 'MATCH,DIRECT']
`, compile.Options{Platform: compile.PlatformDarwin})
	if _, err := parse(ctx, cfg); err == nil || !strings.Contains(err.Error(), `unknown field "resolve"`) {
		t.Fatalf("incompatible Helper options should fail without fallback: %v", err)
	}
}
