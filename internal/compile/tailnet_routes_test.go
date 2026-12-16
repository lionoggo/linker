package compile

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"strings"
	"testing"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	boxrule "github.com/sagernet/sing-box/route/rule"
	M "github.com/sagernet/sing/common/metadata"
)

type simulatedRoute struct {
	outbound    string
	destination M.Socksaddr
	addresses   []netip.Addr
}

// simulateRoute uses the embedded core's rule parser and matcher. DNS and
// outbound dispatch are injected: no listeners, sockets or OS routes are used.
func simulateRoute(t *testing.T, cfg map[string]any, metadata adapter.InboundContext, lookup func(string, string) []netip.Addr) simulatedRoute {
	t.Helper()
	ctx := context.Background()
	logger := log.NewNOPFactory().Logger()
	for _, raw := range rules(cfg) {
		if raw["action"] == "sniff" || raw["action"] == "hijack-dns" {
			continue
		}
		encoded, err := json.Marshal(raw)
		if err != nil {
			t.Fatal(err)
		}
		var options option.Rule
		if err := options.UnmarshalJSONContext(ctx, encoded); err != nil {
			t.Fatalf("decode %s: %v", encoded, err)
		}
		rule, err := boxrule.NewRule(ctx, logger, options, true)
		if err != nil {
			t.Fatalf("construct %s: %v", encoded, err)
		}
		metadata.ResetRuleCache()
		if !rule.Match(&metadata) {
			continue
		}
		switch action := rule.Action().(type) {
		case *boxrule.RuleActionResolve:
			if metadata.Destination.IsDomain() {
				if lookup == nil {
					t.Fatalf("unexpected resolution: %s", encoded)
				}
				metadata.DestinationAddresses = lookup(action.Server, metadata.Destination.Fqdn)
			}
		case *boxrule.RuleActionRoute:
			if action.OverrideAddress.IsValid() {
				metadata.DestinationAddresses = nil
				port := metadata.Destination.Port
				metadata.Destination = action.OverrideAddress
				metadata.Destination.Port = port
			}
			return simulatedRoute{action.Outbound, metadata.Destination, metadata.DestinationAddresses}
		default:
			return simulatedRoute{outbound: rule.Action().Type(), destination: metadata.Destination}
		}
	}
	return simulatedRoute{cfg["route"].(map[string]any)["final"].(string), metadata.Destination, metadata.DestinationAddresses}
}

func tailnetOutboundTag(t *testing.T, cfg map[string]any) string {
	t.Helper()
	var tag string
	for _, raw := range cfg["outbounds"].([]any) {
		o := raw.(map[string]any)
		if o["type"] == TypeTailscaleDirect {
			if tag != "" {
				t.Fatal("multiple bound tailnet outbounds")
			}
			tag = o["tag"].(string)
		}
	}
	return tag
}

func TestTailnetDirectPlatformCapabilities(t *testing.T) {
	for _, platform := range []string{"", PlatformDarwin, PlatformWindows, PlatformLinux, PlatformIOS, PlatformAndroid} {
		for _, tun := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/tun=%v", platform, tun), func(t *testing.T) {
				cfg := build(t, fmt.Sprintf("tun: %v\ntun_preserve_tailscale: true\nrules: ['MATCH,DIRECT']\n", tun), Options{Platform: platform})
				effective := platform
				tag := tailnetOutboundTag(t, cfg)
				if (tag != "") != (effective == PlatformDarwin) {
					t.Fatalf("platform %q generated tailnet outbound %q", effective, tag)
				}
				for _, network := range []string{"tcp", "udp", "icmp"} {
					for _, ip := range []string{"100.70.0.1", "fd7a:115c:a1e0::1"} {
						meta := adapter.InboundContext{Network: network, Destination: M.ParseSocksaddrHostPort(ip, 443)}
						got := simulateRoute(t, cfg, meta, nil)
						want := "DIRECT"
						if tag != "" && network != "icmp" {
							want = tag
						}
						if got.outbound != want {
							t.Fatalf("%s/%s: outbound %q, want %q", network, ip, got.outbound, want)
						}
					}
				}
				if effective != PlatformDarwin {
					for _, raw := range rules(cfg) {
						if strings.Contains(mustJSON(t, raw), TagTailscaleDirect) {
							t.Fatalf("unsupported platform has a tailnet route: %v", raw)
						}
					}
				}
			})
		}
	}
}

