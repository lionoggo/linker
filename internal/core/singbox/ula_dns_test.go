package singbox

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/miekg/dns"
	"github.com/sagernet/sing-box/adapter"
	C "github.com/sagernet/sing-box/constant"

	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/core"
)

func TestFilterPublicIPv6(t *testing.T) {
	answer := func(rrs ...dns.RR) *dns.Msg {
		m := new(dns.Msg)
		m.SetQuestion("svc.test.", dns.TypeAAAA)
		m.Response = true
		m.Answer = rrs
		return m
	}
	aaaa := func(ip string) *dns.AAAA {
		return &dns.AAAA{Hdr: dns.RR_Header{Name: "svc.test.", Rrtype: dns.TypeAAAA, Class: dns.ClassINET, Ttl: 60}, AAAA: net.ParseIP(ip)}
	}
	a := &dns.A{Hdr: dns.RR_Header{Name: "svc.test.", Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60}, A: net.ParseIP("10.1.2.3")}
	cname := &dns.CNAME{Hdr: dns.RR_Header{Name: "svc.test.", Rrtype: dns.TypeCNAME, Class: dns.ClassINET, Ttl: 60}, Target: "real.test."}

	t.Run("keeps non-public and drops public", func(t *testing.T) {
		public := "2001:4860:4860::8888"
		resp := answer(a, aaaa(public), aaaa("fd12:3456:789a::1"), aaaa("fe80::1"), aaaa("::1"), cname)
		resp.Ns = []dns.RR{aaaa(public)}
		resp.Extra = []dns.RR{aaaa(public), aaaa("fd00::2")}

		got := filterPublicIPv6(resp)
		if len(got.Answer) != 5 {
			t.Fatalf("answer count = %d, want 5: %v", len(got.Answer), got.Answer)
		}
		var ips []string
		for _, rr := range got.Answer {
			if v, ok := rr.(*dns.AAAA); ok {
				ips = append(ips, v.AAAA.String())
			}
		}
		if fmt.Sprint(ips) != "[fd12:3456:789a::1 fe80::1 ::1]" {
			t.Errorf("kept AAAA = %v", ips)
		}
		if len(got.Ns) != 0 {
			t.Errorf("ns = %v, want empty", got.Ns)
		}
		if len(got.Extra) != 1 {
			t.Errorf("extra = %v, want only the ULA", got.Extra)
		}
		// The transport's own response is not mutated.
		if len(resp.Answer) != 6 || len(resp.Ns) != 1 || len(resp.Extra) != 2 {
			t.Errorf("original response was mutated: %v", resp)
		}
	})

	t.Run("all public is NODATA, not an error", func(t *testing.T) {
		rr := aaaa("2001:4860:4860::8888")
		rr.Hdr.Ttl = 120
		resp := answer(rr)
		resp.Rcode = dns.RcodeSuccess
		got := filterPublicIPv6(resp)
		if got.Rcode != dns.RcodeSuccess || len(got.Answer) != 0 {
			t.Errorf("rcode=%d answer=%v, want NOERROR with no answer", got.Rcode, got.Answer)
		}
		// A synthetic SOA gives the negative answer a TTL sing-box can cache.
		if len(got.Ns) != 1 {
			t.Fatalf("ns = %v, want one SOA", got.Ns)
		}
		soa, ok := got.Ns[0].(*dns.SOA)
		if !ok || soa.Hdr.Ttl != 120 || soa.Minttl != 120 || soa.Ns != "linker.invalid." {
			t.Errorf("negative SOA = %v, want TTL 120", got.Ns[0])
		}

		// Without a positive TTL the fallback keeps the answer cacheable.
		zero := aaaa("2001:4860:4860::8888")
		zero.Hdr.Ttl = 0
		got = filterPublicIPv6(answer(zero))
		if len(got.Ns) != 1 || got.Ns[0].(*dns.SOA).Hdr.Ttl != ulaNegativeTTL {
			t.Errorf("fallback SOA = %v", got.Ns)
		}

		// An upstream SOA is kept and not duplicated.
		withSOA := answer(aaaa("2001:4860:4860::8888"))
		withSOA.Ns = []dns.RR{&dns.SOA{Hdr: dns.RR_Header{Name: "test.", Rrtype: dns.TypeSOA, Class: dns.ClassINET, Ttl: 30}, Ns: "ns.test."}}
		got = filterPublicIPv6(withSOA)
		if len(got.Ns) != 1 || got.Ns[0].(*dns.SOA).Ns != "ns.test." {
			t.Errorf("upstream SOA replaced: %v", got.Ns)
		}
	})

	t.Run("what is left does not outlive what was removed", func(t *testing.T) {
		long := &dns.CNAME{Hdr: dns.RR_Header{Name: "svc.test.", Rrtype: dns.TypeCNAME, Class: dns.ClassINET, Ttl: 86400}, Target: "real.test."}
		got := filterPublicIPv6(answer(long, aaaa("2001:4860:4860::8888")))
		if len(got.Answer) != 1 || got.Answer[0].Header().Ttl != 60 {
			t.Errorf("answer = %v, want the CNAME with TTL 60", got.Answer)
		}
		if long.Hdr.Ttl != 86400 {
			t.Error("the original record was mutated")
		}
		// Nothing removed: TTLs stay.
		got = filterPublicIPv6(answer(long, aaaa("fd12::1")))
		if len(got.Answer) != 2 || got.Answer[0].Header().Ttl != 86400 {
			t.Errorf("answer = %v, want the TTLs unchanged", got.Answer)
		}
	})

	t.Run("nil response", func(t *testing.T) {
		if got := filterPublicIPv6(nil); got != nil {
			t.Errorf("got %v, want nil", got)
		}
	})

	t.Run("SVCB ipv6hint", func(t *testing.T) {
		svcb := func(ips ...string) *dns.HTTPS {
			values := []dns.SVCBKeyValue{&dns.SVCBAlpn{Alpn: []string{"h2"}}}
			if len(ips) > 0 {
				var hint []net.IP
				for _, ip := range ips {
					hint = append(hint, net.ParseIP(ip))
				}
				values = append(values, &dns.SVCBIPv6Hint{Hint: hint})
			}
			return &dns.HTTPS{SVCB: dns.SVCB{
				Hdr:      dns.RR_Header{Name: "svc.test.", Rrtype: dns.TypeHTTPS, Class: dns.ClassINET, Ttl: 60},
				Priority: 1, Target: ".", Value: values,
			}}
		}
		resp := answer(svcb("2001:4860:4860::8888", "fd12:3456::1"))
		got := filterPublicIPv6(resp)
		if len(got.Answer) != 1 {
			t.Fatalf("answer = %v, want the HTTPS record", got.Answer)
		}
		https := got.Answer[0].(*dns.HTTPS)
		var hints []string
		for _, v := range https.Value {
			if h, ok := v.(*dns.SVCBIPv6Hint); ok {
				for _, ip := range h.Hint {
					hints = append(hints, ip.String())
				}
			}
		}
		if fmt.Sprint(hints) != "[fd12:3456::1]" {
			t.Errorf("kept hints = %v, want only the ULA", hints)
		}
		// The original HTTPS record keeps both hints (deep copy, no mutation).
		orig := resp.Answer[0].(*dns.HTTPS)
		var origHints []string
		for _, v := range orig.Value {
			if h, ok := v.(*dns.SVCBIPv6Hint); ok {
				for _, ip := range h.Hint {
					origHints = append(origHints, ip.String())
				}
			}
		}
		if fmt.Sprint(origHints) != "[2001:4860:4860::8888 fd12:3456::1]" {
			t.Errorf("original hints = %v, want both unchanged", origHints)
		}

		// A public-only hint is removed, while the rest of the record stays.
		got = filterPublicIPv6(answer(svcb("2001:4860:4860::8888")))
		https = got.Answer[0].(*dns.HTTPS)
		for _, v := range https.Value {
			if _, ok := v.(*dns.SVCBIPv6Hint); ok {
				t.Errorf("public-only ipv6hint was kept: %v", https.Value)
			}
		}
	})
}

