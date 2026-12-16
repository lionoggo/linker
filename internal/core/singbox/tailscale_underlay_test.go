package singbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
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
)

// These tests exercise the real DNS router with local stubs, not the host's
// Tailscale client. They verify existing policy semantics, not automatic
// discovery or live enhanced-mode acceptance.
func TestTailscaleUnderlayRealPolicyWithFakeIP(t *testing.T) {
	for _, mode := range []string{"rule", "global"} {
		for _, resolver := range []string{"direct", "remote"} {
			t.Run(mode+"/"+resolver, func(t *testing.T) {
				direct, directCalls := underlayDNSStub(t, "203.0.113.53", "2001:db8::53")
				remote, remoteCalls := underlayDNSStub(t, "203.0.113.54", "2001:db8::54")
				cfg := compileProfile(t, fmt.Sprintf(`
mode: %s
global: Proxy
tun: true
tun_preserve_tailscale: true
dns:
  direct: ["udp://%s"]
  remote: ["udp://%s"]
  hosts: {pinned.derp.example: 203.0.113.99}
  policy:
    - {match: tail.test, server: "udp://100.100.100.100"}
    - {match: derp.example, server: %s}
groups:
  - {name: Proxy, type: select, proxies: [DIRECT]}
rules: ['MATCH,Proxy']
`, mode, direct, remote, resolver), compile.Options{Platform: compile.PlatformDarwin})
				var disconnected atomic.Bool
				router, protectedCalls := underlayTestRouter(t, cfg, &disconnected)
				wantA, wantAAAA, calls := "203.0.113.53", "2001:db8::53", directCalls
				if resolver == "remote" {
					wantA, wantAAAA, calls = "203.0.113.54", "2001:db8::54", remoteCalls
				}

				assertUnderlayAnswer(t, router, "peer.tail.test", dns.TypeA, "100.80.0.9")
				assertUnderlayAnswer(t, router, "relay.derp.example", dns.TypeA, wantA)
				assertUnderlayAnswer(t, router, "relay.derp.example", dns.TypeAAAA, wantAAAA)
				assertUnderlayAnswer(t, router, "pinned.derp.example", dns.TypeA, "203.0.113.99")
				before := calls.Load()
				if before != 2 {
					t.Fatalf("expected one real lookup per address family: %d", before)
				}

				disconnected.Store(true)
				answer, err := underlayExchange(router, "peer.tail.test", dns.TypeA)
				if err == nil && answer != nil && answer.Rcode != dns.RcodeServerFailure {
					t.Fatalf("disconnected protected query returned a cached answer: %v", answer)
				}
				if protectedCalls.Load() != 2 {
					t.Fatalf("protected query did not revalidate: %d", protectedCalls.Load())
				}
				// A fresh underlay name resolves independently of disconnected
				// Quad100, while repeated answers retain ordinary DNS caching.
				assertUnderlayAnswer(t, router, "fresh.derp.example", dns.TypeA, wantA)
				assertUnderlayAnswer(t, router, "relay.derp.example", dns.TypeA, wantA)
				assertUnderlayAnswer(t, router, "relay.derp.example", dns.TypeAAAA, wantAAAA)
				if got := calls.Load(); got != before+1 {
					t.Fatalf("underlay lookup/cache scope changed: %d calls, want %d", got, before+1)
				}
				if protectedCalls.Load() != 2 {
					t.Fatal("underlay policy used disconnected Quad100")
				}
				for _, qtype := range []uint16{dns.TypeA, dns.TypeAAAA} {
					answer, err := underlayExchange(router, "unrelated.example", qtype)
					if err != nil || answer == nil || len(answer.Answer) != 1 {
						t.Fatalf("unrelated fake lookup: %v, %v", answer, err)
					}
					if !isFake(underlayRecordData(answer.Answer[0])) {
						t.Fatalf("underlay policy disabled unrelated Fake IP: %v", answer)
					}
				}
			})
		}
	}
}

func TestTailscaleUnderlayResolverBootstrapDependency(t *testing.T) {
	for _, independent := range []bool{false, true} {
		t.Run(fmt.Sprintf("independent=%v", independent), func(t *testing.T) {
			stub, calls := underlayDNSStub(t, "203.0.113.53", "2001:db8::53")
			resolver := "direct"
			if independent {
				resolver = "udp://" + stub
			}
			cfg := compileProfile(t, fmt.Sprintf(`
mode: rule
tun: true
tun_preserve_tailscale: true
dns:
  direct: ["udp://100.100.100.100"]
  policy:
    - {match: derp.example, server: "%s"}
groups:
  - {name: Proxy, type: select, proxies: [DIRECT]}
rules: ['MATCH,Proxy']
`, resolver), compile.Options{Platform: compile.PlatformDarwin})
			var disconnected atomic.Bool
			disconnected.Store(true)
			router, protectedCalls := underlayTestRouter(t, cfg, &disconnected)
			if independent {
				assertUnderlayAnswer(t, router, "relay.derp.example", dns.TypeA, "203.0.113.53")
				if protectedCalls.Load() != 0 || calls.Load() != 1 {
					t.Fatal("independent resolver depended on Quad100")
				}
				return
			}
			answer, err := underlayExchange(router, "relay.derp.example", dns.TypeA)
			if err == nil && answer != nil && answer.Rcode != dns.RcodeServerFailure {
				t.Fatalf("server: direct silently escaped its configured Quad100 dependency: %v", answer)
			}
			if protectedCalls.Load() != 1 || calls.Load() != 0 {
				t.Fatal("bootstrap dependency was not exercised")
			}
		})
	}
}

