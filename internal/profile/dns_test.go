package profile

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDNSHostsAndPolicyParse(t *testing.T) {
	p, err := Parse([]byte(`
dns:
  hosts:
    Router.LAN.: 192.168.1.1
    "*.dev.test": [127.0.0.1, "::1"]
    "+.both.test": 10.0.0.9
    old.test: New.Test
    chain.test: old.test
    via.test: router.lan
  policy:
    - {match: "+.Corp.Example", server: " 10.0.0.53 "}
    - {match: "*.x.example", server: direct}
    - {match: ".y.example", server: remote}
    - {match: "geosite:CN", server: direct}
    - {match: "rule-set:corp", server: "tls://1.0.0.1"}
rule_sets:
  - {name: corp, url: "https://example.com/corp.list", format: list}
rules: ['MATCH,DIRECT']
`))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := p.DNS.Hosts["router.lan"]; !ok {
		t.Fatalf("hosts key not normalized: %v", p.DNS.Hosts)
	}
	var matches []string
	for _, pol := range p.DNS.Policy {
		matches = append(matches, pol.Match)
	}
	if got := strings.Join(matches, " "); got != "corp.example x.example y.example GEOSITE:cn RULE-SET:corp" {
		t.Fatalf("policy matches: %s", got)
	}
	if p.DNS.Policy[0].Server != "10.0.0.53" {
		t.Fatalf("server not trimmed: %q", p.DNS.Policy[0].Server)
	}
	r, err := p.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, h := range r.Hosts {
		order = append(order, h.Key)
	}
	// Exact names first, then wildcards, most specific first.
	if got := strings.Join(order, " "); got != "chain.test router.lan old.test via.test +.both.test *.dev.test" {
		t.Fatalf("hosts order: %s", got)
	}
	for _, c := range []struct {
		name, want string
	}{
		{"router.lan", "192.168.1.1"},
		{"api.dev.test", "127.0.0.1 ::1"},
		{"dev.test", ""},
		{"both.test", "10.0.0.9"},
		{"a.both.test", "10.0.0.9"},
		{"via.test", "192.168.1.1"}, // alias to a mapped name: flattened
		{"old.test", "alias new.test"},
		{"chain.test", "alias new.test"},
	} {
		h, ok := LookupHost(r.Hosts, c.name)
		got := ""
		if ok {
			if h.Alias != "" {
				got = "alias " + h.Alias
			} else {
				var ips []string
				for _, ip := range h.IPs {
					ips = append(ips, ip.String())
				}
				got = strings.Join(ips, " ")
			}
		}
		if got != c.want {
			t.Errorf("%s -> %q, want %q", c.name, got, c.want)
		}
	}

	// A single value is written back as a plain string.
	b, _ := p.Marshal()
	if !strings.Contains(string(b), "router.lan: 192.168.1.1") || !strings.Contains(string(b), "- 127.0.0.1") {
		t.Fatalf("yaml:\n%s", b)
	}
	// JSON clients may send a string or a list and always get a list.
	var d DNS
	if err := json.Unmarshal([]byte(`{"hosts":{"a.test":"1.2.3.4","b.test":["1.2.3.5"]}}`), &d); err != nil {
		t.Fatal(err)
	}
	js, _ := json.Marshal(d)
	if string(js) != `{"hosts":{"a.test":["1.2.3.4"],"b.test":["1.2.3.5"]}}` {
		t.Fatalf("json: %s", js)
	}
}

func TestDNSValidation(t *testing.T) {
	for _, c := range []struct{ dns, want string }{
		{`hosts: {"bad name": 1.2.3.4}`, "want a domain"},
		{`hosts: {"a.*.test": 1.2.3.4}`, "want a domain"},
		{`hosts: {a.test: "not an ip!"}`, "not an IP address or a domain"},
		{`hosts: {a.test: [1.2.3.4, b.test]}`, "not both"},
		{`hosts: {a.test: a.test}`, "maps to itself"},
		{`hosts: {a.test: b.test, b.test: a.test}`, "loop"},
		{`hosts: {a.test: []}`, "no address"},
		{`policy: [{match: "", server: 1.1.1.1}]`, "match is empty"},
		{`policy: [{match: "a b", server: 1.1.1.1}]`, "want a domain suffix"},
		{`policy: [{match: "RULE-SET:nope", server: 1.1.1.1}]`, `unknown rule set "nope"`},
		{`policy: [{match: a.test, server: ""}]`, "empty DNS server"},
		{`policy: [{match: a.test, server: "ftp://1.1.1.1"}]`, `scheme "ftp"`},
		{`direct: ["ftp://1.1.1.1"]`, "dns.direct"},
	} {
		p, err := Parse([]byte("dns: {" + c.dns + "}\nrules: ['MATCH,DIRECT']\n"))
		if err != nil {
			t.Fatalf("%s: %v", c.dns, err)
		}
		_, err = p.Resolve(nil)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", c.dns, err, c.want)
		}
	}
}