func TestTailnetGlobalOnlyNarrowsExistingDirect(t *testing.T) {
	for _, policy := range []string{"Proxy", "REJECT", "DIRECT"} {
		cfg := build(t, base+"mode: global\nglobal: "+policy+"\ntun_preserve_tailscale: true\n", Options{Platform: PlatformDarwin})
		tag := tailnetOutboundTag(t, cfg)
		for _, tc := range []struct {
			ip      string
			private bool
			tailnet bool
		}{
			{"100.64.0.0", false, true},
			{"100.127.255.255", false, true},
			{"100.63.255.255", false, false},
			{"100.128.0.0", false, false},
			{"fd7a:115c:a1e0::1", true, true},
			{"fd7a:115c:a1e1::1", true, false},
			{"10.0.0.1", true, false},
			{"2001:db8::1", false, false},
		} {
			for _, network := range []string{"tcp", "udp", "icmp"} {
				t.Run(policy+"/"+tc.ip+"/"+network, func(t *testing.T) {
					want := policy
					if tc.private {
						want = "DIRECT"
					}
					if tc.tailnet && network != "icmp" && (tc.private || policy == "DIRECT") {
						want = tag
					}
					got := simulateRoute(t, cfg, adapter.InboundContext{Network: network, Destination: M.ParseSocksaddrHostPort(tc.ip, 443)}, nil)
					if got.outbound != want {
						t.Fatalf("outbound %q, want %q", got.outbound, want)
					}
				})
			}
		}
	}
}

func TestTailnetAliasKeepsOriginalRewrite(t *testing.T) {
	for _, extra := range []string{
		"rules: ['DOMAIN,old.test,DIRECT', 'MATCH,Proxy']\n",
		"rules: ['MATCH,DIRECT']\n",
		"mode: direct\n",
		"mode: global\nglobal: DIRECT\n",
	} {
		cfg := build(t, base+extra+`tun_preserve_tailscale: true
dns:
  hosts: {old.test: new.test, "*.alias.test": new.test}
  policy: [{match: old.test, server: udp://100.100.100.100}]
`, Options{Platform: PlatformDarwin})
		meta := adapter.InboundContext{Network: "tcp", Destination: M.ParseSocksaddrHostPort("old.test", 443)}
		for _, ip := range []string{"100.70.0.1", "fd7a:115c:a1e0::1"} {
			meta.DestinationAddresses = []netip.Addr{netip.MustParseAddr(ip)}
			got := simulateRoute(t, cfg, meta, nil)
			if got.outbound != "DIRECT" || got.destination.Fqdn != "new.test" || len(got.addresses) != 0 {
				t.Fatalf("alias lost its rewrite: %+v", got)
			}
		}
		// Even if an alias reaches a narrowing rule with an old resolved
		// address, its original name must be explicitly excluded.
		for _, name := range []string{"old.test", "peer.alias.test"} {
			meta.Destination = M.ParseSocksaddrHostPort(name, 443)
			for _, raw := range rules(cfg) {
				if raw["outbound"] != tailnetOutboundTag(t, cfg) {
					continue
				}
				encoded, _ := json.Marshal(raw)
				var options option.Rule
				if err := options.UnmarshalJSONContext(context.Background(), encoded); err != nil {
					t.Fatal(err)
				}
				rule, err := boxrule.NewRule(context.Background(), log.NewNOPFactory().Logger(), options, true)
				if err != nil {
					t.Fatal(err)
				}
				meta.ResetRuleCache()
				if rule.Match(&meta) {
					t.Fatalf("alias %q matched narrowing: %v", name, raw)
				}
			}
		}
	}
}

