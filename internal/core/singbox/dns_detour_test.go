package singbox

import (
	"context"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/miekg/dns"

	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/ruleset"
)

func dnsDetourAnswer(q *dns.Msg, ip string) *dns.Msg {
	m := new(dns.Msg).SetReply(q)
	if q.Question[0].Qtype == dns.TypeA {
		m.Answer = []dns.RR{&dns.A{
			Hdr: dns.RR_Header{Name: q.Question[0].Name, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 60},
			A:   net.ParseIP(ip),
		}}
	}
	return m
}

func dnsDetourUDP(t *testing.T, ip string) (string, *atomic.Int64) {
	t.Helper()
	pc, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var hits atomic.Int64
	s := &dns.Server{PacketConn: pc, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, q *dns.Msg) {
		hits.Add(1)
		_ = w.WriteMsg(dnsDetourAnswer(q, ip))
	})}
	ready := make(chan struct{})
	s.NotifyStartedFunc = func() { close(ready) }
	go func() { _ = s.ActivateAndServe() }()
	<-ready
	t.Cleanup(func() { _ = s.Shutdown() })
	return pc.LocalAddr().String(), &hits
}

func dnsDetourDoH(t *testing.T, answer string, observe func(peer, name string)) (*httptest.Server, *atomic.Bool, *atomic.Int64) {
	t.Helper()
	var unavailable atomic.Bool
	var hits atomic.Int64
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() != "/test%2Fendpoint" || r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		hits.Add(1)
		if unavailable.Load() {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, 65535))
		var q dns.Msg
		if err != nil || q.Unpack(body) != nil || len(q.Question) != 1 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if observe != nil {
			observe(r.RemoteAddr, q.Question[0].Name)
		}
		data, err := dnsDetourAnswer(&q, answer).Pack()
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/dns-message")
		_, _ = w.Write(data)
	}))
	t.Cleanup(s.Close)
	return s, &unavailable, &hits
}

// This hop only accepts numeric destinations for the two test services.
// If the core forwards the domain for remote DNS instead, the test fails.
type dnsDetourHop struct {
	addr   string
	dns    atomic.Int64
	app    atomic.Int64
	other  atomic.Int64
	server *httptest.Server
}

func newDNSDetourHop(t *testing.T, dohAddr, appAddr string, dohPeers *sync.Map) *dnsDetourHop {
	t.Helper()
	h := &dnsDetourHop{}
	h.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodConnect && r.Host == dohAddr:
			h.dns.Add(1)
		case r.Method == http.MethodConnect && r.Host == appAddr:
			h.app.Add(1)
		default:
			h.other.Add(1)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		up, err := net.DialTimeout("tcp", r.Host, time.Second)
		if err != nil {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		defer up.Close()
		if r.Host == dohAddr {
			// The TLS mock can identify the selected hop from its peer even
			// when multiple DNS queries share the same pooled connection.
			peer := up.LocalAddr().String()
			dohPeers.Store(peer, h)
			defer dohPeers.Delete(peer)
		}
		client, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer client.Close()
		_, _ = rw.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n")
		if rw.Flush() != nil {
			return
		}
		done := make(chan struct{})
		go func() {
			_, _ = io.Copy(up, rw)
			_ = up.Close()
			close(done)
		}()
		_, _ = io.Copy(client, up)
		_ = client.Close()
		<-done
	}))
	h.addr = h.server.Listener.Addr().String()
	t.Cleanup(h.server.Close)
	return h
}