func underlayDNSStub(t *testing.T, ipv4, ipv6 string) (string, *atomic.Int32) {
	t.Helper()
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	server := &dns.Server{PacketConn: pc, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, q *dns.Msg) {
		calls.Add(1)
		answer := new(dns.Msg)
		answer.SetReply(q)
		if len(q.Question) == 1 {
			question := q.Question[0]
			var record string
			switch question.Qtype {
			case dns.TypeA:
				record = fmt.Sprintf("%s 60 IN A %s", question.Name, ipv4)
			case dns.TypeAAAA:
				record = fmt.Sprintf("%s 60 IN AAAA %s", question.Name, ipv6)
			}
			if record != "" {
				rr, err := dns.NewRR(record)
				if err == nil {
					answer.Answer = []dns.RR{rr}
				}
			}
		}
		_ = w.WriteMsg(answer)
	})}
	go func() { _ = server.ActivateAndServe() }()
	t.Cleanup(func() { _ = server.Shutdown() })
	return pc.LocalAddr().String(), &calls
}

func underlayTestRouter(t *testing.T, cfg []byte, disconnected *atomic.Bool) (adapter.DNSRouter, *atomic.Int32) {
	t.Helper()
	// Remove every inbound, not just TUN: no existing app, daemon, Helper,
	// listener, system route or system proxy is used or restarted.
	var document map[string]any
	if err := json.Unmarshal(cfg, &document); err != nil {
		t.Fatal(err)
	}
	document["inbounds"] = []any{}
	route := document["route"].(map[string]any)
	route["auto_detect_interface"], route["find_process"] = false, false
	cfg, err := json.Marshal(document)
	if err != nil {
		t.Fatal(err)
	}
	target := dnsStub(t, "100.80.0.9")
	ctx, cancel := context.WithCancel(boxContext(context.Background(), nil))
	t.Cleanup(cancel)
	var calls atomic.Int32
	registry := service.FromContext[adapter.DNSTransportRegistry](ctx).(namedDNSRegistry).TransportRegistry
	boxdns.RegisterTransport[tailscaleDNSOptions](registry, compile.TypeTailscaleDNS,
		func(ctx context.Context, logger log.ContextLogger, tag string, options tailscaleDNSOptions) (adapter.DNSTransport, error) {
			transport, err := newTailscaleDNS(ctx, logger, tag, options)
			if err != nil {
				return nil, err
			}
			transport.(*tailscaleDNS).dial = func(ctx context.Context, network, _ string) (net.Conn, error) {
				calls.Add(1)
				if disconnected.Load() {
					return nil, errors.New("test Quad100 disconnected")
				}
				return (&net.Dialer{}).DialContext(ctx, network, target)
			}
			return transport, nil
		})
	options, err := parse(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	b, err := box.New(box.Options{Options: options, Context: ctx})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = b.Close() })
	if err := b.Start(); err != nil {
		t.Fatal(err)
	}
	return service.FromContext[adapter.DNSRouter](ctx), &calls
}

func underlayExchange(router adapter.DNSRouter, name string, qtype uint16) (*dns.Msg, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	q := new(dns.Msg)
	q.SetQuestion(dns.Fqdn(name), qtype)
	return router.Exchange(ctx, q, adapter.DNSQueryOptions{})
}

func assertUnderlayAnswer(t *testing.T, router adapter.DNSRouter, name string, qtype uint16, want string) {
	t.Helper()
	answer, err := underlayExchange(router, name, qtype)
	if err != nil || answer == nil || answer.Rcode != dns.RcodeSuccess || len(answer.Answer) != 1 {
		t.Fatalf("%s %s: %v, %v", name, dns.TypeToString[qtype], answer, err)
	}
	if got := underlayRecordData(answer.Answer[0]); got != want {
		t.Fatalf("%s %s = %s, want %s", name, dns.TypeToString[qtype], got, want)
	}
}

func underlayRecordData(record dns.RR) string {
	return strings.TrimSpace(strings.TrimPrefix(record.String(), record.Header().String()))
}