func TestAllowsPrivateIPv6Only(t *testing.T) {
	profileYAML := func(extra string) string {
		return fmt.Sprintf(`
mode: rule
listen: 127.0.0.1:%d
%s
dns:
  remote: []
  direct: ["%s"]
groups:
  - {name: Proxy, type: select, proxies: [DIRECT]}
rules:
  - MATCH,Proxy
`, freePort(t), extra, dnsStub(t, "10.0.0.1"))
	}
	for _, tc := range []struct {
		name  string
		extra string
		want  bool
	}{
		{"off with ULA", "ipv6: false\nipv6_allow_ula: true", true},
		{"off", "ipv6: false", false},
		{"on", "ipv6: true", false},
		{"default", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := compileProfile(t, profileYAML(tc.extra), compile.Options{})
			opts, err := parse(New().baseContext(), cfg)
			if err != nil {
				t.Fatalf("parse: %v\n%s", err, cfg)
			}
			if got := allowsPrivateIPv6Only(opts); got != tc.want {
				t.Errorf("allowsPrivateIPv6Only = %v, want %v\n%s", got, tc.want, cfg)
			}
		})
	}
}

type dnsStubCounts struct {
	mu     sync.Mutex
	counts map[string]int
}

func (c *dnsStubCounts) add(name, qtype string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.counts == nil {
		c.counts = map[string]int{}
	}
	c.counts[name+" "+qtype]++
}

