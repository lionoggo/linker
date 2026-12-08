package singbox

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/miekg/dns"
	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter"
	boxdns "github.com/sagernet/sing-box/dns"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing/service"

	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/netaudit"
)

func TestTailscaleDNSInterfaceValidation(t *testing.T) {
	base := net.Interface{Name: "utun7", Index: 7, Flags: net.FlagUp}
	tail := []netip.Prefix{netip.MustParsePrefix("100.80.0.1/32")}
	for _, tc := range []struct {
		name      string
		iface     net.Interface
		addresses []netip.Prefix
		resolvers []netaudit.Resolver
		ok        bool
	}{
		{"tailnet", base, tail, nil, true},
		{"ipv6", base, []netip.Prefix{netip.MustParsePrefix("fd7a:115c:a1e0::1/128")}, nil, true},
		{"physical", net.Interface{Name: "en14", Index: 14, Flags: net.FlagUp}, tail, nil, false},
		{"down", net.Interface{Name: "utun7", Index: 7}, tail, nil, false},
		{"other-vpn", base, []netip.Prefix{netip.MustParsePrefix("10.0.0.1/24")}, nil, false},
		{"linker", base, append(append([]netip.Prefix{}, tail...), netip.MustParsePrefix("172.19.0.1/30")), nil, false},
		{"scoped", base, tail, []netaudit.Resolver{{Servers: []string{"100.100.100.100"}, Interface: "utun7"}}, true},
		{"conflict", base, tail, []netaudit.Resolver{{Servers: []string{"100.100.100.100"}, Interface: "utun8"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validateTailscaleDNSInterface(tc.iface.Name, tc.iface, tc.addresses, tc.resolvers)
			if (err == nil) != tc.ok {
				t.Fatalf("validation = %v", err)
			}
		})
	}
	if err := validateTailscaleDNSInterface("utun8", base, tail, nil); err == nil {
		t.Fatal("route/interface mismatch accepted")
	}
}

func testTailscaleDNS(t *testing.T) *tailscaleDNS {
	t.Helper()
	tr, err := newTailscaleDNS(context.Background(), nil, "ts", tailscaleDNSOptions{
		Server: "100.100.100.100", Network: "udp",
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := tr.(*tailscaleDNS)
	t.Cleanup(func() { _ = ts.Close() })
	return ts
}

// Use real local UDP/TCP sockets to test wire behavior without a tailnet.
func TestTailscaleDNSUDPAndTCPRetry(t *testing.T) {
	udp, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	tcp, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	var truncateTCP atomic.Bool
	handler := dns.HandlerFunc(func(w dns.ResponseWriter, q *dns.Msg) {
		r := new(dns.Msg)
		r.SetReply(q)
		if _, ok := w.RemoteAddr().(*net.UDPAddr); ok || truncateTCP.Load() {
			r.Truncated = true
		} else {
			rr, _ := dns.NewRR(q.Question[0].Name + " 60 IN A 100.80.0.9")
			r.Answer = append(r.Answer, rr)
		}
		_ = w.WriteMsg(r)
	})
	u, c := &dns.Server{PacketConn: udp, Handler: handler}, &dns.Server{Listener: tcp, Handler: handler}
	go func() { _ = u.ActivateAndServe() }()
	go func() { _ = c.ActivateAndServe() }()
	t.Cleanup(func() { _ = u.Shutdown(); _ = c.Shutdown() })
	ts := testTailscaleDNS(t)
	ts.dial = func(ctx context.Context, network, address string) (net.Conn, error) {
		calls.Add(1)
		if address != "100.100.100.100:53" {
			t.Errorf("unexpected destination %s", address)
		}
		target := udp.LocalAddr().String()
		if network == "tcp" {
			target = tcp.Addr().String()
		}
		return (&net.Dialer{}).DialContext(ctx, network, target)
	}
	q := new(dns.Msg)
	q.SetQuestion("peer.tail.test.", dns.TypeA)
	r, err := ts.Exchange(context.Background(), q)
	if err != nil || r == nil || len(r.Answer) != 1 || calls.Load() != 2 {
		t.Fatalf("retry: response=%v error=%v dials=%d", r, err, calls.Load())
	}
	ts.network = "tcp"
	if _, err := ts.Exchange(context.Background(), q); err != nil || calls.Load() != 3 {
		t.Fatalf("TCP query: %v, dials=%d", err, calls.Load())
	}
	truncateTCP.Store(true)
	for _, network := range []string{"udp", "tcp"} {
		ts.network = network
		before := calls.Load()
		r, err := ts.Exchange(context.Background(), q)
		wantCalls := int32(1)
		if network == "udp" {
			wantCalls = 2
		}
		if err == nil || r != nil || calls.Load()-before != wantCalls {
			t.Fatalf("%s final truncation: response=%v err=%v dials=%d", network, r, err, calls.Load()-before)
		}
	}
}

func TestTailscaleDNSFailureAndReset(t *testing.T) {
	ts := testTailscaleDNS(t)
	var calls atomic.Int32
	ts.dial = func(context.Context, string, string) (net.Conn, error) {
		calls.Add(1)
		return nil, errors.New("interface unavailable")
	}
	q := new(dns.Msg)
	q.SetQuestion("peer.tail.test.", dns.TypeA)
	if _, err := ts.Exchange(context.Background(), q); err == nil || calls.Load() != 1 {
		t.Fatal("discovery failure must not retry another path")
	}
	started := make(chan struct{})
	ts.dial = func(ctx context.Context, _, _ string) (net.Conn, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	done := make(chan error, 1)
	go func() { _, err := ts.Exchange(context.Background(), q); done <- err }()
	<-started
	ts.Reset()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("reset: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("reset did not cancel an active query")
	}
	_ = ts.Close()
	if _, err := ts.Exchange(context.Background(), q); !errors.Is(err, net.ErrClosed) {
		t.Fatalf("closed transport accepted query: %v", err)
	}
}

func TestTailscaleDNSInvalidResponseAndReadCancellation(t *testing.T) {
	for _, mismatch := range []bool{true, false} {
		t.Run(fmt.Sprint(mismatch), func(t *testing.T) {
			ts := testTailscaleDNS(t)
			ts.network = "tcp"
			queryRead := make(chan struct{})
			serverDone := make(chan struct{})
			ts.dial = func(context.Context, string, string) (net.Conn, error) {
				client, server := net.Pipe()
				go func() {
					defer close(serverDone)
					defer server.Close()
					dc := &dns.Conn{Conn: server}
					q, err := dc.ReadMsg()
					if err != nil {
						return
					}
					close(queryRead)
					if mismatch {
						r := new(dns.Msg)
						r.SetReply(q)
						r.Question[0].Name = "wrong.tail.test."
						_ = dc.WriteMsg(r)
					} else {
						_, _ = dc.ReadMsg() // released when the client is closed
					}
				}()
				return client, nil
			}
			q := new(dns.Msg)
			q.SetQuestion("peer.tail.test.", dns.TypeA)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() { _, err := ts.Exchange(ctx, q); done <- err }()
			<-queryRead
			if !mismatch {
				cancel()
			}
			select {
			case err := <-done:
				if err == nil {
					t.Fatal("invalid response or canceled read succeeded")
				}
			case <-time.After(time.Second):
				t.Fatal("DNS read did not terminate")
			}
			<-serverDone
		})
	}
}

func TestCheckExternalTailscaleDNS(t *testing.T) {
	cfg := compileProfile(t, `
mode: rule
listen: 127.0.0.1:17890
dns:
  direct: [1.1.1.1]
  policy:
    - {match: tail.test, server: tcp://100.100.100.100:5353}
tun_preserve_tailscale: true
groups:
  - {name: Proxy, type: select, proxies: [DIRECT]}
rules:
  - MATCH,Proxy
`, compile.Options{Platform: compile.PlatformDarwin})
	if err := New().Check(cfg); err != nil {
		t.Fatalf("embedded-core config check: %v", err)
	}
}

func TestTailscaleDNSPolicyCacheAndNoFallback(t *testing.T) {
	for _, primary := range []bool{false, true} {
		t.Run(fmt.Sprintf("primary=%t", primary), func(t *testing.T) {
			testTailscaleDNSCache(t, primary)
		})
	}
}

// An IPv4 DNS transport can carry AAAA data. Test positive answers, not
// just NOERROR: a live Quad100 resolver may legitimately return no records.
func TestTailscaleDNSPolicyReturnsAAAA(t *testing.T) {
	const addr = "fd7a:115c:a1e0::9"
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &dns.Server{PacketConn: pc, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, q *dns.Msg) {
		r := new(dns.Msg)
		r.SetReply(q)
		if len(q.Question) == 1 && q.Question[0].Qtype == dns.TypeAAAA {
			r.Answer = []dns.RR{&dns.AAAA{
				Hdr:  dns.RR_Header{Name: q.Question[0].Name, Rrtype: dns.TypeAAAA, Class: dns.ClassINET, Ttl: 60},
				AAAA: net.ParseIP(addr),
			}}
		}
		_ = w.WriteMsg(r)
	})}
	go func() { _ = srv.ActivateAndServe() }()
	t.Cleanup(func() { _ = srv.Shutdown() })

	cfg := compileProfile(t, fmt.Sprintf(`
mode: rule
dns:
  direct: ["udp://%s"]
  policy:
    - {match: tail.test, server: udp://100.100.100.100}
tun_preserve_tailscale: true
groups:
  - {name: Proxy, type: select, proxies: [DIRECT]}
rules:
  - MATCH,Proxy
`, dnsStub(t, "203.0.113.8")), compile.Options{Platform: compile.PlatformDarwin})
	ctx := boxContext(context.Background(), nil)
	registry := service.FromContext[adapter.DNSTransportRegistry](ctx).(namedDNSRegistry).TransportRegistry
	boxdns.RegisterTransport[tailscaleDNSOptions](registry, compile.TypeTailscaleDNS,
		func(ctx context.Context, logger log.ContextLogger, tag string, o tailscaleDNSOptions) (adapter.DNSTransport, error) {
			tr, err := newTailscaleDNS(ctx, logger, tag, o)
			if err != nil {
				return nil, err
			}
			tr.(*tailscaleDNS).dial = func(ctx context.Context, network, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, network, pc.LocalAddr().String())
			}
			return tr, nil
		})
	opts, err := parse(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	// Run just the DNS router; no system listener, TUN, or user profile.
	opts.Inbounds = nil
	opts.Route.AutoDetectInterface = false
	opts.Route.FindProcess = false
	b, err := box.New(box.Options{Options: opts, Context: ctx})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if err := b.Start(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	q := new(dns.Msg)
	q.SetQuestion("peer.tail.test.", dns.TypeAAAA)
	r, err := service.FromContext[adapter.DNSRouter](ctx).Exchange(ctx, q, adapter.DNSQueryOptions{})
	if err != nil || r == nil || r.Rcode != dns.RcodeSuccess || len(r.Answer) != 1 {
		t.Fatalf("protected AAAA query: %v, %v", r, err)
	}
	if rr, ok := r.Answer[0].(*dns.AAAA); !ok || !rr.AAAA.Equal(net.ParseIP(addr)) {
		t.Fatalf("protected AAAA answer: %v, want %s", r.Answer[0], addr)
	}
}

func testTailscaleDNSCache(t *testing.T, primary bool) {
	target := dnsStub(t, "100.80.0.9")
	ordinary, stopOrdinary := startDNSStub(t, "203.0.113.8")
	direct := "udp://" + ordinary
	policy := "    - {match: tail.test, server: udp://100.100.100.100}"
	if primary {
		direct = "udp://100.100.100.100"
		policy = "    - {match: ordinary.test, server: udp://" + ordinary + "}"
	}
	cfg := compileProfile(t, fmt.Sprintf(`
mode: rule
listen: 127.0.0.1:%d
dns:
  direct: [%s]
  policy:
%s
tun_preserve_tailscale: true
groups:
  - {name: Proxy, type: select, proxies: [DIRECT]}
rules:
  - MATCH,Proxy
`, freePort(t), direct, policy), compile.Options{Platform: compile.PlatformDarwin})
	ctx, cancel := context.WithCancel(boxContext(context.Background(), nil))
	defer cancel()
	registry := service.FromContext[adapter.DNSTransportRegistry](ctx).(namedDNSRegistry).TransportRegistry
	var calls atomic.Int32
	var disconnected atomic.Bool
	boxdns.RegisterTransport[tailscaleDNSOptions](registry, compile.TypeTailscaleDNS,
		func(ctx context.Context, logger log.ContextLogger, tag string, o tailscaleDNSOptions) (adapter.DNSTransport, error) {
			tr, err := newTailscaleDNS(ctx, logger, tag, o)
			if err != nil {
				return nil, err
			}
			ts := tr.(*tailscaleDNS)
			ts.dial = func(ctx context.Context, network, _ string) (net.Conn, error) {
				calls.Add(1)
				if disconnected.Load() {
					return nil, errors.New("Tailscale disconnected")
				}
				return (&net.Dialer{}).DialContext(ctx, network, target)
			}
			return ts, nil
		})
	opts, err := parse(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	b, err := box.New(box.Options{Options: opts, Context: ctx})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if err := b.Start(); err != nil {
		t.Fatal(err)
	}
	router := service.FromContext[adapter.DNSRouter](ctx)
	ordinaryQuery := new(dns.Msg)
	ordinaryQuery.SetQuestion("peer.ordinary.test.", dns.TypeA)
	answer, err := router.Exchange(ctx, ordinaryQuery.Copy(), adapter.DNSQueryOptions{})
	if err != nil || len(answer.Answer) != 1 {
		t.Fatalf("ordinary resolver did not answer: %v, %v", answer, err)
	}
	q := new(dns.Msg)
	q.SetQuestion("peer.tail.test.", dns.TypeA)
	for i := 0; i < 2; i++ {
		r, err := router.Exchange(ctx, q.Copy(), adapter.DNSQueryOptions{})
		if err != nil || len(r.Answer) != 1 {
			t.Fatalf("query %d: %v, %v", i, r, err)
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("cached answer bypassed interface discovery: %d dials", calls.Load())
	}
	var explicit adapter.DNSQueryOptions
	if primary {
		manager := service.FromContext[adapter.NetworkManager](ctx)
		options := manager.DefaultOptions()
		explicit = options.DomainResolveOptions
		explicit.Transport, _ = service.FromContext[adapter.DNSTransportManager](ctx).Transport(options.DomainResolver)
		if explicit.Transport == nil || !explicit.DisableCache || !explicit.DisableOptimisticCache {
			t.Fatalf("explicit outbound resolver bypass is missing: %+v", explicit)
		}
		if _, err := router.Exchange(ctx, q.Copy(), explicit); err != nil {
			t.Fatalf("explicit Quad100 query: %v", err)
		}
	}
	disconnected.Store(true)
	r, err := router.Exchange(ctx, q.Copy(), adapter.DNSQueryOptions{})
	if err == nil && (r == nil || r.Rcode != dns.RcodeServerFailure) {
		t.Fatalf("disconnected tailnet returned a cached or fallback answer: %v", r)
	}
	wantCalls := int32(3)
	if primary {
		wantCalls += 2
		if r, err := router.Exchange(ctx, q.Copy(), explicit); err == nil {
			t.Fatalf("explicit Quad100 returned a cached answer: %v", r)
		}
	}
	if calls.Load() != wantCalls {
		t.Fatalf("unexpected retry or missing discovery: %d dials", calls.Load())
	}
	// A normal cache hit is observable even when the ordinary DNS socket
	// stops answering. Close that listener before querying a second time.
	if err := stopOrdinary(); err != nil {
		t.Fatal(err)
	}
	answer, err = router.Exchange(ctx, ordinaryQuery.Copy(), adapter.DNSQueryOptions{})
	if err != nil || len(answer.Answer) != 1 {
		t.Fatalf("unrelated answer was not cached: %v, %v", answer, err)
	}
}
