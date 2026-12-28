package compile

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/profile"
)

// On iOS the only inbound is the Packet Tunnel's TUN, whatever the
// profile's tun setting, and desktop-only pieces are left out.
func TestIOSInboundsAndDesktopOnlyParts(t *testing.T) {
	y := base + `
tun_preserve_tailscale: true
rules:
  - PROCESS-NAME,Telegram,Proxy
  - IN-USER,work,Proxy
  - MATCH,Proxy
`
	opt := Options{Platform: PlatformIOS, TUNDNS: "127.0.0.1:53", Controller: "127.0.0.1:9999", Secret: "s"}
	p, err := profile.Parse([]byte(y))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.TUN {
		t.Fatal("test profile should not ask for enhanced mode itself")
	}
	res, err := SingBox(r, opt)
	if err != nil {
		t.Fatal(err)
	}
	if r.TUN {
		t.Fatal("SingBox changed the caller's resolved profile")
	}
	var m map[string]any
	if err := json.Unmarshal(res.JSON(), &m); err != nil {
		t.Fatal(err)
	}
	ins := m["inbounds"].([]any)
	if len(ins) != 1 {
		t.Fatalf("want only the tun inbound, got %v", ins)
	}
	tun := ins[0].(map[string]any)
	if tun["type"] != "tun" || tun["auto_route"] != true || tun["strict_route"] != nil {
		t.Fatalf("tun inbound: %v", tun)
	}
	if tun["route_exclude_address"] == nil {
		t.Fatal("tailscale ranges should still be excluded from the tunnel")
	}
	route := m["route"].(map[string]any)
	if route["find_process"] != nil {
		t.Fatal("find_process on iOS")
	}
	if m["experimental"] != nil {
		if exp := m["experimental"].(map[string]any); exp["clash_api"] != nil {
			t.Fatal("clash_api on iOS")
		}
	}
	b := string(res.JSON())
	for _, s := range []string{"process_name", "dns-in", "dhcp", "mixed-in", "browser-in"} {
		if strings.Contains(b, s) {
			t.Errorf("iOS config contains %q", s)
		}
	}
	var procWarn, userWarn bool
	for _, w := range res.Warnings {
		procWarn = procWarn || strings.Contains(w, "PROCESS-NAME")
		userWarn = userWarn || strings.Contains(w, "IN-USER")
	}
	if !procWarn || !userWarn {
		t.Fatalf("warnings: %q", res.Warnings)
	}
	// The process rule stays in place, as a condition that is never true.
	found := false
	for _, rule := range rules(m) {
		if rule["domain"] == neverDomain && rule["outbound"] == "Proxy" {
			found = true
		}
	}
	if !found {
		t.Fatalf("process rule missing: %v", rules(m))
	}
}

// NOT of a process condition: on iOS the app is unknown, so the inverted
// never-true condition is always true, which keeps logical rules valid.
func TestIOSProcessInsideLogicalRule(t *testing.T) {
	y := base + `
rules:
  - AND,((DOMAIN-SUFFIX,example.com),(NOT,((PROCESS-NAME,Safari)))),Proxy
  - MATCH,DIRECT
`
	m := build(t, y, Options{Platform: PlatformIOS})
	b, _ := json.Marshal(rules(m))
	if !strings.Contains(string(b), `"invert":true`) || !strings.Contains(string(b), neverDomain) {
		t.Fatal(string(b))
	}
}

// The local DNS server stays local on iOS (the extension's own lookups do
// not enter its tunnel) instead of becoming DHCP as on a desktop.
func TestIOSKeepsLocalDNS(t *testing.T) {
	y := base + "dns:\n  direct: [system]\n"
	desk := build(t, y+"tun: true\n", Options{})
	ios := build(t, y, Options{Platform: PlatformIOS})
	kind := func(m map[string]any) string {
		for _, s := range m["dns"].(map[string]any)["servers"].([]any) {
			if s.(map[string]any)["tag"] == TagDNSDirect {
				return s.(map[string]any)["type"].(string)
			}
		}
		return ""
	}
	// The desktop asks the hosts file and the system's per-domain
	// resolvers, then the network's DHCP server with public fallbacks
	// (systemResolver, #445, #290); the iPhone its system resolver.
	if kind(desk) != TypeDNSSystem || kind(ios) != "local" {
		t.Fatalf("desktop %q, iOS %q", kind(desk), kind(ios))
	}
}
