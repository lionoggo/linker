package profile

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const namedDNSProfile = `
dns:
  servers:
    - {name: service-doh, url: "https://192.0.2.1/test%2Fendpoint", via: Service}
    - {name: direct-doh, url: "https://192.0.2.2/", via: DIRECT}
  policy:
    - {match: "+.Example.Test", resolver: service-doh}
    - {match: "GEOSITE:CN", resolver: direct-doh}
    - {match: corp.test, server: "10.0.0.53"}
proxies:
  - {name: Line, type: socks, server: 192.0.2.3, port: 1080}
groups:
  - {name: Service, type: select, proxies: [Line, REJECT]}
rules: ['MATCH,DIRECT']
`

func resolveNamedDNSProfile(y string) (*Resolved, error) {
	p, err := Parse([]byte(y))
	if err != nil {
		return nil, err
	}
	return p.Resolve(nil)
}

func TestNamedDNSValidationAndRoundTrip(t *testing.T) {
	r, err := resolveNamedDNSProfile(namedDNSProfile)
	if err != nil {
		t.Fatal(err)
	}
	if r.DNS.Policy[0].Match != "example.test" || r.DNS.Policy[1].Match != "GEOSITE:cn" ||
		!reflect.DeepEqual(r.DNSDetourPolicies(), map[string]bool{"Service": true, "Line": true, "REJECT": true}) {
		t.Fatal("invalid resolved DNS policy or outbound graph")
	}
	yaml, _ := r.Profile.Marshal()
	got, err := resolveNamedDNSProfile(string(yaml))
	if err != nil || !reflect.DeepEqual(got.DNS, r.DNS) {
		t.Fatal("YAML did not preserve the policy, URL and via")
	}
	blob, _ := json.Marshal(r.DNS)
	var d DNS
	if err := json.Unmarshal(blob, &d); err != nil || !reflect.DeepEqual(d, r.DNS) {
		t.Fatal("JSON did not preserve DNS settings")
	}

	for _, tc := range []struct{ name, old, new, err string }{
		{"missing via", "via: Service", "via: ''", "via is required"},
		{"tailnet off", "via: Service", "via: TAILNET", "does not name a known"},
		{"direct member", "[Line, REJECT]", "[Line, DIRECT]", "can reach DIRECT"},
		{"nested DIRECT", "[Line, REJECT]", "[Line, Sub]}\n  - {name: Sub, type: select, proxies: [DIRECT]", "can reach DIRECT"},
		{"per-destination", "Service, type: select", "Service, type: load-balance", "chooses by destination"},
		{"speed picking can undo REJECT", "Service, type: select", "Service, type: select, pick: speed", "uses background speed picking"},
		{"unknown resolver", "resolver: service-doh", "resolver: missing", "unknown resolver"},
		{"two choices", "resolver: service-doh", "resolver: service-doh, server: direct", "set only one"},
		{"inline via", `server: "10.0.0.53"`, `server: "10.0.0.53", via: Service`, "expected only match, server, resolver"},
		{"legacy URL fragment", `server: "10.0.0.53"`, `server: "udp://10.0.0.53#Service"`, "fragments do not select"},
		{"via typo", "via: Service", "detour: Service", "expected only name, url, via"},
		{"dns field typo", "  policy:", "  policys:", "expected only direct, remote, remote_detour, proxy_server, hosts, servers, policy"},
		{"duplicate name", "name: direct-doh", "name: service-doh", "duplicate resolver name"},
		{"masked url", "test%2Fendpoint", "%E2%80%A6", "enter the full DNS URL"},
		{"malformed endpoint", "192.0.2.1/test%2Fendpoint", "192.0.2.1/fixture-secret%XX", "want a DNS URL"},
		{"wrong endpoint type", `"https://192.0.2.1/test%2Fendpoint"`, `[fixture-secret]`, "DNS resolver fields must be strings"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := resolveNamedDNSProfile(strings.Replace(namedDNSProfile, tc.old, tc.new, 1))
			if err == nil || !strings.Contains(err.Error(), tc.err) || strings.Contains(err.Error(), "fixture-secret") {
				t.Fatalf("want a redacted validation error containing %q", tc.err)
			}
		})
	}
	// Filtered nodes disappearing must not activate the legacy empty-group DIRECT.
	r, err = resolveNamedDNSProfile(strings.Replace(namedDNSProfile, "proxies: [Line, REJECT]", "proxies: []", 1))
	if err != nil || !slices.Equal(r.Groups[0].Members, []string{PolicyReject}) {
		t.Fatalf("empty detour group should contain only REJECT: %v", err)
	}
	for _, malformed := range []string{
		`{"servers":[{"name":"work","url":["fixture-secret"],"via":"DIRECT"}]}`,
		`{"servers":[{"name":"work","url":"https://192.0.2.1","fixture-secret":true}]}`,
		`{"policy":[{"match":"example.test","server":"10.0.0.1","via":"fixture-secret"}]}`,
	} {
		err := json.Unmarshal([]byte(malformed), new(DNS))
		if err == nil || strings.Contains(err.Error(), "fixture-secret") {
			t.Fatal("malformed JSON accepted or exposed a field")
		}
	}
}

