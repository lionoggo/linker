package profile

import (
	"encoding/json"
	"reflect"
	"regexp"
	"slices"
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

// mihomo's wildcards: "*" is exactly one label. Linker's own profile keeps
// a leading "*." as a domain suffix (as before); a "*" elsewhere, or the
// WILDCARD: prefix, is a wildcard.
func TestDNSPolicyWildcard(t *testing.T) {
	for in, want := range map[string]string{
		"www.*.Example.com":      "WILDCARD:www.*.example.com",
		"wildcard:*.Example.com": "WILDCARD:*.example.com",
		"*.example.com":          "example.com",
		"+.*.example.com":        "WILDCARD:+.*.example.com",
	} {
		if got := NormalizeDNSMatch(in); got != want {
			t.Errorf("NormalizeDNSMatch(%q) = %q, want %q", in, got, want)
		}
	}
	for _, c := range []struct {
		pattern, name string
		want          bool
	}{
		{"*.example.com", "a.example.com", true},
		{"*.example.com", "A.Example.com.", true},
		{"*.example.com", "example.com", false},
		{"*.example.com", "a.b.example.com", false},
		{"www.*.com", "www.foo.com", true},
		{"www.*.com", "www.foo.bar.com", false},
		{"*.*.example.com", "a.b.example.com", true},
	} {
		if got := WildcardMatch(c.pattern, c.name); got != c.want {
			t.Errorf("WildcardMatch(%q, %q) = %v", c.pattern, c.name, got)
		}
		re := regexp.MustCompile(WildcardRegex(c.pattern))
		if got := re.MatchString(strings.TrimSuffix(strings.ToLower(c.name), ".")); got != c.want {
			t.Errorf("WildcardRegex(%q) on %q = %v", c.pattern, c.name, got)
		}
	}
	if got := WildcardRegex("*.ex-ample.com"); got != `^[^.]+\.ex-ample\.com$` {
		t.Errorf("regex %s", got)
	}
	for in, ok := range map[string]bool{"*.example.com": true, "www.*.com": true, "*": true, "a*.com": false, "*..com": false, "example.com": false, "*.exa mple.com": false} {
		if got := validWildcard(in); got != ok {
			t.Errorf("validWildcard(%q) = %v", in, got)
		}
	}
	bad, err := Parse([]byte("dns:\n  policy:\n    - {match: \"WILDCARD:a*.com\", server: direct}\nrules: ['MATCH,DIRECT']\n"))
	if err == nil {
		_, err = bad.Resolve(nil)
	}
	if err == nil || !strings.Contains(err.Error(), "wildcard") {
		t.Fatalf("bad wildcard accepted: %v", err)
	}
	p, err := Parse([]byte("dns:\n  policy:\n    - {match: \"www.*.corp.example\", server: direct}\nrules: ['MATCH,DIRECT']\n"))
	if err != nil {
		t.Fatal(err)
	}
	if pol := p.DNS.Policy[0]; pol.Match != "WILDCARD:www.*.corp.example" || !pol.Matches("www.eu.corp.example") || pol.Matches("corp.example") {
		t.Fatalf("policy %+v", pol)
	}
}

// mihomo nameserver-policy keys: wildcards keep their one-label meaning,
// comma lists split, and a domain in a geosite: list stays a domain.
func TestClashNameserverPolicyKeyForms(t *testing.T) {
	p, warns, err := FromClash([]byte(`
proxies:
  - {name: HK, type: trojan, server: hk.example.com, port: 443, password: pw}
rules:
  - MATCH,DIRECT
dns:
  nameserver-policy:
    '*.wild.example': 223.5.5.5
    'www.*.example.com': 223.5.5.5
    '+.a.example,+.b.example': tls://1.1.1.1
    'geosite:cn,+.mixed.example,private': 1.1.1.1
    '*.*.lan': system
    'a*.bad.example': 1.1.1.1
    '+.dhcp.example': dhcp://en0
`))
	if err != nil {
		t.Fatal(err)
	}
	var pols []string
	for _, pol := range p.DNS.Policy {
		pols = append(pols, pol.Match)
	}
	want := "WILDCARD:*.wild.example WILDCARD:www.*.example.com a.example b.example GEOSITE:cn mixed.example GEOSITE:private WILDCARD:*.*.lan"
	if got := strings.Join(pols, " "); got != want {
		t.Fatalf("policy:\n got %s\nwant %s", got, want)
	}
	if _, err := p.Resolve(nil); err != nil {
		t.Fatalf("imported profile does not resolve: %v", err)
	}
	var items []string
	for _, w := range warns {
		items = append(items, w.Item+": "+w.Reason)
	}
	all := strings.Join(items, "\n")
	for _, w := range []string{"nameserver-policy a*.bad.example", "nameserver-policy +.dhcp.example"} {
		if !strings.Contains(all, w) {
			t.Errorf("missing warning %q in\n%s", w, all)
		}
	}
	if strings.Contains(all, "wild.example") || strings.Contains(all, "mixed") {
		t.Errorf("supported keys warned about:\n%s", all)
	}
}

func TestDNSRemoteDetourField(t *testing.T) {
	p, err := Parse([]byte("dns: {remote: [127.0.0.1], remote_detour: \" Proxy \"}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if p.DNS.RemoteDetour != "" || p.DNS.RemoteDirect() {
		t.Fatalf("proxy is the default, written as nothing: %q", p.DNS.RemoteDetour)
	}
	p, err = Parse([]byte("dns: {remote_detour: DIRECT}\n"))
	if err != nil || !p.DNS.RemoteDirect() {
		t.Fatalf("direct: %v %+v", err, p.DNS)
	}
	b, _ := p.Marshal()
	if !strings.Contains(string(b), "remote_detour: direct") {
		t.Fatalf("not saved:\n%s", b)
	}
	p.DNS.RemoteDetour = "tunnel"
	if _, err := p.Resolve(nil); err == nil || !strings.Contains(err.Error(), "remote_detour") {
		t.Fatalf("unknown value resolved: %v", err)
	}
	for host, want := range map[string]bool{"127.0.0.1": true, "127.1.2.3": true, "::1": true, "[::1]": true, "localhost": true, "LocalHost": true, "dns.localhost": true,
		"::ffff:127.0.0.1": true, "1.1.1.1": false, "10.0.0.53": false, "127.0.0.1.example": false, "": false} {
		if IsLoopbackDNS(host) != want {
			t.Errorf("IsLoopbackDNS(%q) = %v", host, !want)
		}
	}
	for addr, want := range map[string]string{"127.0.0.1:5335": "127.0.0.1", "tls://dns.google": "dns.google", "https://[::1]/dns-query": "::1", "system": "", "1.1.1.1": "1.1.1.1"} {
		if got := DNSServerHost(addr); got != want {
			t.Errorf("DNSServerHost(%q) = %q, want %q", addr, got, want)
		}
	}
}

// Every dns key, upstream's and this fork's, is known and survives a save.
func TestDNSKeysRoundTrip(t *testing.T) {
	typ := reflect.TypeOf(DNS{})
	var keys []string
	for i := range typ.NumField() {
		if key, _, _ := strings.Cut(typ.Field(i).Tag.Get("yaml"), ","); key != "" {
			keys = append(keys, key)
		}
	}
	if want := slices.Sorted(slices.Values(DNSKeys)); !slices.Equal(slices.Sorted(slices.Values(keys)), want) {
		t.Fatalf("DNSKeys %v, the struct has %v", want, keys)
	}
	const y = `dns:
  remote: ["https://1.1.1.1/dns-query"]
  remote_detour: direct
  direct: ["223.5.5.5"]
  proxy_server: ["119.29.29.29"]
  hosts: {nas.test: [10.0.0.2]}
  servers: [{name: work, url: "tls://192.0.2.1", via: DIRECT}]
  policy: [{match: "WILDCARD:*.corp.example", resolver: work}, {match: x.test, server: remote}]
rules: ["MATCH,DIRECT"]
`
	p, err := Parse([]byte(y))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Resolve(nil); err != nil {
		t.Fatal(err)
	}
	out, err := p.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	again, err := Parse(out)
	if err != nil || !reflect.DeepEqual(again.DNS, p.DNS) {
		t.Fatalf("dns changed on save (%v):\n%s", err, out)
	}
	for _, key := range DNSKeys {
		if !strings.Contains(string(out), "    "+key+":") && !strings.Contains(string(out), "  "+key+":") {
			t.Errorf("%s is gone:\n%s", key, out)
		}
	}
}
