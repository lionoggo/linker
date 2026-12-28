package singbox

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/netaudit"
	"github.com/miekg/dns"
)

type mapHosts map[string][]netip.Addr

func (m mapHosts) Lookup(name string) []netip.Addr { return m[name] }

// corpDNS is a DNS server on 127.0.0.1 answering every A question with
// answer (rcode when it is not success).
func corpDNS(t *testing.T, answer string, rcode int) (netip.AddrPort, *atomic.Int32) {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	srv := &dns.Server{PacketConn: pc, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, q *dns.Msg) {
		calls.Add(1)
		r := new(dns.Msg)
		r.SetReply(q)
		r.Rcode = rcode
		if rcode == dns.RcodeSuccess {
			r.Answer = []dns.RR{&dns.A{Hdr: dns.RR_Header{Name: q.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 30}, A: net.ParseIP(answer)}}
		}
		_ = w.WriteMsg(r)
	})}
	go func() { _ = srv.ActivateAndServe() }()
	t.Cleanup(func() { _ = srv.Shutdown() })
	return netip.MustParseAddrPort(pc.LocalAddr().String()), &calls
}

func systemFor(t *testing.T, h hostsLookup, load func(context.Context) ([]scopedResolver, error)) (*dnsSystem, *fakeDNS) {
	t.Helper()
	up := newFakeDNS("dns-direct-net", "192.0.2.80", 0)
	s := &dnsSystem{hosts: h, scoped: &scopedResolvers{load: load}, upstream: up}
	s.exchange = func(ctx context.Context, server netip.AddrPort, q *dns.Msg) (*dns.Msg, error) {
		return exchangeBound(ctx, context.Background(), server, q)
	}
	return s, up
}

func ask(t *testing.T, s *dnsSystem, name string, qtype uint16) (*dns.Msg, error) {
	t.Helper()
	q := new(dns.Msg)
	q.SetQuestion(dns.Fqdn(name), qtype)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return s.Exchange(ctx, q)
}

func answerA(t *testing.T, r *dns.Msg, err error) string {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	for _, rr := range r.Answer {
		if a, ok := rr.(*dns.A); ok {
			return a.A.String()
		}
	}
	return ""
}

func lookupA(t *testing.T, s *dnsSystem, name string) string {
	t.Helper()
	r, err := ask(t, s, name, dns.TypeA)
	return answerA(t, r, err)
}

func TestDNSSystemAnswersLikeTheSystem(t *testing.T) {
	corp, corpCalls := corpDNS(t, "10.16.1.2", dns.RcodeSuccess)
	h := mapHosts{"git.corp.example": {netip.MustParseAddr("10.16.1.9")}}
	load := func(context.Context) ([]scopedResolver, error) {
		return []scopedResolver{
			{domain: "corp.example", servers: []netip.AddrPort{corp}},
			{domain: "deep.corp.example", servers: []netip.AddrPort{netip.MustParseAddrPort("127.0.0.1:9")}},
		}, nil
	}
	s, up := systemFor(t, h, load)

	// 1. The hosts file first, even inside a VPN domain.
	if got := lookupA(t, s, "GIT.corp.example"); got != "10.16.1.9" {
		t.Errorf("hosts name: %q, want 10.16.1.9", got)
	}
	// An IPv4-only hosts entry answers AAAA empty, not from elsewhere.
	r, err := ask(t, s, "git.corp.example", dns.TypeAAAA)
	if err != nil || len(r.Answer) != 0 || r.Rcode != dns.RcodeSuccess {
		t.Errorf("AAAA for an IPv4 hosts entry: %v %v", r, err)
	}
	// 2. A VPN domain: its own resolver.
	if got := lookupA(t, s, "wiki.corp.example"); got != "10.16.1.2" {
		t.Errorf("VPN name: %q, want 10.16.1.2", got)
	}
	if got := lookupA(t, s, "corp.example"); got != "10.16.1.2" {
		t.Errorf("the VPN domain itself: %q", got)
	}
	// 3. Anything else, and names that only end like a VPN domain: upstream.
	for _, name := range []string{"example.com", "notcorp.example"} {
		if got := lookupA(t, s, name); got != "192.0.2.80" {
			t.Errorf("%s: %q, want the upstream's answer", name, got)
		}
	}
	if corpCalls.Load() != 2 || up.calls.Load() != 2 {
		t.Errorf("corp asked %d times (want 2), upstream %d (want 2)", corpCalls.Load(), up.calls.Load())
	}
	// The longest domain wins; its resolver does not answer, and the
	// lookup fails rather than asking the network's server.
	before := up.calls.Load()
	if _, err := ask(t, s, "x.deep.corp.example", dns.TypeA); err == nil {
		t.Error("a VPN resolver that does not answer: want an error")
	}
	if up.calls.Load() != before {
		t.Error("a VPN name went to the upstream server")
	}
}