func TestNamedDNSDetour(t *testing.T) {
	var dohPeers, observedHops sync.Map
	doh, noDoH, dohHits := dnsDetourDoH(t, "127.0.0.1", func(peer, name string) {
		hop, _ := dohPeers.Load(peer)
		observedHops.Store(name, hop)
	})
	domestic, _, domesticHits := dnsDetourDoH(t, "192.0.2.22", nil)
	direct, directHits := dnsDetourUDP(t, "192.0.2.33")
	remote, remoteHits := dnsDetourUDP(t, "192.0.2.44")
	corp, corpHits := dnsDetourUDP(t, "192.0.2.55")
	app := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "app")
	}))
	t.Cleanup(app.Close)
	a := newDNSDetourHop(t, doh.Listener.Addr().String(), app.Listener.Addr().String(), &dohPeers)
	b := newDNSDetourHop(t, doh.Listener.Addr().String(), app.Listener.Addr().String(), &dohPeers)
	airport := newDNSDetourHop(t, doh.Listener.Addr().String(), app.Listener.Addr().String(), &dohPeers)
	offline := freePort(t)
	port, dnsPort := freePort(t), freePort(t)
	_, appPort, _ := net.SplitHostPort(app.Listener.Addr().String())
	asYAML := func(name, addr string) string {
		host, port, _ := net.SplitHostPort(addr)
		return fmt.Sprintf("  - {name: %s, type: http, server: %s, port: %s}\n", name, host, port)
	}
	profileText := fmt.Sprintf(`listen: 127.0.0.1:%d
browser_listen: 127.0.0.1:%d
ipv6: false
dns:
  direct: ["udp://%s"]
  remote: ["udp://%s"]
  hosts: {static.anthropic.com: "192.0.2.66"}
  servers:
    - {name: claude-doh, url: "%s/test%%2Fendpoint", via: Claude}
    - {name: domestic-doh, url: "%s/test%%2Fendpoint", via: DIRECT}
  policy:
    - {match: corp.anthropic.com, server: "udp://%s"}
    - {match: anthropic.com, resolver: claude-doh}
    - {match: claude.ai, resolver: claude-doh}
    - {match: claude.com, resolver: claude-doh}
    - {match: "GEOSITE:cn", resolver: domestic-doh}
rule_sets:
  - {name: fixture-ips, format: source, url: "https://fixture.invalid/ips.json"}
proxies:
`, port, freePort(t), direct, remote, doh.URL, domestic.URL, corp) +
		asYAML("A", a.addr) + asYAML("B", b.addr) + asYAML("Airport", airport.addr) +
		asYAML("Offline", fmt.Sprintf("127.0.0.1:%d", offline))
	cache := filepath.Join(t.TempDir(), "core-cache.db")
	geosite := filepath.Join(t.TempDir(), "cn.json")
	if err := os.WriteFile(geosite, []byte(`{"version":2,"rules":[{"domain_suffix":["cn.test"]}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ipSet := filepath.Join(t.TempDir(), "ips.json")
	if err := os.WriteFile(ipSet, []byte(`{"version":2,"rules":[{"ip_cidr":["127.0.0.0/8"]}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	c := New()
	t.Cleanup(func() { _ = c.Stop() })
	start := func(t *testing.T, final, selected, members string, fake bool) {
		t.Helper()
		y := profileText + fmt.Sprintf(`groups:
  - {name: Claude, type: select, proxies: [%s]}
rules:
  - DOMAIN-SUFFIX,corp.anthropic.com,DIRECT
  - RULE-SET,fixture-ips,REJECT
  - IP-CIDR,127.0.0.0/8,REJECT,no-resolve
  - AND,((DOMAIN,blocked.anthropic.com),(PROTOCOL,HTTPS)),REJECT
  - DOMAIN-SUFFIX,anthropic.com,Claude
  - DOMAIN-SUFFIX,claude.ai,Claude
  - DOMAIN-SUFFIX,claude.com,Claude
  - MATCH,%s
`, members, final)
		var opt compile.Options
		opt.CacheFile = cache
		opt.Selected = map[string]string{"Claude": selected}
		opt.RuleSetFiles = map[string]compile.LocalRuleSet{
			profile.GeoRuleSetName("geosite-cn"): {Path: geosite, Format: "source"},
			"fixture-ips":                        {Path: ipSet, Format: "source"},
		}
		if fake {
			y += "tun: true\n"
			opt.TUNDNS = fmt.Sprintf("127.0.0.1:%d", dnsPort)
		}
		var cfg map[string]any
		if err := json.Unmarshal(compileProfile(t, y, opt), &cfg); err != nil {
			t.Fatal(err)
		}
		if fake {
			// Exercise the generated DNS listener, hijack rule and FakeIP
			// router without creating a TUN device on the host.
			inbounds := cfg["inbounds"].([]any)
			var isolated []any
			for _, in := range inbounds {
				if in.(map[string]any)["type"] != "tun" {
					isolated = append(isolated, in)
				}
			}
			cfg["inbounds"] = isolated
		}
		cfg["certificate"] = map[string]any{"certificate": []string{
			string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: doh.Certificate().Raw})),
		}}
		buf, err := json.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Start(buf); err != nil {
			t.Fatal(err)
		}
	}
	query := func(t *testing.T, name, rcode, ip string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		got, err := c.QueryDNS(ctx, name, "A")
		if err != nil || got.Rcode != rcode {
			t.Fatalf("query %s: %+v, %v; want %s", name, got, err, rcode)
		}
		if ip != "" && (len(got.Answers) != 1 || got.Answers[0].Data != ip) {
			t.Fatalf("query %s: %+v; want %s", name, got, ip)
		}
		if rcode == "SERVFAIL" && len(got.Answers) > 0 {
			t.Fatalf("query %s: unexpected answers on failure", name)
		}
	}
	fetch := func(t *testing.T, name string, wantOK bool) {
		t.Helper()
		proxy, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
		tr := &http.Transport{
			Proxy: http.ProxyURL(proxy), DisableKeepAlives: true,
			// The in-process server uses a localhost fixture certificate,
			// not a certificate for the external test hostnames.
			TLSClientConfig: app.Client().Transport.(*http.Transport).TLSClientConfig.Clone(),
		}
		tr.TLSClientConfig.ServerName = "example.com" // SAN of the Go test certificate
		defer tr.CloseIdleConnections()
		h := &http.Client{Transport: tr, Timeout: 4 * time.Second}
		resp, err := h.Get("https://" + name + ":" + appPort)
		if resp != nil {
			defer resp.Body.Close()
		}
		if wantOK {
			if err != nil || resp.StatusCode != http.StatusOK {
				t.Fatalf("proxy request %s: %v, %v", name, resp, err)
			}
			if body, err := io.ReadAll(resp.Body); err != nil || string(body) != "app" {
				t.Fatalf("unexpected local response %q, %v", body, err)
			}
		} else if err == nil && resp.StatusCode == http.StatusOK {
			t.Fatalf("proxy request %s unexpectedly succeeded", name)
		}
	}
	selectMember := func(t *testing.T, name string) {
		t.Helper()
		if err := c.Select("Claude", name); err != nil {
			t.Fatal(err)
		}
	}

	names := []string{"anthropic.com", "api.anthropic.com", "claude.ai", "claude.com", "www.claude.com"}
	requireHop := func(t *testing.T, name string, want *dnsDetourHop) {
		t.Helper()
		if got, _ := observedHops.LoadAndDelete(dns.Fqdn(name)); got != want {
			t.Fatalf("DoH for %s was not observed on the selected hop", name)
		}
	}
	start(t, "Airport", "A", "A, B, Offline, REJECT", false)
	for _, name := range names {
		query(t, name, "NOERROR", "127.0.0.1")
		requireHop(t, name, a)
		fetch(t, name, true)
		requireHop(t, name, a)
		t.Logf("%s: standalone DNS and HTTPS CONNECT used the selected mock hop", name)
	}
	fetch(t, "blocked.anthropic.com", false)
	requireHop(t, "blocked.anthropic.com", a)
	fetch(t, "127.0.0.1", false) // the pure IP rule still applies to numeric destinations
	businessHits := int64(len(names))
	if a.dns.Load() == 0 || a.app.Load() != businessHits || b.dns.Load() != 0 || b.app.Load() != 0 {
		t.Fatal("DNS and HTTPS CONNECT did not use the same selected hop")
	}
	connections, err := c.Connections()
	if err != nil {
		t.Fatal(err)
	}
	closed, _, err := c.ClosedConnections(0)
	if err != nil {
		t.Fatal(err)
	}
	connections = append(connections, closed...)
	if !slices.ContainsFunc(connections, func(conn core.Connection) bool {
		return conn.Host == "api.anthropic.com" && slices.Contains(conn.Chain, "Claude") && slices.Contains(conn.Chain, "A")
	}) {
		t.Fatal("recorded business route did not include the dedicated group and selected hop")
	}
	old := dohHits.Load()
	selectMember(t, "REJECT")
	for _, name := range names {
		query(t, name, "SERVFAIL", "")
		fetch(t, name, false)
	}
	if dohHits.Load() != old || a.app.Load() != businessHits {
		t.Fatal("REJECT reused the old connection or answer")
	}
	t.Logf("REJECT: all %d lookups returned SERVFAIL and all business requests failed", len(names))
	// When no selection is supplied by the daemon, a valid cached REJECT
	// must still beat the first member on restart.
	start(t, "Airport", "", "A, B, Offline, REJECT", false)
	query(t, "api.anthropic.com", "SERVFAIL", "")
	fetch(t, "api.anthropic.com", false)
	selectMember(t, "Offline")
	query(t, "api.anthropic.com", "SERVFAIL", "")
	fetch(t, "api.anthropic.com", false)
	if dohHits.Load() != old || a.app.Load() != businessHits {
		t.Fatal("REJECT or an unreachable member reused the old connection or answer")
	}
	// A saved core-cache member removed from the profile must also block.
	start(t, "Airport", "", "A, B, REJECT", false)
	query(t, "api.anthropic.com", "SERVFAIL", "")
	selectMember(t, "B")
	query(t, "api.anthropic.com", "NOERROR", "127.0.0.1")
	fetch(t, "api.anthropic.com", true)
	if b.dns.Load() == 0 || b.app.Load() != 1 {
		t.Fatal("DNS and business did not both move to the new hop")
	}
	noDoH.Store(true)
	query(t, "api.anthropic.com", "SERVFAIL", "")
	fetch(t, "api.anthropic.com", false)
	noDoH.Store(false)
	if b.app.Load() != 1 {
		t.Fatal("business connection still dialed after its bound lookup failed")
	}
	// A valid stale selector cache ("B") must not take precedence over the
	// compiler's REJECT when a different, saved member cannot be restored.
	start(t, "DIRECT", "Removed", "A, B", false)
	query(t, "api.anthropic.com", "SERVFAIL", "")
	fetch(t, "api.anthropic.com", false)
	if groups, err := c.Groups(); err != nil || len(groups) != 1 || groups[0].Selected != "REJECT" {
		t.Fatalf("lost saved selection should fail closed: %+v, %v", groups, err)
	}
	for _, final := range []string{"DIRECT", "Airport"} {
		start(t, final, "B", "A, B, REJECT", false)
		query(t, "api.anthropic.com", "NOERROR", "127.0.0.1")
		fetch(t, "api.anthropic.com", true)
	}
	query(t, "www.cn.test", "NOERROR", "192.0.2.22")
	query(t, "git.corp.anthropic.com", "NOERROR", "192.0.2.55")
	query(t, "static.anthropic.com", "NOERROR", "192.0.2.66")
	if domesticHits.Load() != 1 || corpHits.Load() != 1 {
		t.Fatal("direct DoH or company DNS lost its independent path")
	}
	if directHits.Load()+remoteHits.Load()+airport.dns.Load()+airport.app.Load()+airport.other.Load()+a.other.Load()+b.other.Load() != 0 {
		t.Fatal("a lookup or proxy request escaped its intended destination")
	}

	start(t, "Airport", "A", "A, B, REJECT", true)
	wire := func(name string, rcode int) *dns.Msg {
		t.Helper()
		resp, _, err := (&dns.Client{Timeout: 4 * time.Second}).Exchange(
			new(dns.Msg).SetQuestion(dns.Fqdn(name), dns.TypeA), fmt.Sprintf("127.0.0.1:%d", dnsPort))
		if err != nil || resp.Rcode != rcode {
			t.Fatalf("hijacked DNS for %s: %v, %v; want %s", name, resp, err, dns.RcodeToString[rcode])
		}
		return resp
	}
	if got := wire("api.anthropic.com", dns.RcodeSuccess); len(got.Answer) != 1 || got.Answer[0].Header().Ttl != 0 || got.Answer[0].(*dns.A).A.String() != "127.0.0.1" {
		t.Fatalf("named policy should return the real answer before FakeIP: %v", got)
	}
	if got := wire("www.unbound.test", dns.RcodeSuccess); len(got.Answer) != 1 || !strings.HasPrefix(got.Answer[0].(*dns.A).A.String(), "198.18.") {
		t.Fatalf("ordinary name should still get a fake IP: %v", got)
	}
	selectMember(t, "REJECT")
	wire("api.anthropic.com", dns.RcodeServerFailure)
	if directHits.Load()+remoteHits.Load()+airport.dns.Load()+airport.app.Load()+airport.other.Load() != 0 {
		t.Fatal("hijacked lookup used a different resolver")
	}
}