func TestNamedDNSResolverURLs(t *testing.T) {
	for _, tc := range []struct {
		raw, via string
		valid    bool
	}{
		{"https://192.0.2.1/", "Select", true},
		{"h3://[2001:db8::1]:8443/test%2Fpath", "Select", true},
		{"tls://192.0.2.1", "Select", true},
		{"quic://192.0.2.1", "Select", true},
		{"tcp://192.0.2.1:53", "Select", true},
		{"udp://192.0.2.1", PolicyReject, true},
		{"udp://100.100.100.100", PolicyDirect, true},
		{"tcp://[::ffff:100.100.100.100]", PolicyDirect, true},
		{"tcp://[fd7a:115c:a1e0::53]", "Select", false},
		{"udp://100.100.100.100", "Select", false},
		{"https://100.100.100.100", PolicyDirect, false},
		{"https://dns.example.test/dns-query", "Select", false},
		{"https://192.0.2.1/dns-query?", "Select", false},
		{"https://192.0.2.1/dns-query?fixture-secret", "Select", false},
		{"https://fixture-secret@192.0.2.1", "Select", false},
		{"https://192.0.2.1/#fixture-secret", "Select", false},
		{"https://192.0.2.1:0", "Select", false},
		{"https://192.0.2.1:65536", "Select", false},
		{"tls://192.0.2.1/", "Select", false},
		{"udp://[::ffff:0.0.0.0]", "Select", false},
		{"udp://[fe80::1%25en0]", "Select", false},
		{"system", PolicyDirect, false},
		{"tailscale://quad100", PolicyDirect, false},
	} {
		_, err := ParseDNSResolverURL(tc.raw, tc.via)
		if (err == nil) != tc.valid || err != nil && strings.Contains(err.Error(), "fixture-secret") {
			t.Fatalf("unexpected resolver validation for scheme %q: want valid=%t", strings.Split(tc.raw, ":")[0], tc.valid)
		}
	}
}