func TestDNSSystemScopedResolversCachedAndReread(t *testing.T) {
	bad, _ := corpDNS(t, "", dns.RcodeServerFailure)
	good, _ := corpDNS(t, "10.16.1.2", dns.RcodeSuccess)
	var loads atomic.Int32
	load := func(context.Context) ([]scopedResolver, error) {
		loads.Add(1)
		return []scopedResolver{{domain: "corp.example", servers: []netip.AddrPort{bad, good}}}, nil
	}
	s, _ := systemFor(t, nil, load)
	// SERVFAIL from the first server: the second one is asked.
	for i := 0; i < 3; i++ {
		if got := lookupA(t, s, "wiki.corp.example"); got != "10.16.1.2" {
			t.Fatalf("lookup %d: %q", i, got)
		}
	}
	if loads.Load() != 1 {
		t.Errorf("resolvers read %d times, want once (cached)", loads.Load())
	}
	// A VPN that went away: its resolvers are read again at once.
	s.scoped.load = func(context.Context) ([]scopedResolver, error) {
		loads.Add(1)
		return []scopedResolver{{domain: "corp.example", servers: []netip.AddrPort{netip.MustParseAddrPort("127.0.0.1:9")}}}, nil
	}
	s.scoped.invalidate()
	if _, err := ask(t, s, "wiki.corp.example", dns.TypeA); err == nil {
		t.Fatal("want an error")
	}
	s.scoped.load = func(context.Context) ([]scopedResolver, error) { loads.Add(1); return nil, nil }
	if got := lookupA(t, s, "wiki.corp.example"); got != "192.0.2.80" {
		t.Errorf("after the VPN went: %q, want the upstream's answer", got)
	}
	// A failing read is retried later, not taken as "no VPN" for good.
	s.scoped.load = func(context.Context) ([]scopedResolver, error) { return nil, errors.New("scutil") }
	s.scoped.invalidate()
	if got := lookupA(t, s, "wiki.corp.example"); got != "192.0.2.80" {
		t.Errorf("read failed: %q", got)
	}
}

func TestDNSSystemWithoutScopedResolvers(t *testing.T) {
	s, up := systemFor(t, nil, nil) // Windows, Linux: the hosts file only
	if got := lookupA(t, s, "wiki.corp.example"); got != "192.0.2.80" || up.calls.Load() != 1 {
		t.Errorf("%q, upstream asked %d times", got, up.calls.Load())
	}
}

func TestUsableScoped(t *testing.T) {
	cases := []struct {
		domain  string
		servers []string
		port    int
		want    string // first server, "" for none
	}{
		{"corp.example.", []string{"10.16.0.53"}, 0, "10.16.0.53:53"},
		{"Corp.Example", []string{"10.16.0.53"}, 5353, "10.16.0.53:5353"},
		{"test", []string{"127.0.0.1"}, 0, "127.0.0.1:53"}, // a local dnsmasq for *.test
		{"corp.example", []string{"fe80::1%en0"}, 0, "[fe80::1%en0]:53"},
		{"", []string{"10.16.0.53"}, 0, ""},                    // the default resolver
		{"local", []string{"224.0.0.251"}, 0, ""},              // multicast DNS
		{"corp.example", []string{"172.19.0.2"}, 0, ""},        // Linker's own TUN
		{"corp.example", []string{"fdfe:dcba:9876::2"}, 0, ""}, // Linker's own TUN
		{"corp.example", []string{"::ffff:172.19.0.2"}, 0, ""}, // mapped
		{"corp.example", []string{"bogus", "0.0.0.0"}, 0, ""},  // nothing usable
		{"corp.example", []string{"172.19.0.2", "10.1.1.1"}, 0, "10.1.1.1:53"},
	}
	for _, c := range cases {
		r, ok := usableScoped(c.domain, c.servers, c.port)
		got := ""
		if ok {
			got = r.servers[0].String()
		}
		if got != c.want {
			t.Errorf("%q %v: %q, want %q", c.domain, c.servers, got, c.want)
		}
	}
}

func TestScopedFromScutil(t *testing.T) {
	// The shape of `scutil --dns` with Tunnelblick's split DNS, an
	// /etc/resolver file and Linker's enhanced mode on.
	out := `DNS configuration

resolver #1
  nameserver[0] : 172.19.0.2
  flags    : Request A records, Request AAAA records
  reach    : 0x00000002 (Reachable)

resolver #2
  domain   : corp.example
  nameserver[0] : 10.16.0.53
  nameserver[1] : 10.16.0.54
  flags    : Supplemental, Request A records
  order    : 102400

resolver #3
  domain   : test
  nameserver[0] : 127.0.0.1
  port     : 5300
  flags    : Request A records

resolver #4
  domain   : local
  options  : mdns
  timeout  : 5
  flags    : Request A records, Request AAAA records

resolver #5
  domain   : corp.example
  nameserver[0] : 10.99.0.1
  flags    : Supplemental

DNS configuration (for scoped queries)

resolver #1
  domain   : corp.example
  nameserver[0] : 192.168.1.1
  if_index : 14 (en0)
  flags    : Scoped, Request A records
`
	got := scopedFrom(netaudit.ParseResolvers(out))
	if len(got) != 2 {
		t.Fatalf("got %+v, want corp.example and test", got)
	}
	if got[0].domain != "corp.example" || len(got[0].servers) != 2 || got[0].servers[0].String() != "10.16.0.53:53" {
		t.Errorf("corp.example: %+v", got[0])
	}
	if got[1].domain != "test" || got[1].servers[0].String() != "127.0.0.1:5300" {
		t.Errorf("test: %+v", got[1])
	}
}