func (c *dnsStubCounts) get(name, qtype string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.counts[name+" "+qtype]
}

// dnsDualStub answers A with a private IPv4 address and AAAA with the
// records chosen by the query name, so tests never need the internet.
func dnsDualStub(t *testing.T) (string, *dnsStubCounts) {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	public := "2001:4860:4860::8888"
	ula := "fd12:3456:789a::1"
	aaaaBy := map[string][]string{
		"mixed.test.":  {public, ula},
		"public.test.": {public},
		"ula.test.":    {ula},
		"lan.test.":    {"fe80::1", "::1"},
		"leak.test.":   {ula},
		"loop.test.":   {"::1"},
		"only.test.":   {ula},
	}
	counts := &dnsStubCounts{}
	srv := &dns.Server{PacketConn: pc, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, q *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(q)
		name := q.Question[0].Name
		counts.add(name, dns.TypeToString[q.Question[0].Qtype])
		switch q.Question[0].Qtype {
		case dns.TypeA:
			ip := "10.1.2.3"
			switch name {
			case "leak.test.", "loop.test.":
				ip = "203.0.113.10" // public, and never dialled (see their test)
			case "only.test.":
				_ = w.WriteMsg(m) // no IPv4 address
				return
			}
			rr, _ := dns.NewRR(fmt.Sprintf("%s 60 IN A %s", name, ip))
			m.Answer = append(m.Answer, rr)
		case dns.TypeAAAA:
			for _, ip := range aaaaBy[name] {
				rr, _ := dns.NewRR(fmt.Sprintf("%s 60 IN AAAA %s", name, ip))
				m.Answer = append(m.Answer, rr)
			}
		}
		_ = w.WriteMsg(m)
	})}
	go func() { _ = srv.ActivateAndServe() }()
	t.Cleanup(func() { _ = srv.Shutdown() })
	return pc.LocalAddr().String(), counts
}

// TestULAQueryFilterInCore runs a compiled ipv6:false + ipv6_allow_ula:true
// config through the real core: ULA and other non-public AAAA answers pass,
// public AAAA answers are dropped, and with ipv6:true they are untouched.
func TestULAQueryFilterInCore(t *testing.T) {
	stub, _ := dnsDualStub(t)
	y := func(extra string) string {
		return fmt.Sprintf(`
mode: rule
listen: 127.0.0.1:%d
%s
dns:
  remote: []
  direct: ["%s"]
groups:
  - {name: Proxy, type: select, proxies: [DIRECT]}
rules:
  - MATCH,Proxy
`, freePort(t), extra, stub)
	}
	start := func(t *testing.T, extra string) *Core {
		t.Helper()
		cfg := compileProfile(t, y(extra), compile.Options{})
		c := New()
		if err := c.Start(cfg); err != nil {
			t.Fatalf("start: %v\n%s", err, cfg)
		}
		t.Cleanup(func() { _ = c.Stop() })
		return c
	}

	t.Run("off with ULA", func(t *testing.T) {
		c := start(t, "ipv6: false\nipv6_allow_ula: true")
		cases := []struct {
			name, qtype string
			want        []string
		}{
			{"mixed.test", "A", []string{"10.1.2.3"}},
			{"mixed.test", "AAAA", []string{"fd12:3456:789a::1"}},
			{"public.test", "AAAA", []string{}},
			{"ula.test", "AAAA", []string{"fd12:3456:789a::1"}},
			{"lan.test", "AAAA", []string{"fe80::1", "::1"}},
		}
		for _, tc := range cases {
			r, err := c.QueryDNS(context.Background(), tc.name, tc.qtype)
			if err != nil {
				t.Fatalf("%s %s: %v", tc.name, tc.qtype, err)
			}
			var got []string
			for _, a := range r.Answers {
				got = append(got, a.Data)
			}
			if r.Rcode != "NOERROR" {
				t.Errorf("%s %s: rcode = %s, want NOERROR", tc.name, tc.qtype, r.Rcode)
			}
			if fmt.Sprint(got) != fmt.Sprint(tc.want) {
				t.Errorf("%s %s = %v, want %v", tc.name, tc.qtype, got, tc.want)
			}
		}
	})

	t.Run("on", func(t *testing.T) {
		c := start(t, "ipv6: true")
		r, err := c.QueryDNS(context.Background(), "public.test", "AAAA")
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, a := range r.Answers {
			got = append(got, a.Data)
		}
		if fmt.Sprint(got) != "[2001:4860:4860::8888]" {
			t.Errorf("public.test AAAA = %v, want the public address unfiltered", got)
		}
	})
}

