package compile

import (
	"fmt"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/profile"
)

// tailnetLineProfile has lines whose servers are on the tailnet (IPv4,
// IPv6 and a WireGuard peer), one on the internet, and one dialled through
// another line (V2EX #247).
const tailnetLineProfile = `
proxies:
  - {name: TS4, type: trojan, server: 100.101.102.103, port: 443, password: pw}
  - {name: TS6, type: trojan, server: "fd7a:115c:a1e0::1", port: 443, password: pw}
  - {name: WG, type: wireguard, server: 100.64.0.9, port: 51820, wireguard: {private_key: k, local_address: [10.0.0.2/32], peers: [{public_key: p}]}}
  - {name: HK, type: trojan, server: hk.example.com, port: 443, password: pw}
  - {name: Behind, type: trojan, server: 100.101.102.104, port: 443, password: pw}
groups:
  - {name: Proxy, type: select, proxies: [TS4, TS6, WG, HK, Behind, DIRECT]}
rules: ["MATCH,Proxy"]
via: {Behind: HK}
`

func dialer(t *testing.T, m map[string]any, tag string) map[string]any {
	t.Helper()
	for _, key := range []string{"outbounds", "endpoints"} {
		list, _ := m[key].([]any)
		for _, o := range list {
			if o := o.(map[string]any); o["tag"] == tag {
				return o
			}
		}
	}
	t.Fatalf("no %s", tag)
	return nil
}

func TestTailnetLinesDialThroughTailscale(t *testing.T) {
	for _, platform := range []string{PlatformLinux, PlatformWindows, ""} {
		t.Run("unbound on "+platform, func(t *testing.T) {
			m := build(t, tailnetLineProfile, Options{Platform: platform})
			for tag, key := range map[string]string{"TS4": "inet4_bind_address", "TS6": "inet6_bind_address", "WG": "inet4_bind_address"} {
				d := dialer(t, m, tag)
				if d["detour"] != nil {
					t.Fatalf("%s has a detour: %v", tag, d)
				}
				if want := map[string]string{"inet4_bind_address": "0.0.0.0", "inet6_bind_address": "::"}[key]; d[key] != want {
					t.Fatalf("%s: %s = %v, want %s: %v", tag, key, d[key], want, d)
				}
			}
			for _, tag := range []string{"HK", "Behind"} {
				d := dialer(t, m, tag)
				if d["inet4_bind_address"] != nil || d["inet6_bind_address"] != nil {
					t.Fatalf("%s changed: %v", tag, d)
				}
			}
		})
	}
	t.Run("bound on macOS", func(t *testing.T) {
		m := build(t, tailnetLineProfile, Options{Platform: PlatformDarwin})
		tag := TagTailscaleDirect + "-lines"
		if o := dialer(t, m, tag); o["type"] != TypeTailscaleDirect {
			t.Fatalf("%s: %v", tag, o)
		}
		for _, line := range []string{"TS4", "TS6", "WG"} {
			if d := dialer(t, m, line); d["detour"] != tag || d["inet4_bind_address"] != nil {
				t.Fatalf("%s: %v", line, d)
			}
		}
		if d := dialer(t, m, "HK"); d["detour"] != nil {
			t.Fatalf("HK: %v", d)
		}
		if d := dialer(t, m, "Behind"); d["detour"] != "HK" {
			t.Fatalf("Behind is no longer dialled through HK: %v", d)
		}
		// No route rule uses the lines' outbound.
		for _, r := range rules(m) {
			if r["outbound"] == tag {
				t.Fatalf("a rule routes to %s: %v", tag, r)
			}
		}
	})
	t.Run("macOS with the Tailscale bypass shares its outbound", func(t *testing.T) {
		m := build(t, tailnetLineProfile+"tun: true\ntun_preserve_tailscale: true\n", Options{Platform: PlatformDarwin})
		if d := dialer(t, m, "TS4"); d["detour"] != TagTailscaleDirect {
			t.Fatalf("TS4: %v", d)
		}
		for _, o := range m["outbounds"].([]any) {
			if o.(map[string]any)["tag"] == TagTailscaleDirect+"-lines" {
				t.Fatal("a second bound outbound")
			}
		}
	})
	t.Run("phones unchanged", func(t *testing.T) {
		for _, platform := range []string{PlatformIOS, PlatformAndroid} {
			m := build(t, tailnetLineProfile, Options{Platform: platform})
			if d := dialer(t, m, "TS4"); d["detour"] != nil || d["inet4_bind_address"] != nil {
				t.Fatalf("%s: %v", platform, d)
			}
		}
	})
}

// Enhanced mode leaves the tailnet lines' servers out of the TUN routes,
// so their dials never come back in; lines elsewhere add nothing.
func TestTailnetLinesStayOutOfTheTUN(t *testing.T) {
	m := build(t, tailnetLineProfile+"tun: true\n", Options{Platform: PlatformLinux})
	got := fmt.Sprint(tunInbound(t, m)["route_exclude_address"])
	if want := "[100.101.102.103/32 fd7a:115c:a1e0::1/128 100.64.0.9/32]"; got != want {
		t.Fatalf("route_exclude_address %s, want %s", got, want)
	}
	m = build(t, base+"tun: true\n", Options{Platform: PlatformLinux})
	if ex := tunInbound(t, m)["route_exclude_address"]; ex != nil {
		t.Fatalf("no tailnet line, yet %v", ex)
	}
}

// An older Helper does not take an unbound line: the lines stay as they
// were, with a warning, and the TUN keeps its routes. macOS needs nothing
// new from the Helper.
func TestTailnetLinesWaitForTheHelper(t *testing.T) {
	p, err := profile.Parse([]byte(tailnetLineProfile + "tun: true\n"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := SingBox(r, Options{Platform: PlatformWindows, NoUnboundDial: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(res.Warnings, "\n"), "until the Linker Helper is updated") {
		t.Fatalf("no warning: %v", res.Warnings)
	}
	if b := string(res.JSON()); strings.Contains(b, "bind_address") || strings.Contains(b, "route_exclude_address") {
		t.Fatalf("unbound lines for an older Helper:\n%s", b)
	}
	m := build(t, tailnetLineProfile, Options{Platform: PlatformDarwin, NoUnboundDial: true})
	if d := dialer(t, m, "TS4"); d["detour"] != TagTailscaleDirect+"-lines" {
		t.Fatalf("macOS: %v", d)
	}
}
