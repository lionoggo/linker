package route

import (
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/profile"
)

const dnsBase = `
dns:
  remote: [https://1.1.1.1/dns-query]
  direct: [223.5.5.5]
  hosts:
    router.lan: 192.168.1.1
    "*.dev.test": 127.0.0.1
    old.test: new.test
  policy:
    - {match: "RULE-SET:corp", server: 10.0.0.53}
    - {match: corp.example, server: 10.0.0.53}
    - {match: x.example, server: remote}
    - {match: "WILDCARD:*.wild.test", server: 10.0.0.54}
rule_sets:
  - {name: corp, url: "https://example.com/corp.list", format: list}
proxies:
  - uri: "trojan://pw@hk.example.com:443#HK"
groups:
  - {name: Proxy, type: select, proxies: [HK, DIRECT]}
rules:
  - DOMAIN-SUFFIX,example.org,DIRECT
  - GEOIP,cn,DIRECT
  - MATCH,Proxy
`

func TestExplainDNS(t *testing.T) {
	plain := resolved(t, dnsBase)
	tun := resolved(t, "tun: true\n"+dnsBase)
	for _, c := range []struct {
		r                  *profile.Resolved
		name, qtype        string
		step, server, info string
		fake               bool
	}{
		{plain, "Router.LAN.", "A", DNSStepHosts, "hosts", "192.168.1.1", false},
		{plain, "router.lan", "AAAA", DNSStepHosts, "hosts", "empty", false},
		{plain, "a.dev.test", "A", DNSStepHosts, "hosts", "127.0.0.1", false},
		{plain, "git.corp.example", "A", DNSStepPolicy, "10.0.0.53", "RULE-SET:corp", false},
		{plain, "x.example", "A", DNSStepPolicy, "remote", "via Proxy", false},
		{plain, "www.example.org", "A", DNSStepDirect, "direct", "223.5.5.5", false},
		{plain, "old.test", "A", DNSStepFinal, "remote", "go to new.test", false},
		{plain, "other.test", "A", DNSStepFinal, "remote", "1.1.1.1", false},
		{plain, "a.wild.test", "A", DNSStepPolicy, "10.0.0.54", "WILDCARD:*.wild.test", false},
		{plain, "a.b.wild.test", "A", DNSStepFinal, "remote", "", false}, // * is one label
		{tun, "router.lan", "A", DNSStepHosts, "hosts", "192.168.1.1", false},
		{tun, "old.test", "A", DNSStepAlias, "fake-ip", "new.test", true},
		{tun, "corp.example", "A", DNSStepPolicy, "10.0.0.53", "", false},
		{tun, "printer.local", "A", DNSStepLocal, "direct", "", false},
		{tun, "www.example.org", "A", DNSStepDirect, "direct", "", false},
		{tun, "other.test", "A", DNSStepIPCheck, "direct", "GEOIP,cn,DIRECT", false},
		{tun, "other.test", "TXT", DNSStepFinal, "remote", "", false},
	} {
		ex, err := ExplainDNS(c.r, c.name, c.qtype)
		if err != nil {
			t.Fatal(err)
		}
		all := strings.Join(ex.Hosts, " ") + " " + strings.Join(ex.Uncertain, " ") + " " + ex.Match + " " + ex.Address + " via " + ex.Via + " " + ex.Reason + " " + ex.Alias
		if ex.ReasonCode == "" {
			t.Errorf("%s %s: no reason code", c.name, c.qtype)
		}
		if ex.Step != c.step || ex.Server != c.server || ex.FakeIP != c.fake || !strings.Contains(all, c.info) {
			t.Errorf("%s %s (tun %v) = %+v, want step %s server %s fake %v mentioning %q", c.name, c.qtype, c.r.TUN, ex, c.step, c.server, c.fake, c.info)
		}
	}
	// Without IP rules, enhanced mode answers with a fake IP.
	noIP := resolved(t, "tun: true\n"+strings.Replace(dnsBase, "  - GEOIP,cn,DIRECT\n", "", 1))
	ex, _ := ExplainDNS(noIP, "other.test", "A")
	if ex.Step != DNSStepFakeIP || !ex.FakeIP || len(ex.Uncertain) != 1 {
		t.Fatalf("no IP rules: %+v", ex)
	}
	ex, _ = ExplainDNS(plain, "router.lan", "AAAA")
	if ex.ReasonCode != DNSReasonHostsEmpty || ex.ReasonArgs["key"] != "router.lan" || ex.ReasonArgs["type"] != "AAAA" {
		t.Fatalf("hosts-empty reason: %+v", ex)
	}
	ex, _ = ExplainDNS(tun, "old.test", "A")
	if ex.ReasonCode != DNSReasonAlias || ex.ReasonArgs["alias"] != "new.test" {
		t.Fatalf("alias reason: %+v", ex)
	}
	if _, err := ExplainDNS(plain, "1.2.3.4", "A"); err == nil {
		t.Fatal("an IP address should be refused")
	}
}

