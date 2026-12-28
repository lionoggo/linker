package singbox

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/miekg/dns"

	"github.com/chenhg5/linker/internal/compile"
)

// dnsStub is a local UDP DNS server answering every A query with addr,
// so tests never need the internet.
func dnsStub(t *testing.T, addr string) string {
	t.Helper()
	listen, _ := startDNSStub(t, addr)
	return listen
}

func startDNSStub(t *testing.T, addr string) (string, func() error) {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &dns.Server{PacketConn: pc, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, q *dns.Msg) {
		m := new(dns.Msg)
		m.SetReply(q)
		if q.Question[0].Qtype == dns.TypeA {
			rr, _ := dns.NewRR(fmt.Sprintf("%s 60 IN A %s", q.Question[0].Name, addr))
			m.Answer = append(m.Answer, rr)
		}
		_ = w.WriteMsg(m)
	})}
	go func() { _ = srv.ActivateAndServe() }()
	t.Cleanup(func() { _ = srv.Shutdown() })
	return pc.LocalAddr().String(), srv.Shutdown
}

// withoutTUN drops the TUN inbound from a compiled enhanced-mode config,
// so its DNS part (fake IPs included) can run without root.
func withoutTUN(t *testing.T, b []byte) []byte {
	t.Helper()
	var cfg map[string]any
	if err := json.Unmarshal(b, &cfg); err != nil {
		t.Fatal(err)
	}
	var ins []any
	for _, in := range cfg["inbounds"].([]any) {
		if in.(map[string]any)["type"] != "tun" {
			ins = append(ins, in)
		}
	}
	cfg["inbounds"] = ins
	out, _ := json.Marshal(cfg)
	return out
}

func answers(t *testing.T, c *Core, name, qtype string) []string {
	t.Helper()
	r, err := c.QueryDNS(context.Background(), name, qtype)
	if err != nil {
		t.Fatalf("query %s %s: %v", name, qtype, err)
	}
	var out []string
	for _, a := range r.Answers {
		out = append(out, a.Data)
	}
	return out
}

func isFake(s string) bool {
	ip, err := netip.ParseAddr(s)
	return err == nil && (netip.MustParsePrefix(compile.FakeIPv4).Contains(ip) || netip.MustParsePrefix(compile.FakeIPv6).Contains(ip))
}

// TestDNSHostsAndPolicyWithFakeIP runs enhanced mode's DNS through the
// real core: hosts and per-domain servers give real answers, everything
// else a fake IP.
func TestDNSHostsAndPolicyWithFakeIP(t *testing.T) {
	direct := dnsStub(t, "10.2.2.2")
	corp := dnsStub(t, "10.9.8.7")
	// Packages test at the same time: a port FreePort found can be taken
	// before the core binds it; then it tries other ports.
	var c *Core
	for try := 0; ; try++ {
		y := fmt.Sprintf(`
mode: rule
tun: true
listen: 127.0.0.1:%d
dns:
  remote: []
  direct: ["%s"]
  hosts:
    router.lan: 192.168.1.1
    "*.dev.test": 127.0.0.1
    "+.both.test": 10.0.0.9
    nas.home: [10.0.0.2, "fd00::2"]
    v6only.test: "fd00::6"
    old.test: new.test
  policy:
    - {match: corp.example, server: "%s"}
    - {match: "+.direct.example", server: direct}
    - {match: "WILDCARD:*.wild.example", server: "%s"}
groups:
  - {name: Proxy, type: select, proxies: [DIRECT]}
rules:
  - IP-CIDR,10.1.1.0/24,DIRECT
  - MATCH,Proxy
`, freePort(t), direct, corp, corp)
		cfg := compileProfile(t, y, compile.Options{Controller: fmt.Sprintf("127.0.0.1:%d", freePort(t)), Secret: "s", TUNIPv4Only: false})
		c = New()
		if err := c.Check(cfg); err != nil {
			t.Fatalf("check: %v\n%s", err, cfg)
		}
		err := c.Start(withoutTUN(t, cfg))
		if err == nil {
			break
		}
		if try >= 3 || !portBusy(err) {
			t.Fatalf("start: %v\n%s", err, cfg)
		}
	}
	defer c.Stop()

	for _, tc := range []struct {
		name, qtype string
		want        []string // nil: a fake IP
	}{
		{"router.lan", "A", []string{"192.168.1.1"}},
		{"Router.LAN", "A", []string{"192.168.1.1"}},
		{"router.lan", "AAAA", []string{}},
		{"api.dev.test", "A", []string{"127.0.0.1"}},
		{"a.b.dev.test", "A", []string{"127.0.0.1"}},
		{"dev.test", "A", nil}, // *. does not cover the domain itself
		{"both.test", "A", []string{"10.0.0.9"}},
		{"x.both.test", "A", []string{"10.0.0.9"}},
		{"nas.home", "A", []string{"10.0.0.2"}},
		{"nas.home", "AAAA", []string{"fd00::2"}},
		{"v6only.test", "A", []string{}},
		{"corp.example", "A", []string{"10.9.8.7"}},
		{"git.corp.example", "A", []string{"10.9.8.7"}},
		{"www.direct.example", "A", []string{"10.2.2.2"}},
		{"a.wild.example", "A", []string{"10.9.8.7"}}, // a wildcard is one label
		{"wild.example", "A", nil},
		{"a.b.wild.example", "A", nil},
		{"old.test", "A", nil}, // an alias: fake, the route redirects it
		{"proxied.example", "A", nil},
	} {
		got := answers(t, c, tc.name, tc.qtype)
		if tc.want == nil {
			if len(got) != 1 || !isFake(got[0]) {
				t.Errorf("%s %s = %v, want a fake IP", tc.name, tc.qtype, got)
			}
			continue
		}
		if strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("%s %s = %v, want %v", tc.name, tc.qtype, got, tc.want)
		}
	}
	// A query type hosts have no records for gets an empty answer, not
	// an upstream one.
	if got := answers(t, c, "router.lan", "TXT"); len(got) != 0 {
		t.Errorf("router.lan TXT = %v, want nothing", got)
	}
}

