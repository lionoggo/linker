package compile

import (
	"fmt"
	"testing"
)

func TestExternalTailscaleDNSCompilation(t *testing.T) {
	for _, tc := range []struct {
		name, server, extra string
		want                string
	}{
		{"udp", "udp://100.100.100.100:5353", "tun_preserve_tailscale: true\n", TypeTailscaleDNS},
		{"tcp", "tcp://100.100.100.100", "tun_preserve_tailscale: true\n", TypeTailscaleDNS},
		{"bare", "100.100.100.100", "tun_preserve_tailscale: true\n", TypeTailscaleDNS},
		{"disabled", "100.100.100.100", "", "udp"},
		{"public", "1.1.1.1", "tun_preserve_tailscale: true\n", "udp"},
		{"loopback", "udp://127.0.0.1:5353", "tun_preserve_tailscale: true\n", "udp"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := build(t, base+tc.extra+fmt.Sprintf("dns:\n  direct: [1.1.1.1]\n  policy:\n    - {match: tail.test, server: '%s'}\n", tc.server), Options{Platform: PlatformDarwin})
			d := cfg["dns"].(map[string]any)
			s := d["servers"].([]any)[1].(map[string]any)
			if s["type"] != tc.want {
				t.Fatalf("server = %v", s)
			}
			if tc.want == TypeTailscaleDNS {
				r := d["rules"].([]any)[0].(map[string]any)
				if r["disable_cache"] != true || r["disable_optimistic_cache"] != true {
					t.Fatalf("policy cache = %v", r)
				}
				if tc.name == "udp" && (s["network"] != "udp" || s["server_port"] != float64(5353)) {
					t.Fatalf("port/protocol lost: %v", s)
				}
			}
			if d["disable_cache"] != nil {
				t.Fatal("a policy must not disable unrelated DNS caching")
			}
		})
	}
}

func TestExternalTailscaleDNSPrimary(t *testing.T) {
	cfg := build(t, base+"tun_preserve_tailscale: true\ndns:\n  direct: [100.100.100.100]\n  remote: [tcp://100.100.100.100]\n", Options{Platform: PlatformDarwin})
	d := cfg["dns"].(map[string]any)
	for _, server := range d["servers"].([]any) {
		s := server.(map[string]any)
		if s["type"] != TypeTailscaleDNS || s["detour"] != nil {
			t.Fatalf("Quad100 must not use a proxy detour: %v", s)
		}
	}
	if d["disable_cache"] != nil {
		t.Fatal("primary Quad100 must not disable the global cache")
	}
	resolver := cfg["route"].(obj)["default_domain_resolver"].(obj)
	if resolver["disable_cache"] != true || resolver["disable_optimistic_cache"] != true {
		t.Fatalf("the explicit direct resolver must bypass caching: %v", resolver)
	}
	dnsRules := d["rules"].([]any)
	final := dnsRules[len(dnsRules)-1].(obj)
	if final["server"] != TagDNSRemote || final["disable_cache"] != true {
		t.Fatalf("the final resolver must bypass caching: %v", final)
	}
}

func TestExternalTailscaleDNSNonMacKeepsLegacyConfig(t *testing.T) {
	for _, platform := range []string{"", PlatformWindows, PlatformLinux, PlatformIOS, PlatformAndroid} {
		for _, tun := range []bool{false, true} {
			cfg := build(t, base+fmt.Sprintf(`tun: %t
tun_preserve_tailscale: true
dns:
  direct: [100.100.100.100]
  remote: [tcp://100.100.100.100]
  policy: [{match: tail.test, server: 'udp://100.100.100.100:5353'}]
`, tun), Options{Platform: platform})
			dns := cfg["dns"].(obj)
			want := map[any]string{TagDNSDirect: "udp", TagDNSRemote: "tcp", TagDNSPolicy + "1": "udp"}
			for _, raw := range dns["servers"].([]any) {
				server := raw.(obj)
				if typ, ok := want[server["tag"]]; ok && server["type"] != typ {
					t.Fatalf("%s tun=%v rewrote Quad100: %v", platform, tun, server)
				}
				delete(want, server["tag"])
			}
			if len(want) != 0 {
				t.Fatalf("%s tun=%v lost DNS servers: %v", platform, tun, want)
			}
			if dns["disable_cache"] != nil || cfg["route"].(obj)["default_domain_resolver"].(obj)["disable_cache"] != nil {
				t.Fatalf("%s tun=%v changed legacy caching", platform, tun)
			}
		}
	}
}

func TestTailnetDirectPreservesRulePriority(t *testing.T) {
	cfg := build(t, base+`tun_preserve_tailscale: true
dns:
  direct: [1.1.1.1]
  policy: [{match: tail.test, server: udp://100.100.100.100}]
rules:
  - DOMAIN,blocked.tail.test,REJECT
  - DOMAIN-SUFFIX,tail.test,DIRECT
  - MATCH,Proxy
`, Options{Platform: PlatformDarwin})
	reject, specialized, direct := -1, -1, -1
	for i, r := range rules(cfg) {
		if r["action"] == "reject" && r["domain"] == "blocked.tail.test" {
			reject = i
		}
		if r["outbound"] == TagTailscaleDirect {
			specialized = i
		}
		if r["outbound"] == "DIRECT" && r["domain_suffix"] == "tail.test" {
			direct = i
		}
	}
	if reject < 0 || specialized <= reject || direct <= specialized {
		t.Fatalf("rule priority changed: reject=%d tailnet=%d direct=%d", reject, specialized, direct)
	}
	for _, extra := range []string{"", "tun: true\n"} {
		cfg := build(t, base+extra, Options{})
		for _, r := range rules(cfg) {
			if r["outbound"] == TagTailscaleDirect {
				t.Fatal("tailnet direct was not explicitly enabled")
			}
		}
	}
}