func TestNamedDNSRequiresDomainOnlySharedRuleSet(t *testing.T) {
	const y = `
dns:
  servers:
    - {name: work, url: "https://192.0.2.1/dns-query", via: REJECT}
  policy:
    - {match: "RULE-SET:office", server: direct}
    - {match: bound.test, resolver: work}
rule_sets:
  - {name: office, url: "https://fixture.invalid/office.srs", format: list}
`
	c := New()
	for _, format := range []string{"source", "binary"} {
		for _, bad := range []bool{false, true} {
			path := filepath.Join(t.TempDir(), "rule-data")
			payload := []byte(`{"version":2,"rules":[{"domain_suffix":["corp.test"]}]}`)
			if bad {
				payload = []byte(`{"version":2,"rules":[{"port":[443]}]}`)
			}
			if format == "binary" {
				r := ruleset.SetRule{DomainSuffix: []string{"corp.test"}}
				if bad {
					r = ruleset.SetRule{Port: []uint16{443}}
				}
				var err error
				payload, err = compileRuleSet(ruleset.Set{Rules: []ruleset.SetRule{r}})
				if err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(path, payload, 0o600); err != nil {
				t.Fatal(err)
			}
			compiled := compileProfile(t, y, compile.Options{RuleSetFiles: map[string]compile.LocalRuleSet{
				"office": {Path: path, Format: format},
			}})
			if err := c.Check(compiled); (err != nil) != bad || err != nil && !strings.Contains(err.Error(), "only domain matches") {
				t.Fatalf("rule-set %s with port predicate %t: %v", format, bad, err)
			}
		}
	}
}