// TestHostsKeepRuleMatching proves, with the real core and the system
// proxy path, that a hosts mapping sends the connection to the mapped
// address or alias target while rules still match the name the app asked
// for: a rule for the target must not catch it.
func TestHostsKeepRuleMatching(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok "+r.Host)
	}))
	defer backend.Close()
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(backend.URL, "http://"))
	// The alias target is resolved by the direct DNS server: a stub here.
	// It once was localhost through the system resolver, which on Windows
	// (no localhost in its hosts file) asks the network's DNS server and
	// could outlast the client's timeout.
	direct := dnsStub(t, "127.0.0.1")
	mixed := freePort(t)
	y := fmt.Sprintf(`
mode: rule
listen: 127.0.0.1:%d
dns:
  remote: []
  direct: ["%s"]   # resolves the alias target, backend.test
  hosts:
    svc.test: 127.0.0.1
    "*.wild.test": 127.0.0.1
    old.test: backend.test
    chain.test: svc.test
groups:
  - {name: Proxy, type: select, proxies: [REJECT]}
rules:
  - DOMAIN,backend.test,REJECT
  - AND,((SRC-IP-CIDR,127.0.0.1/32),(DOMAIN,svc.test)),DIRECT
  - DOMAIN-SUFFIX,wild.test,DIRECT
  - DOMAIN,old.test,DIRECT
  - DOMAIN,chain.test,DIRECT
  - MATCH,Proxy
`, mixed, direct)
	cfg := compileProfile(t, y, compile.Options{})
	c := New()
	if err := c.Start(cfg); err != nil {
		t.Fatalf("start: %v\n%s", err, cfg)
	}
	defer c.Stop()
	for _, host := range []string{"svc.test", "a.wild.test", "old.test", "chain.test"} {
		body, err := get(t, mixed, "http://"+host+":"+port+"/")
		if err != nil || body != "ok "+host+":"+port {
			t.Errorf("%s: %q, %v\n%s", host, body, err, cfg)
		}
	}
	// A name no rule sends direct still falls through to MATCH (REJECT).
	if _, err := get(t, mixed, "http://other.test:"+port+"/"); err == nil {
		t.Error("other.test: want rejected")
	}
}