func TestImportNamedDNSDetour(t *testing.T) {
	p, warnings, err := ClashForImport([]byte(`
proxies: [{name: Line, type: socks5, server: 192.0.2.1, port: 1080}]
proxy-groups: [{name: Service, type: select, proxies: [Line, REJECT]}]
rules: ['MATCH,DIRECT']
dns:
  respect-rules: true
  fallback: [1.1.1.1]
  nameserver-policy:
    "+.protected.test,protected2.test": "https://192.0.2.5/dns-query#Service"
    corp.test: "10.0.0.53#DIRECT"
    unsupported.test: "https://192.0.2.1/fixture-secret#RULES"
    ambiguous.test: ["https://192.0.2.1/fixture-secret#Service", 8.8.8.8]
    inherited.test: 10.0.0.53
    bootstrap.test: "https://test.invalid/fixture-secret#Service"
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.DNS.Servers) != 2 || len(p.DNS.Policy) != 3 ||
		p.DNS.Servers[0].Via != "Service" || p.DNS.Policy[0].Resolver != p.DNS.Servers[0].Name ||
		p.DNS.Policy[1].Resolver != p.DNS.Policy[0].Resolver ||
		p.DNS.Servers[1].Via != PolicyDirect || p.DNS.Servers[1].URL != "udp://10.0.0.53" {
		t.Fatal("import did not preserve explicit egress and sharing")
	}
	b, _ := json.Marshal(warnings)
	for _, want := range []string{"respect-rules", "dns.fallback", "unsupported.test", "ambiguous.test", "inherited.test", "bootstrap.test"} {
		if !strings.Contains(string(b), want) || strings.Contains(string(b), "fixture-secret") {
			t.Fatalf("expected a redacted warning for %q", want)
		}
	}
	kept, _ := ImportLocal(Default(), p, nil)
	adopted, _ := ImportLocal(Default(), p, []string{LocalDNSPolicy})
	if len(kept.DNS.Servers) != 0 || !slices.Equal(p.DNS.Servers, adopted.DNS.Servers) || !slices.Equal(p.DNS.Policy, adopted.DNS.Policy) {
		t.Fatal("import should adopt named resolvers with their policies as one setting")
	}
}

func TestImportNamedDNSAliasesAndH3Preference(t *testing.T) {
	p, warnings, err := ClashForImport([]byte(`
proxies: [{name: Line, type: socks5, server: 192.0.2.1, port: 1080}]
proxy-groups: [{name: Service, type: select, proxies: [Line]}]
rules: ['MATCH,DIRECT']
x-dns-endpoint: &direct "h3://192.0.2.1/fixture-private#Service"
x-dns-map: &policies
  protected.test: *direct
  preferred-h3.test: "HTTPS://192.0.2.2/fixture-private#Service"
  mixed.test: [*direct, "8.8.8.8"]
dns:
  prefer-h3: true
  nameserver-policy: *policies
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.DNS.Servers) != 1 || len(p.DNS.Policy) != 1 || p.DNS.Policy[0].Match != "protected.test" ||
		p.DNS.Policy[0].Resolver != p.DNS.Servers[0].Name || p.DNS.Servers[0].Via != "Service" {
		t.Fatal("an aliased endpoint did not keep its actual outbound")
	}
	b, _ := json.Marshal(warnings)
	if !strings.Contains(string(b), "preferred-h3.test") || !strings.Contains(string(b), "mixed.test") || strings.Contains(string(b), "fixture-private") {
		t.Fatal("unsupported DNS semantics were flattened or the URL path was disclosed")
	}
}

func TestSurgeDNSImportDoesNotFlattenDynamicEgress(t *testing.T) {
	p, warnings, err := SurgeForImport([]byte(`
[General]
encrypted-dns-follow-outbound-mode = true
encrypted-dns-server = https://192.0.2.1/fixture-secret
[Proxy]
Line = socks5, 192.0.2.3, 1080
[Host]
corp.test = server:10.0.0.53
protected.test = server:https://192.0.2.2/fixture-secret
unsupported.test = server:10.0.0.1, server:10.0.0.2
[Rule]
FINAL,DIRECT
`))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.DNS.Policy) != 1 || p.DNS.Policy[0].Match != "corp.test" || p.DNS.Policy[0].Server != "10.0.0.53" || len(p.DNS.Servers) != 0 {
		t.Fatal("import did not preserve just the expressible DNS policy")
	}
	b, _ := json.Marshal(warnings)
	for _, want := range []string{"global encrypted DNS", "following the outbound mode", "not imported as DIRECT", "lists are not imported"} {
		if !strings.Contains(string(b), want) || strings.Contains(string(b), "fixture-secret") {
			t.Fatalf("expected a redacted warning about %q", want)
		}
	}
}

// Older imports stored mihomo's "#outbound" suffix, which was ignored.
func TestStripLegacyDNSFragments(t *testing.T) {
	p := Default()
	p.DNS.Policy = []DNSPolicy{
		{Match: "openai.com", Server: "https://1.1.1.1/dns-query#Proxy"},
		{Match: "corp.test", Server: "10.0.0.53"},
		{Match: "direct.test", Server: DNSServerDirect},
	}
	if got := p.StripLegacyDNSFragments(); !slices.Equal(got, []string{"openai.com"}) {
		t.Fatalf("changed %v", got)
	}
	if p.DNS.Policy[0].Server != "https://1.1.1.1/dns-query" || p.DNS.Policy[1].Server != "10.0.0.53" {
		t.Fatal("fragment not stripped, or another server changed")
	}
	if _, err := p.Resolve(nil); err != nil {
		t.Fatalf("migrated profile does not validate: %v", err)
	}
}

// Unknown dns keys must not stop the profile from loading (Linker would not
// start), but must keep it from validating: a typo would drop policies.
func TestUnknownDNSKeysLoadButDoNotValidate(t *testing.T) {
	p, err := Parse([]byte("dns:\n  enable: true\n  direct: [system]\n"))
	if err != nil {
		t.Fatalf("unknown dns key refused at load: %v", err)
	}
	out, _ := p.Marshal()
	if !strings.Contains(string(out), "enable: true") {
		t.Fatal("unknown dns key was not preserved")
	}
	if _, err := p.Resolve(nil); err == nil || !strings.Contains(err.Error(), "unknown key enable") {
		t.Fatalf("unknown dns key validated: %v", err)
	}
	var d DNS
	if err := json.Unmarshal([]byte(`{"enable":true,"direct":["system"]}`), &d); err != nil || len(d.Direct) != 1 {
		t.Fatalf("JSON with an unknown dns key: %v", err)
	}
	// Entries stay strict: an unknown key there could change where DNS goes.
	if _, err := Parse([]byte("dns:\n  policy: [{match: a.test, server: 10.0.0.1, via: X}]\n")); err == nil {
		t.Fatal("unknown policy key accepted")
	}
}
