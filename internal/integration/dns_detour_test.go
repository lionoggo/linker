package integration

import (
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
	"sync/atomic"
	"testing"
	"time"

	"github.com/miekg/dns"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/cli"
	"github.com/chenhg5/linker/internal/core/singbox"
	"github.com/chenhg5/linker/internal/profile"
)

// TestNamedDNSOverSystemProxy runs the actual listener named by Linker's
// system-proxy setting. The OS adapter is stubbed so no host settings change.
func TestNamedDNSOverSystemProxy(t *testing.T) {
	h := newHarness(t)
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var lookups atomic.Int64
	dn := &dns.Server{Listener: l, Handler: dns.HandlerFunc(func(w dns.ResponseWriter, q *dns.Msg) {
		m := new(dns.Msg).SetReply(q)
		if q.Question[0].Name == "app.bound.test." && q.Question[0].Qtype == dns.TypeA {
			lookups.Add(1)
			rr, _ := dns.NewRR("app.bound.test. 60 IN A 192.0.2.18")
			m.Answer = []dns.RR{rr}
		}
		_ = w.WriteMsg(m)
	})}
	ready := make(chan struct{})
	dn.NotifyStartedFunc = func() { close(ready) }
	go func() { _ = dn.ActivateAndServe() }()
	<-ready
	t.Cleanup(func() { _ = dn.Shutdown() })
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "bound") }))
	t.Cleanup(app.Close)
	_, dp, _ := net.SplitHostPort(l.Addr().String())
	_, ap, _ := net.SplitHostPort(app.Listener.Addr().String())
	ss := singbox.New()
	ssPort := freePort(t)
	// The test proxy reaches only the test services. Direct egress could
	// not connect to the TEST-NET address returned by this DNS server.
	const password = "test-named-dns"
	if err := ss.Start([]byte(fmt.Sprintf(`{
		"log":{"level":"error"},
		"inbounds":[{"type":"shadowsocks","listen":"127.0.0.1","listen_port":%d,"method":"aes-128-gcm","password":%q}],
		"outbounds":[{"type":"direct","tag":"direct"}],
		"route":{"rules":[
			{"ip_cidr":"127.0.0.1/32","port":%s,"action":"route","outbound":"direct"},
			{"ip_cidr":"192.0.2.18/32","port":%s,"action":"route","override_address":"127.0.0.1","outbound":"direct"},
			{"action":"reject"}]}}`, ssPort, password, dp, ap))); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ss.Stop() })

	sentinel := dnsStub(t, "192.0.2.99")
	y := fmt.Sprintf(`listen: 127.0.0.1:%d
browser_listen: 127.0.0.1:%d
ipv6: false
dns: {direct: ["udp://%s"]}
proxies:
  - {name: Online, type: shadowsocks, server: 127.0.0.1, port: %d, method: aes-128-gcm, password: %q}
groups:
  - {name: Protected, type: select, proxies: [Online, REJECT]}
rules: ["DOMAIN-SUFFIX,bound.test,Protected", "MATCH,DIRECT"]
`, h.mixed, freePort(t), sentinel, ssPort, password)
	if code, _, _ := h.runIn(y, "profile", "set", "--file", "-"); code != 0 {
		t.Fatal("could not set the isolated profile")
	}
	resolverArgs := []string{"dns", "resolver-set", "--name", "work-tcp", "--url", "tcp://" + l.Addr().String(), "--via", "Protected"}
	if code, _, _ := h.run(append(slices.Clone(resolverArgs), "--dry-run")...); code != cli.ExitDryRun {
		t.Fatalf("resolver dry-run exit %d", code)
	}
	var ch api.Change
	h.ok(&ch, resolverArgs...)
	if ch.BackupID == "" || !slices.Contains(ch.Changes, api.ChangeItem{Action: "add", Kind: "dns_server", Name: "work-tcp"}) {
		t.Fatal("added resolver was not checkpointed or recorded in the revision diff")
	}
	h.ok(nil, "dns", "policy-add", "--match", "bound.test", "--resolver", "work-tcp")
	if code, _, _ := h.run("dns", "resolver-remove", "--name", "work-tcp"); code != cli.ExitInvalid {
		t.Fatalf("resolver removal while referenced: exit %d", code)
	}
	// No saved choice: the protected group uses its first member.
	h.ok(nil, "core", "start", "--system-proxy")
	status, _ := h.sys.Get()
	if !status.Enabled || status.Server != fmt.Sprintf("127.0.0.1:%d", h.mixed) {
		t.Fatal("system proxy did not point to the mixed inbound")
	}
	proxy, _ := url.Parse("http://" + status.Server)
	tr := &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}
	t.Cleanup(tr.CloseIdleConnections)
	httpClient := &http.Client{Transport: tr, Timeout: 5 * time.Second}
	request := func(wantOK bool) {
		t.Helper()
		ctx := t.Context()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://app.bound.test:"+ap, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := httpClient.Do(req)
		if resp != nil {
			defer resp.Body.Close()
		}
		if wantOK {
			if err != nil || resp.StatusCode != http.StatusOK {
				t.Fatalf("through system proxy listener: %v", err)
			}
			if b, _ := io.ReadAll(resp.Body); string(b) != "bound" {
				t.Fatal("response did not come from the test application")
			}
		} else if err == nil && resp.StatusCode == http.StatusOK {
			t.Fatal("business request escaped REJECT")
		}
	}
	request(true)
	afterRequest := lookups.Load()
	if afterRequest == 0 {
		t.Fatal("application request did not use the named resolver")
	}
	var q api.DNSQueryResult
	h.ok(&q, "dns", "query", "--name", "app.bound.test")
	afterQuery := lookups.Load()
	if !q.Live || q.Resolver != "work-tcp" || q.Via != "Protected" || q.Rcode != "NOERROR" || afterQuery <= afterRequest {
		t.Fatalf("expected a live bound DNS lookup: live=%t, resolver=%s, via=%s, rcode=%s, lookups=%d→%d", q.Live, q.Resolver, q.Via, q.Rcode, afterRequest, afterQuery)
	}
	h.ok(nil, "group", "select", "--group", "Protected", "--member", "REJECT")
	h.ok(&q, "dns", "query", "--name", "app.bound.test")
	if q.Rcode != "SERVFAIL" {
		t.Fatal("DNS did not fail closed through the API")
	}
	request(false)
	if code, _, _ := h.run("route", "explain", "--host", "app.bound.test", "--resolve"); code == 0 {
		t.Fatal("route explain --resolve must not fall back to the OS resolver")
	}
	if lookups.Load() != afterQuery {
		t.Fatal("selected REJECT reused the old DNS path")
	}
	// With the core stopped there is no answer to ask: explain must still
	// work offline, without addresses, instead of failing.
	h.ok(nil, "core", "stop")
	if code, _, _ := h.run("route", "explain", "--host", "app.bound.test", "--resolve"); code != 0 {
		t.Fatalf("route explain --resolve with the core stopped: exit %d", code)
	}
}