// TestULAFakeIPModeInCore runs enhanced mode (TUN removed) with
// ipv6:false + ipv6_allow_ula:true: only A answers get fake IPs, AAAA
// answers stay real and are filtered, so a public AAAA is NODATA instead
// of a fake IPv6 address and IP rules still see the real address.
func TestULAFakeIPModeInCore(t *testing.T) {
	stub, _ := dnsDualStub(t)
	y := fmt.Sprintf(`
mode: rule
tun: true
listen: 127.0.0.1:%d
ipv6: false
ipv6_allow_ula: true
dns:
  remote: []
  direct: ["%s"]
groups:
  - {name: Proxy, type: select, proxies: [REJECT]}
rules:
  - IP-CIDR,10.9.0.0/16,DIRECT
  - MATCH,Proxy
`, freePort(t), stub)
	cfg := compileProfile(t, y, compile.Options{})
	c := New()
	if err := c.Start(withoutTUN(t, cfg)); err != nil {
		t.Fatalf("start: %v\n%s", err, cfg)
	}
	t.Cleanup(func() { _ = c.Stop() })

	for _, tc := range []struct {
		name, qtype string
		want        []string
		fake        bool
	}{
		{"public.test", "A", nil, true},
		{"public.test", "AAAA", []string{}, false},
		{"mixed.test", "AAAA", []string{"fd12:3456:789a::1"}, false},
		{"ula.test", "AAAA", []string{"fd12:3456:789a::1"}, false},
	} {
		got := answers(t, c, tc.name, tc.qtype)
		if tc.fake {
			if len(got) != 1 || !isFake(got[0]) {
				t.Errorf("%s %s = %v, want a fake IPv4", tc.name, tc.qtype, got)
			}
			continue
		}
		if fmt.Sprint(got) != fmt.Sprint(tc.want) {
			t.Errorf("%s %s = %v, want %v", tc.name, tc.qtype, got, tc.want)
		}
		for _, addr := range got {
			if isFake(addr) {
				t.Errorf("%s %s got a fake IP %s, want the real answer", tc.name, tc.qtype, addr)
			}
		}
	}
}

// TestULAFakeIPAsksDirectOnly: with Fake IP, AAAA is asked at the direct
// resolver only. A ULA it has is kept without an IP rule for it (the
// default rules have none), anything else is empty, and the final resolver
// never sees the name. In global mode no resolver does.
func TestULAFakeIPAsksDirectOnly(t *testing.T) {
	for _, tc := range []struct {
		name, mode string
		asked      int
	}{
		{"IP rules", "mode: rule\nrules: [\"IP-CIDR,192.168.0.0/16,DIRECT\", \"MATCH,Proxy\"]", 1},
		{"no IP rules", "mode: rule\nrules: [\"MATCH,Proxy\"]", 1},
		{"IP rule for loopback", "mode: rule\nrules: [\"IP-CIDR6,::1/128,DIRECT\", \"MATCH,Proxy\"]", 1},
		{"global", "mode: global\nrules: [\"MATCH,Proxy\"]", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			direct, asked := dnsDualStub(t)
			remote, leaked := dnsDualStub(t)
			cfg := compileProfile(t, fmt.Sprintf(`
%s
tun: true
listen: 127.0.0.1:%d
ipv6: false
ipv6_allow_ula: true
dns:
  remote: ["%s"]
  direct: ["%s"]
  policy: [{match: mixed.test, server: direct}]
groups:
  - {name: Proxy, type: select, proxies: [DIRECT]}
`, tc.mode, freePort(t), remote, direct), compile.Options{})
			c := New()
			if err := c.Start(withoutTUN(t, cfg)); err != nil {
				t.Fatalf("start: %v\n%s", err, cfg)
			}
			t.Cleanup(func() { _ = c.Stop() })
			want := "[fd12:3456:789a::1]"
			if got := answers(t, c, "mixed.test", "AAAA"); fmt.Sprint(got) != want {
				t.Errorf("dns.policy name AAAA = %v, want the ULA", got)
			}
			if tc.asked == 0 {
				want = "[]"
			}
			if got := answers(t, c, "ula.test", "AAAA"); fmt.Sprint(got) != want {
				t.Errorf("ula.test AAAA = %v, want %s", got, want)
			}
			// ::1 is how a DNS server blocks a name: the app must not get
			// it, whatever the IP rules say.
			for _, n := range []string{"public.test", "loop.test", "lan.test"} {
				if got := answers(t, c, n, "AAAA"); len(got) != 0 {
					t.Errorf("%s AAAA = %v, want empty", n, got)
				}
			}
			if got := answers(t, c, "public.test", "A"); len(got) != 1 || !isFake(got[0]) {
				t.Errorf("public.test A = %v, want a fake IP", got)
			}
			for _, n := range []string{"ula.test.", "public.test."} {
				if asked.get(n, "AAAA") != tc.asked || leaked.get(n, "AAAA") != 0 {
					t.Errorf("%s AAAA: direct asked %d times, remote %d; want %d and 0", n, asked.get(n, "AAAA"), leaked.get(n, "AAAA"), tc.asked)
				}
			}
		})
	}
}