// With IPv6 off, AAAA explanations follow the compiled config: empty, or
// (ipv6_allow_ula) only the direct resolver's non-public addresses.
func TestExplainDNSIPv6Off(t *testing.T) {
	base := strings.Replace(dnsBase, "    old.test: new.test\n", "    old.test: new.test\n    six.test: [\"2606:4700::1\", \"fd12::1\"]\n    pub.test: \"2606:4700::1\"\n", 1)
	const off, ula = "ipv6: false\n", "ipv6: false\nipv6_allow_ula: true\n"
	const filter = "fake_ip_filter: [\"+.filter.test\", \"*.one.test\", \".sub.test\"]\n"
	for _, c := range []struct {
		extra, name, qtype   string
		step, server, reason string
		fake                 bool
	}{
		{ula + "tun: true\n", "other.test", "AAAA", DNSStepIPCheck, "direct", DNSReasonIPv6ULA, false},
		{ula + "tun: true\n", "old.test", "AAAA", DNSStepIPv6Off, "none", DNSReasonIPv6Off, false},
		{ula + "tun: true\n", "old.test", "A", DNSStepAlias, "fake-ip", DNSReasonAlias, true},
		{ula + "tun: true\n", "corp.example", "AAAA", DNSStepPolicy, "10.0.0.53", DNSReasonPolicy, false},
		{ula + "tun: true\nmode: global\n", "other.test", "AAAA", DNSStepIPv6Off, "none", DNSReasonIPv6Off, false},
		{ula + "tun: true\nmode: global\n" + filter, "git.filter.test", "AAAA", DNSStepDirect, "direct", DNSReasonFakeFilter, false},
		{ula + "tun: true\n" + filter, "filter.test", "A", DNSStepDirect, "direct", DNSReasonFakeFilter, false},
		{ula + "tun: true\n" + filter, "a.one.test", "AAAA", DNSStepDirect, "direct", DNSReasonFakeFilter, false},
		{ula + "tun: true\n" + filter, "a.b.one.test", "AAAA", DNSStepIPCheck, "direct", DNSReasonIPv6ULA, false},
		{ula + "tun: true\n" + filter, "sub.test", "AAAA", DNSStepIPCheck, "direct", DNSReasonIPv6ULA, false},
		{ula + filter, "git.filter.test", "AAAA", DNSStepFinal, "remote", DNSReasonFinal, false},
		{ula, "other.test", "AAAA", DNSStepFinal, "remote", DNSReasonFinal, false},
		{ula, "pub.test", "AAAA", DNSStepHosts, "hosts", DNSReasonHostsEmpty, false},
		{ula, "six.test", "AAAA", DNSStepHosts, "hosts", DNSReasonHosts, false},
		{off + "tun: true\n", "other.test", "AAAA", DNSStepIPv6Off, "none", DNSReasonIPv6Off, false},
		{off, "corp.example", "AAAA", DNSStepIPv6Off, "none", DNSReasonIPv6Off, false},
		{"ipv6_allow_ula: true\ntun: true\n", "old.test", "AAAA", DNSStepAlias, "fake-ip", DNSReasonAlias, true},
	} {
		ex, err := ExplainDNS(resolved(t, c.extra+base), c.name, c.qtype)
		if err != nil {
			t.Fatal(err)
		}
		if ex.Step != c.step || ex.Server != c.server || ex.ReasonCode != c.reason || ex.FakeIP != c.fake {
			t.Errorf("%q %s %s = %+v", c.extra, c.name, c.qtype, ex)
		}
		if strings.Contains(strings.Join(ex.Hosts, " "), "2606:") {
			t.Errorf("%s lists a public address the core leaves out: %v", c.name, ex.Hosts)
		}
	}
}

// A remote resolver asked directly (dns.remote_detour direct, or one on
// this computer) is explained without a policy it goes through.
func TestExplainDNSRemoteDirect(t *testing.T) {
	for _, c := range []struct {
		name, from, to string
		via            string
	}{
		{"default", "", "", "Proxy"},
		{"direct", "  remote: [https://1.1.1.1/dns-query]\n", "  remote: [https://1.1.1.1/dns-query]\n  remote_detour: direct\n", ""},
		{"loopback", "https://1.1.1.1/dns-query", "127.0.0.1:5335", ""},
	} {
		r := resolved(t, strings.Replace(dnsBase, c.from, c.to, 1))
		ex, err := ExplainDNS(r, "other.test", "A")
		if err != nil {
			t.Fatal(err)
		}
		if ex.Step != DNSStepFinal || ex.Server != "remote" || ex.Via != c.via {
			t.Errorf("%s: %+v, want via %q", c.name, ex, c.via)
		}
	}
}