func TestTailnetStaticDirectResolutionAndPriority(t *testing.T) {
	for _, extra := range []string{
		"rules: ['DOMAIN-SUFFIX,ts.net,DIRECT', 'MATCH,Proxy']\n",
		"rules: ['MATCH,DIRECT']\n",
		"mode: direct\n",
		"mode: global\nglobal: DIRECT\n",
	} {
		for _, policy := range []string{"", "  policy: [{match: ts.net, server: direct}]\n", "  policy: [{match: ts.net, server: udp://100.100.100.100}]\n"} {
			cfg := build(t, base+extra+"tun_preserve_tailscale: true\ndns:\n  direct: [100.100.100.100]\n  remote: [1.1.1.1]\n"+policy, Options{Platform: PlatformDarwin})
			for _, ip := range []string{"100.70.0.1", "fd7a:115c:a1e0::1", "203.0.113.1", "10.0.0.1"} {
				for _, network := range []string{"tcp", "udp"} {
					calls := 0
					lookup := func(server, host string) []netip.Addr {
						calls++
						wantServer := TagDNSDirect
						if strings.Contains(policy, "server: udp") {
							wantServer = "" // DNS rules select the explicit policy
						}
						if host != "peer.ts.net" || server != wantServer {
							t.Fatalf("lookup %q via %q, want %q", host, server, wantServer)
						}
						return []netip.Addr{netip.MustParseAddr(ip)}
					}
					got := simulateRoute(t, cfg, adapter.InboundContext{Network: network, Destination: M.ParseSocksaddrHostPort("peer.ts.net", 443)}, lookup)
					want := "DIRECT"
					if strings.HasPrefix(ip, "100.") || strings.HasPrefix(ip, "fd7a:") {
						want = tailnetOutboundTag(t, cfg)
					}
					if calls != 1 || got.outbound != want {
						t.Fatalf("%s/%s: %+v, lookups=%d, want %q with one lookup", network, ip, got, calls, want)
					}
				}
			}
		}
	}
	cfg := build(t, base+`tun_preserve_tailscale: true
dns: {direct: [100.100.100.100], policy: [{match: ts.net, server: udp://100.100.100.100}]}
rules:
  - DOMAIN,blocked.ts.net,REJECT
  - DOMAIN,proxied.ts.net,Proxy
  - DOMAIN-SUFFIX,ts.net,DIRECT
  - MATCH,DIRECT
`, Options{Platform: PlatformDarwin})
	for host, want := range map[string]string{"blocked.ts.net": "reject", "proxied.ts.net": "Proxy"} {
		got := simulateRoute(t, cfg, adapter.InboundContext{Network: "tcp", Destination: M.ParseSocksaddrHostPort(host, 443)}, nil)
		if got.outbound != want {
			t.Fatalf("%s: outbound %q, want %q", host, got.outbound, want)
		}
	}
}

func TestTailnetInternalTagAvoidsActualObjects(t *testing.T) {
	cfg := build(t, `
tun_preserve_tailscale: true
proxies:
  - {name: tailscale-direct, type: socks, server: 127.0.0.1, port: 1080}
  - {name: tailscale-direct-2, type: wireguard, server: 127.0.0.1, port: 51820, wireguard: {private_key: k, local_address: [10.0.0.2/32], peers: [{public_key: p}]}}
groups:
  - {name: tailscale-direct-1, type: select, proxies: [tailscale-direct]}
rules: ['MATCH,DIRECT']
`, Options{Platform: PlatformDarwin})
	tag := tailnetOutboundTag(t, cfg)
	if tag != "tailscale-direct-3" {
		t.Fatalf("allocated tag %q, want tailscale-direct-3", tag)
	}
	seen := map[string]bool{}
	for _, key := range []string{"outbounds", "endpoints"} {
		for _, raw := range cfg[key].([]any) {
			name := raw.(map[string]any)["tag"].(string)
			if seen[name] {
				t.Fatalf("duplicate outbound/endpoint %q", name)
			}
			seen[name] = true
		}
	}
	got := simulateRoute(t, cfg, adapter.InboundContext{Network: "tcp", Destination: M.ParseSocksaddrHostPort("100.70.0.1", 443)}, nil)
	if got.outbound != tag {
		t.Fatalf("route references %q, want allocated tag %q", got.outbound, tag)
	}
}