// TestMixedULAKeepsProxy: a name with a public IPv4 address and a ULA (or
// ::1) must not match a private DIRECT rule by it: DIRECT would dial the
// public address past the proxy. A ULA-only name still does.
func TestMixedULAKeepsProxy(t *testing.T) {
	for _, tc := range []struct {
		name, dns, host string
		direct          bool
	}{
		{"mixed", "", "leak.test", false},
		{"mixed through dns.policy", "  policy: [{match: leak.test, server: direct}]\n", "leak.test", false},
		{"mixed with loopback", "", "loop.test", false},
		{"ULA only", "", "only.test", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			stub, _ := dnsDualStub(t)
			port := freePort(t)
			cfg := compileProfile(t, fmt.Sprintf(`
mode: rule
listen: 127.0.0.1:%d
ipv6: false
ipv6_allow_ula: true
dns:
  remote: []
  direct: ["%s"]
%sgroups:
  - {name: Proxy, type: select, proxies: [REJECT]}
rules:
  - GEOIP,private,DIRECT
  - MATCH,REJECT
`, port, stub, tc.dns), compile.Options{LogLevel: "debug"})
			c := New()
			var mu sync.Mutex
			var lines []string
			c.SetLogSink(func(l core.LogLine) {
				mu.Lock()
				defer mu.Unlock()
				lines = append(lines, l.Text)
			})
			if err := c.Start(cfg); err != nil {
				t.Fatalf("start: %v\n%s", err, cfg)
			}
			t.Cleanup(func() { _ = c.Stop() })
			conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port))
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			fmt.Fprintf(conn, "CONNECT %s:443 HTTP/1.1\r\nHost: %s:443\r\n\r\n", tc.host, tc.host)
			// The routing decision is logged as an outbound connection or a
			// rejection; wait for either.
			deadline := time.Now().Add(5 * time.Second)
			for {
				mu.Lock()
				all := strings.Join(lines, "\n")
				mu.Unlock()
				direct := strings.Contains(all, "outbound connection to "+tc.host)
				rejected := strings.Contains(all, "=> reject")
				if direct || rejected {
					if direct != tc.direct {
						t.Fatalf("direct = %v, want %v:\n%s", direct, tc.direct, all)
					}
					return
				}
				if time.Now().After(deadline) {
					t.Fatalf("no routing decision:\n%s", all)
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}

// hijackedAAAA sends a DNS query over TCP to port 53 of an outside address
// through the proxy port, where the core answers it itself.
func hijackedAAAA(t *testing.T, port int, name string) []string {
	t.Helper()
	conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	var q dns.Msg
	q.SetQuestion(name, dns.TypeAAAA)
	packed, err := q.Pack()
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprint(conn, "CONNECT 192.0.2.53:53 HTTP/1.1\r\nHost: 192.0.2.53:53\r\n\r\n")
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("CONNECT: %v %v", resp, err)
	}
	if _, err := conn.Write(append(binary.BigEndian.AppendUint16(nil, uint16(len(packed))), packed...)); err != nil {
		t.Fatal(err)
	}
	var size uint16
	if err := binary.Read(br, binary.BigEndian, &size); err != nil {
		t.Fatal(err)
	}
	raw := make([]byte, size)
	if _, err := io.ReadFull(br, raw); err != nil {
		t.Fatal(err)
	}
	var m dns.Msg
	if err := m.Unpack(raw); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, rr := range m.Answer {
		if a, ok := rr.(*dns.AAAA); ok {
			out = append(out, a.AAAA.String())
		}
	}
	return out
}

// TestULADomainRulesWithoutSniffing: with Fake IP, an app connects to the
// real ULA it was given. A domain rule still applies when the protocol does
// not name the host (SSH, databases).
func TestULADomainRulesWithoutSniffing(t *testing.T) {
	stub, _ := dnsDualStub(t)
	port := freePort(t)
	cfg := compileProfile(t, fmt.Sprintf(`
mode: rule
tun: true
listen: 127.0.0.1:%d
ipv6: false
ipv6_allow_ula: true
dns:
  remote: []
  direct: ["%s"]
rules:
  - DOMAIN-SUFFIX,ula.test,REJECT
  - MATCH,DIRECT
`, port, stub), compile.Options{LogLevel: "debug"})
	c := New()
	var mu sync.Mutex
	var lines []string
	c.SetLogSink(func(l core.LogLine) {
		mu.Lock()
		defer mu.Unlock()
		lines = append(lines, l.Text)
	})
	if err := c.Start(withoutTUN(t, cfg)); err != nil {
		t.Fatalf("start: %v\n%s", err, cfg)
	}
	t.Cleanup(func() { _ = c.Stop() })
	// Ask as an app does, through the hijacked port 53: QueryDNS is for
	// diagnostics and leaves no trace in the routing.
	got := hijackedAAAA(t, port, "ula.test.")
	if len(got) != 1 || isFake(got[0]) {
		t.Fatalf("AAAA = %v, want the real ULA", got)
	}
	conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprintf(conn, "CONNECT [%s]:22 HTTP/1.1\r\nHost: [%s]:22\r\n\r\n", got[0], got[0])
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		all := strings.Join(lines, "\n")
		mu.Unlock()
		if strings.Contains(all, "=> reject") {
			return
		}
		if strings.Contains(all, "outbound connection to ") || time.Now().After(deadline) {
			t.Fatalf("the domain rule did not match a connection by address:\n%s", all)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestULAFilteredEmptyAAAAIsCached: the synthetic SOA makes sing-box cache
// the filtered-empty AAAA, so a new connection does not wait for another
// upstream query each time.
func TestULAFilteredEmptyAAAAIsCached(t *testing.T) {
	stub, counts := dnsDualStub(t)
	y := fmt.Sprintf(`
mode: rule
listen: 127.0.0.1:%d
ipv6: false
ipv6_allow_ula: true
dns:
  remote: []
  direct: ["%s"]
groups:
  - {name: Proxy, type: select, proxies: [DIRECT]}
rules:
  - MATCH,Proxy
`, freePort(t), stub)
	cfg := compileProfile(t, y, compile.Options{})
	c := New()
	if err := c.Start(cfg); err != nil {
		t.Fatalf("start: %v\n%s", err, cfg)
	}
	t.Cleanup(func() { _ = c.Stop() })

	for i := 0; i < 2; i++ {
		if got := answers(t, c, "public.test", "AAAA"); len(got) != 0 {
			t.Fatalf("query %d: public.test AAAA = %v, want empty", i, got)
		}
	}
	if n := counts.get("public.test.", "AAAA"); n != 1 {
		t.Errorf("upstream AAAA queries = %d, want 1 (second answer cached)", n)
	}
}

// TestIPv6OffHostsStayLocal: with IPv6 off, a dns.hosts name with only
// public IPv6 addresses gets an empty answer, and (with Fake IP and
// ipv6_allow_ula) an alias gets no AAAA. Neither name reaches the upstream
// server, whose answer would replace what the person mapped.
func TestIPv6OffHostsStayLocal(t *testing.T) {
	for _, tun := range []bool{false, true} {
		for _, extra := range []string{"ipv6: false", "ipv6: false\nipv6_allow_ula: true"} {
			t.Run(fmt.Sprintf("tun=%v/%s", tun, extra), func(t *testing.T) {
				stub, counts := dnsDualStub(t)
				cfg := compileProfile(t, fmt.Sprintf(`
mode: rule
tun: %v
listen: 127.0.0.1:%d
%s
dns:
  remote: []
  direct: ["%s"]
  hosts:
    "public.test": ["2606:4700::1"]
    "ula.test": target.test
groups:
  - {name: Proxy, type: select, proxies: [REJECT]}
rules:
  - MATCH,Proxy
`, tun, freePort(t), extra, stub), compile.Options{})
				if tun {
					cfg = withoutTUN(t, cfg)
				}
				c := New()
				if err := c.Start(cfg); err != nil {
					t.Fatalf("start: %v\n%s", err, cfg)
				}
				t.Cleanup(func() { _ = c.Stop() })

				empty := func(name, qtype string) {
					t.Helper()
					r, err := c.QueryDNS(context.Background(), name, qtype)
					if err != nil {
						t.Fatal(err)
					}
					if r.Rcode != "NOERROR" || len(r.Answers) != 0 {
						t.Errorf("%s %s = %+v, want an empty NOERROR answer", name, qtype, r)
					}
					if n := counts.get(name+".", qtype); n != 0 {
						t.Errorf("%s %s reached the upstream server %d times", name, qtype, n)
					}
				}
				empty("public.test", "A")
				empty("public.test", "AAAA")
				if tun {
					// Upstream has a real ULA for this name; the alias wins.
					empty("ula.test", "AAAA")
					if got := answers(t, c, "ula.test", "A"); len(got) != 1 || !isFake(got[0]) {
						t.Errorf("alias A = %v, want a fake IPv4", got)
					}
				}
			})
		}
	}
}

// A DNS transport wrapped for the ULA filter keeps exactly the optional
// interfaces it had: adding interfaces it did not have (or losing ones it
// had) changes sing-box's reference and idle-connection behavior.
type ulaTestTransport struct {
	resp      *dns.Msg
	exchanges int
}

func (*ulaTestTransport) Start(adapter.StartStage, *adapter.Scope) error { return nil }
func (*ulaTestTransport) Type() string                                   { return C.DNSTypeUDP }
func (*ulaTestTransport) Tag() string                                    { return "ula-test" }
func (*ulaTestTransport) Dependencies() []string                         { return nil }
func (*ulaTestTransport) Reset()                                         {}
func (t *ulaTestTransport) Exchange(context.Context, *dns.Msg) (*dns.Msg, error) {
	t.exchanges++
	return t.resp, nil
}
func (t *ulaTestTransport) ExchangeAsync(_ context.Context, _ *dns.Msg, cb func(*dns.Msg, error)) {
	t.exchanges++
	cb(t.resp, nil)
}

type ulaFakeTransport struct{ *ulaTestTransport }

func (*ulaFakeTransport) Type() string { return C.DNSTypeFakeIP }

type ulaRefMethods struct{}

func (ulaRefMethods) References() ([]string, []string) { return []string{"out"}, []string{"dns"} }

type ulaPrefMethods struct{}

func (ulaPrefMethods) PreferredDomain(domain string) bool { return domain == "pref.test" }

type ulaEnvMethods struct{}

func (ulaEnvMethods) Environment() []string { return []string{"env"} }

type ulaIdleMethods struct{ keep, closed bool }

func (m *ulaIdleMethods) SetKeepIdleConnections(keep bool) { m.keep = keep }
func (m *ulaIdleMethods) CloseIdleConnections()            { m.closed = true }

type ulaRefOnly struct {
	*ulaTestTransport
	ulaRefMethods
}

type ulaPrefOnly struct {
	*ulaTestTransport
	ulaPrefMethods
}

type ulaEnvIdle struct {
	*ulaTestTransport
	ulaEnvMethods
	*ulaIdleMethods
}

type ulaAll struct {
	*ulaTestTransport
	ulaRefMethods
	ulaPrefMethods
	ulaEnvMethods
	*ulaIdleMethods
}

func TestWrapULAPreservesOptionalInterfaces(t *testing.T) {
	public := &dns.Msg{}
	public.SetQuestion("svc.test.", dns.TypeAAAA)
	public.Response = true
	rr, _ := dns.NewRR("svc.test. 60 IN AAAA 2001:4860:4860::8888")
	public.Answer = []dns.RR{rr}

	t.Run("none", func(t *testing.T) {
		base := &ulaTestTransport{resp: public}
		w := wrapULA(base)
		if _, ok := w.(adapter.Referrer); ok {
			t.Error("wrapper invented Referrer")
		}
		if _, ok := w.(adapter.DNSTransportWithPreferredDomain); ok {
			t.Error("wrapper invented PreferredDomain")
		}
		if _, ok := w.(adapter.DNSTransportWithEnvironment); ok {
			t.Error("wrapper invented Environment")
		}
		if _, ok := w.(adapter.IdleConnectionKeeper); ok {
			t.Error("wrapper invented IdleConnectionKeeper")
		}
		got, err := w.Exchange(context.Background(), new(dns.Msg))
		if err != nil || len(got.Answer) != 0 {
			t.Errorf("Exchange = %v, %v; want the public AAAA filtered", got, err)
		}
		w.ExchangeAsync(context.Background(), new(dns.Msg), func(resp *dns.Msg, err error) {
			if err != nil || len(resp.Answer) != 0 {
				t.Errorf("ExchangeAsync = %v, %v; want the public AAAA filtered", resp, err)
			}
		})
	})

	t.Run("referrer only", func(t *testing.T) {
		w := wrapULA(&ulaRefOnly{ulaTestTransport: &ulaTestTransport{resp: public}})
		ref, ok := w.(adapter.Referrer)
		if !ok {
			t.Fatal("Referrer was dropped")
		}
		out, dnsServers := ref.References()
		if fmt.Sprint(out) != "[out]" || fmt.Sprint(dnsServers) != "[dns]" {
			t.Errorf("References = %v, %v", out, dnsServers)
		}
		if _, ok := w.(adapter.DNSTransportWithPreferredDomain); ok {
			t.Error("wrapper invented PreferredDomain")
		}
	})

	t.Run("preferred only", func(t *testing.T) {
		w := wrapULA(&ulaPrefOnly{ulaTestTransport: &ulaTestTransport{resp: public}})
		pref, ok := w.(adapter.DNSTransportWithPreferredDomain)
		if !ok {
			t.Fatal("PreferredDomain was dropped")
		}
		if !pref.PreferredDomain("pref.test") || pref.PreferredDomain("other.test") {
			t.Error("PreferredDomain was not forwarded")
		}
		if _, ok := w.(adapter.Referrer); ok {
			t.Error("wrapper invented Referrer")
		}
	})

	t.Run("environment and idle", func(t *testing.T) {
		idle := &ulaIdleMethods{}
		w := wrapULA(&ulaEnvIdle{ulaTestTransport: &ulaTestTransport{resp: public}, ulaIdleMethods: idle})
		env, ok := w.(adapter.DNSTransportWithEnvironment)
		if !ok || fmt.Sprint(env.Environment()) != "[env]" {
			t.Errorf("Environment = %v, %v", env, ok)
		}
		k, ok := w.(adapter.IdleConnectionKeeper)
		if !ok {
			t.Fatal("IdleConnectionKeeper was dropped")
		}
		k.SetKeepIdleConnections(true)
		k.CloseIdleConnections()
		if !idle.keep || !idle.closed {
			t.Errorf("idle hooks not forwarded: %+v", idle)
		}
		if _, ok := w.(adapter.Referrer); ok {
			t.Error("wrapper invented Referrer")
		}
		if _, ok := w.(adapter.DNSTransportWithPreferredDomain); ok {
			t.Error("wrapper invented PreferredDomain")
		}
	})

	t.Run("all", func(t *testing.T) {
		idle := &ulaIdleMethods{}
		w := wrapULA(&ulaAll{ulaTestTransport: &ulaTestTransport{resp: public}, ulaIdleMethods: idle})
		if _, ok := w.(adapter.Referrer); !ok {
			t.Error("Referrer was dropped")
		}
		if _, ok := w.(adapter.DNSTransportWithPreferredDomain); !ok {
			t.Error("PreferredDomain was dropped")
		}
		if _, ok := w.(adapter.DNSTransportWithEnvironment); !ok {
			t.Error("Environment was dropped")
		}
		if _, ok := w.(adapter.IdleConnectionKeeper); !ok {
			t.Error("IdleConnectionKeeper was dropped")
		}
	})

	t.Run("fake IP and nil pass through", func(t *testing.T) {
		fake := &ulaFakeTransport{ulaTestTransport: &ulaTestTransport{resp: public}}
		if got := wrapULA(fake); got != fake {
			t.Errorf("FakeIP transport wrapped: %T", got)
		}
		if got := wrapULA(nil); got != nil {
			t.Errorf("nil wrapped: %v", got)
		}
	})
}

func TestIsPublicIPv6IP(t *testing.T) {
	for _, tc := range []struct {
		ip   string
		want bool
	}{
		{"2001:4860:4860::8888", true},
		{"fd12:3456::1", false},
		{"fc00::1", false},
		{"fe80::1", false},
		{"::1", false},
		{"::", false},
		{"ff02::1", false},
		{"10.0.0.1", false},
	} {
		if got := isPublicIPv6IP(net.ParseIP(tc.ip)); got != tc.want {
			t.Errorf("isPublicIPv6IP(%s) = %v, want %v", tc.ip, got, tc.want)
		}
	}
}