func TestNamedDNSProfileRedaction(t *testing.T) {
	h := newHarness(t)
	const sensitivePath = "sample-private-resolver-path"
	h.ok(nil, "dns", "resolver-set", "--name", "root-path", "--url", "https://192.0.2.1/", "--via", "DIRECT")
	h.ok(nil, "dns", "resolver-set", "--name", "work", "--url", "https://192.0.2.2/"+sensitivePath, "--via", "REJECT")
	h.ok(nil, "dns", "policy-add", "--match", "work.test", "--resolver", "work")

	var p api.Profile
	h.ok(&p, "profile", "get")
	if strings.Contains(p.YAML, sensitivePath) || !strings.Contains(p.YAML, "https://192.0.2.1/…") {
		t.Fatal("masked profile lost the distinction between root path and default path")
	}
	// Both URLs survive a normal settings edit and a masked profile edit.
	h.ok(nil, "dns", "resolver-set", "--name", "plain", "--url", "udp://192.0.2.3", "--via", "DIRECT")
	if code, _, errs := h.runIn(p.YAML, "profile", "set", "--file", "-", "--revision", p.Revision); code != cli.ExitInvalid || !strings.Contains(errs, api.CodeConflict) {
		t.Fatalf("old revision should not overwrite a resolver edit: exit %d", code)
	}
	h.ok(&p, "profile", "get")
	if code, _, _ := h.runIn(p.YAML, "profile", "set", "--file", "-", "--revision", p.Revision); code != 0 {
		t.Fatal("masked profile did not round-trip")
	}
	var full api.Profile
	h.ok(&full, "profile", "get", "--secrets")
	resolved, err := profile.Parse([]byte(full.YAML))
	if err != nil || resolved.DNS.Servers[0].URL != "https://192.0.2.1/" || !strings.HasSuffix(resolved.DNS.Servers[1].URL, "/"+sensitivePath) || p.Revision != full.Revision {
		t.Fatal("masked profile lost a resolver URL or changed its revision")
	}
	if code, _, _ := h.run("dns", "resolver-set", "--name", "work", "--url", "https://192.0.2.2/…", "--via", "DIRECT"); code != cli.ExitInvalid {
		t.Fatalf("masked URL should not be retargetable: exit %d", code)
	}
	for _, args := range [][]string{{"dns", "show"}, {"dns", "query", "--name", "work.test"}} {
		if code, out, errs := h.run(args...); code != 0 || strings.Contains(out+errs, sensitivePath) || !strings.Contains(out, "REJECT") {
			t.Fatal("resolver display lost its outbound or leaked a private path")
		}
	}
	path := filepath.Join(t.TempDir(), "diagnostics.json")
	h.ok(nil, "diag", "export", "--output", path)
	data, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(data), sensitivePath) || !strings.Contains(string(data), "dns_servers") || !strings.Contains(string(data), "REJECT") {
		t.Fatal("diagnostics did not report just the resolver name and outbound")
	}
}