func TestTailnetDirectHonorsNoResolveCondition(t *testing.T) {
	for _, platform := range []string{PlatformDarwin, PlatformWindows, PlatformLinux, PlatformIOS, PlatformAndroid} {
		for _, policy := range []string{
			"",
			"dns: {policy: [{match: ts.net, server: udp://100.100.100.100}]}\n",
			"dns: {policy: [{match: ts.net, server: remote}], remote: [1.1.1.1]}\n",
		} {
			for _, preserve := range []bool{false, true} {
				cfg := build(t, base+fmt.Sprintf("tun_preserve_tailscale: %v\n", preserve)+policy+`
rules:
  - NOT,((IP-CIDR,10.0.0.0/8,no-resolve)),DIRECT
  - MATCH,Proxy
`, Options{Platform: platform})
				lookups := 0
				lookup := func(_, _ string) []netip.Addr {
					lookups++
					return []netip.Addr{netip.MustParseAddr("203.0.113.5")}
				}
				got := simulateRoute(t, cfg, adapter.InboundContext{Network: "tcp", Destination: M.ParseSocksaddrHostPort("peer.ts.net", 443)}, lookup)
				wantLookups := 0
				if policy != "" && (platform != PlatformDarwin || !preserve) {
					wantLookups = 1 // the pre-existing ordinary DIRECT behavior
				}
				wantOutbound := "DIRECT"
				if platform == PlatformDarwin && preserve {
					wantOutbound = TagTailscaleDirect + "-resolve"
					if policy != "" {
						wantOutbound = TagTailscaleDirect + "-policy"
					}
				}
				if got.outbound != wantOutbound || lookups != wantLookups {
					t.Fatalf("%s/preserve=%v/%s: route=%+v, lookups=%d, want %d", platform, preserve, policy, got, lookups, wantLookups)
				}
			}
		}
	}
}

func TestDeferredDirectRouteBoundary(t *testing.T) {
	cfg := build(t, base+`tun_preserve_tailscale: true
dns:
  policy: [{match: corp.test, server: udp://100.100.100.100}]
  hosts: {alias.corp.test: other.test}
rules:
  - DOMAIN,reject.corp.test,REJECT
  - DOMAIN,proxy.corp.test,Proxy
  - NOT,((IP-CIDR,10.0.0.0/8,no-resolve)),DIRECT
  - MATCH,Proxy
`, Options{Platform: PlatformDarwin})
	for _, tc := range []struct {
		name, network, dest, resolved, want string
	}{
		{"policy", "tcp", "corp.test", "", TagTailscaleDirect + "-policy"},
		{"default", "udp", "other.test", "", TagTailscaleDirect + "-resolve"},
		{"reject", "tcp", "reject.corp.test", "", "reject"},
		{"proxy", "udp", "proxy.corp.test", "", "Proxy"},
		{"alias", "tcp", "alias.corp.test", "", "DIRECT"},
		{"icmp", "icmp", "corp.test", "", "DIRECT"},
		{"literal-direct", "tcp", "100.70.0.1", "", TagTailscaleDirect},
		{"literal-later", "tcp", "10.0.0.1", "", "Proxy"},
		{"resolved-tailnet", "udp", "corp.test", "fd7a:115c:a1e0::1", TagTailscaleDirect},
		{"resolved-non-tailnet", "tcp", "corp.test", "203.0.113.1", "DIRECT"},
		{"resolved-later", "tcp", "corp.test", "10.0.0.1", "Proxy"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			meta := adapter.InboundContext{Network: tc.network, Destination: M.ParseSocksaddrHostPort(tc.dest, 443)}
			if tc.resolved != "" {
				meta.DestinationAddresses = []netip.Addr{netip.MustParseAddr(tc.resolved)}
			}
			got := simulateRoute(t, cfg, meta, nil)
			if got.outbound != tc.want {
				t.Fatalf("route=%+v, want %q", got, tc.want)
			}
		})
	}
}

func TestTailnetStaticDirectPreservesMixedCandidates(t *testing.T) {
	cfg := build(t, base+`tun_preserve_tailscale: true
dns: {direct: [1.1.1.1]}
rules:
  - DOMAIN,peer.test,DIRECT
  - MATCH,Proxy
`, Options{Platform: PlatformDarwin})
	addresses := []netip.Addr{netip.MustParseAddr("100.70.0.1"), netip.MustParseAddr("203.0.113.10")}
	calls := 0
	got := simulateRoute(t, cfg, adapter.InboundContext{Network: "tcp", Destination: M.ParseSocksaddrHostPort("peer.test", 443)},
		func(server, host string) []netip.Addr {
			calls++
			if server != TagDNSDirect || host != "peer.test" {
				t.Fatalf("unexpected resolver: %s / %s", server, host)
			}
			return addresses
		})
	if calls != 1 || got.outbound != tailnetOutboundTag(t, cfg) || len(got.addresses) != 2 ||
		got.addresses[0] != addresses[0] || got.addresses[1] != addresses[1] {
		t.Fatalf("static DIRECT changed its mixed candidates: %+v, lookups=%d", got, calls)
	}
}