// TestPolicyNamesReachableDirect (LNK-39): a name only its dns.policy
// server knows, sent DIRECT, is reached through the proxy port in normal
// mode and with fake IPs (enhanced mode, here without the TUN interface).
// Before the fix the direct outbound resolved it with the default
// resolver, which skips the DNS rules, and the request failed (502).
func TestPolicyNamesReachableDirect(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok "+r.Host)
	}))
	defer backend.Close()
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(backend.URL, "http://"))
	corp := dnsStub(t, "127.0.0.1")     // the only server that knows corp.test
	direct := dnsStub(t, "203.0.113.9") // anything else: a wrong, unreachable answer
	up := socksRecorder(t, "127.0.0.1:"+port)
	for _, tun := range []bool{false, true} {
		t.Run(fmt.Sprintf("tun=%v", tun), func(t *testing.T) {
			mixed := freePort(t)
			y := fmt.Sprintf(`
mode: rule
tun: %v
listen: 127.0.0.1:%d
dns:
  remote: []
  direct: ["%s"]
  policy:
    - {match: corp.test, server: "%s"}
    - {match: other.test, server: "%s"}
groups:
  - {name: Proxy, type: select, proxies: [REJECT]}
proxies:
  - {name: up, type: socks, server: 127.0.0.1, port: %d}
rules:
  - DOMAIN,vpn.corp.test,up
  - DOMAIN-SUFFIX,corp.test,DIRECT
  - MATCH,Proxy
`, tun, mixed, direct, corp, corp, up.port)
			cfg := compileProfile(t, y, compile.Options{})
			if tun {
				cfg = withoutTUN(t, cfg)
			}
			c := New()
			if err := c.Start(cfg); err != nil {
				t.Fatalf("start: %v\n%s", err, cfg)
			}
			defer c.Stop()
			host := "app.corp.test"
			body, err := get(t, mixed, "http://"+host+":"+port+"/")
			if err != nil || body != "ok "+host+":"+port {
				t.Fatalf("%s: %q, %v\n%s", host, body, err, cfg)
			}
			// A policy name sent through a proxy still reaches it as a
			// name: the proxy, not Linker, decides where it goes.
			host = "vpn.corp.test"
			body, err = get(t, mixed, "http://"+host+":"+port+"/")
			if err != nil || body != "ok "+host+":"+port {
				t.Fatalf("%s: %q, %v\n%s", host, body, err, cfg)
			}
			if got := up.last(); got != host+":"+port {
				t.Fatalf("the proxy was asked for %q, want %q", got, host+":"+port)
			}
		})
	}
}

// socksUp is a SOCKS5 server that records the address each client asks
// for, as sent (a name stays a name), and connects every request to target.
type socksUp struct {
	port int
	mu   sync.Mutex
	addr string
}

func (s *socksUp) last() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.addr
}

func socksRecorder(t *testing.T, target string) *socksUp {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	s := &socksUp{port: ln.Addr().(*net.TCPAddr).Port}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(c, target)
		}
	}()
	return s
}

func (s *socksUp) serve(c net.Conn, target string) {
	defer c.Close()
	b := make([]byte, 262)
	// Greeting: version, method count, methods; answer "no auth".
	if _, err := io.ReadFull(c, b[:2]); err != nil {
		return
	}
	if _, err := io.ReadFull(c, b[:b[1]]); err != nil {
		return
	}
	c.Write([]byte{5, 0})
	// Request: version, CONNECT, reserved, address type, address, port.
	if _, err := io.ReadFull(c, b[:4]); err != nil {
		return
	}
	var host string
	switch b[3] {
	case 1, 4:
		ip := make([]byte, map[byte]int{1: 4, 4: 16}[b[3]])
		if _, err := io.ReadFull(c, ip); err != nil {
			return
		}
		host = net.IP(ip).String()
	case 3:
		if _, err := io.ReadFull(c, b[:1]); err != nil {
			return
		}
		n := int(b[0])
		if _, err := io.ReadFull(c, b[:n]); err != nil {
			return
		}
		host = string(b[:n])
	default:
		return
	}
	if _, err := io.ReadFull(c, b[:2]); err != nil {
		return
	}
	s.mu.Lock()
	s.addr = net.JoinHostPort(host, strconv.Itoa(int(b[0])<<8|int(b[1])))
	s.mu.Unlock()
	u, err := net.Dial("tcp", target)
	if err != nil {
		c.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	defer u.Close()
	c.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
	go io.Copy(u, c)
	io.Copy(c, u)
}