func TestClashImportsHostsAndNameserverPolicy(t *testing.T) {
	p, warns, err := FromClash([]byte(`
proxies:
  - {name: HK, type: trojan, server: hk.example.com, port: 443, password: pw}
proxy-groups:
  - {name: Proxy, type: select, proxies: [HK, DIRECT]}
rule-providers:
  corp: {type: http, behavior: domain, url: "https://example.com/corp.yaml"}
hosts:
  router.lan: 192.168.1.1
  '*.dev.test': 127.0.0.1
  'nas.home': [10.0.0.2, 'fd00::2']
  bad: ':::'
dns:
  nameserver-policy:
    'geosite:cn,private': [223.5.5.5, 119.29.29.29]
    '+.corp.example': 'https://10.0.0.53/dns-query'
    'rule-set:corp': tls://1.0.0.1
    'rule-set:missing': 1.1.1.1
    'geoip:cn': 1.1.1.1
rules:
  - MATCH,Proxy
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.DNS.Hosts) != 3 || len(p.DNS.Hosts["nas.home"]) != 2 {
		t.Fatalf("hosts: %v", p.DNS.Hosts)
	}
	var pols []string
	for _, pol := range p.DNS.Policy {
		pols = append(pols, pol.Match+"="+pol.Server)
	}
	want := "GEOSITE:cn=223.5.5.5 GEOSITE:private=223.5.5.5 corp.example=https://10.0.0.53/dns-query RULE-SET:corp=tls://1.0.0.1"
	if got := strings.Join(pols, " "); got != want {
		t.Fatalf("policy:\n got %s\nwant %s", got, want)
	}
	var items []string
	for _, w := range warns {
		items = append(items, w.Item)
	}
	all := strings.Join(items, "|")
	for _, w := range []string{"hosts bad", "nameserver-policy geosite:cn,private", "nameserver-policy rule-set:missing", "nameserver-policy geoip:cn"} {
		if !strings.Contains(all, w) {
			t.Errorf("missing warning %q in %s", w, all)
		}
	}
	if _, err := p.Resolve(nil); err != nil {
		t.Fatal(err)
	}
}

// dns.fake-ip-filter comes over as fake_ip_filter; entries Linker cannot
// express, and rule-set: names whose provider did not come over, are
// skipped with a warning. ImportLocal lists it as a setting of this
// computer, kept unless taken.
func TestClashImportsFakeIPFilter(t *testing.T) {
	conf := []byte(`
proxies:
  - {name: HK, type: trojan, server: hk.example.com, port: 443, password: pw}
proxy-groups:
  - {name: Proxy, type: select, proxies: [HK, DIRECT]}
rule-providers:
  corp: {type: http, behavior: domain, url: "https://example.com/corp.yaml"}
dns:
  fake-ip-filter: ['+.lan', '*.msftncsi.com', 'time.apple.com', 'geosite:private', 'rule-set:corp', 'rule-set:missing', '*', 'geoip:cn']
rules:
  - MATCH,Proxy
`)
	p, warns, err := FromClash(conf)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(p.FakeIPFilter, " "); got != "+.lan *.msftncsi.com time.apple.com geosite:private rule-set:corp" {
		t.Fatalf("filter: %s", got)
	}
	var items []string
	for _, w := range warns {
		items = append(items, w.Item)
	}
	all := strings.Join(items, "|")
	for _, w := range []string{"fake-ip-filter rule-set:missing", "fake-ip-filter *", "fake-ip-filter geoip:cn"} {
		if !strings.Contains(all, w) {
			t.Errorf("missing warning %q in %s", w, all)
		}
	}
	if err := p.CheckNetwork(); err != nil {
		t.Fatal(err)
	}
	imp, _, err := ClashForImport(conf)
	if err != nil {
		t.Fatal(err)
	}
	cur := Default()
	got, settings := ImportLocal(cur, imp, nil)
	if len(got.FakeIPFilter) != 0 {
		t.Fatal("taken without asking")
	}
	listed := false
	for _, s := range settings {
		listed = listed || (s.Key == LocalFakeIPFilter && s.Imported == "5")
	}
	if !listed {
		t.Fatalf("not listed: %+v", settings)
	}
	got, _ = ImportLocal(cur, imp, []string{LocalFakeIPFilter})
	if len(got.FakeIPFilter) != 5 {
		t.Fatalf("taken: %v", got.FakeIPFilter)
	}
}
