package compile

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/profile"
)

func TestMobilePlatforms(t *testing.T) {
	if !Mobile(PlatformAndroid) || !Mobile(PlatformIOS) || Mobile("") {
		t.Fatal("Mobile")
	}
}

// Without Android-only settings or process rules, Android compiles like
// iOS except that it names the app behind each connection and refuses
// what comes from apps outside its VPN (androidOwnerRules).
func TestAndroidLikeIOSPlusFindProcess(t *testing.T) {
	y := base + "rules:\n  - DOMAIN-SUFFIX,example.com,Proxy\n  - MATCH,Proxy\n"
	ios := build(t, y, Options{Platform: PlatformIOS})
	android := build(t, y, Options{Platform: PlatformAndroid})
	if android["route"].(map[string]any)["find_process"] != true {
		t.Fatal("Android: find_process off")
	}
	route := android["route"].(map[string]any)
	delete(route, "find_process")
	var rules []any
	for _, r := range route["rules"].([]any) {
		if m := r.(map[string]any); m["user_id"] == nil {
			rules = append(rules, r)
		}
	}
	if len(rules) != len(route["rules"].([]any))-1 {
		t.Fatalf("Android: not one owner rule in %v", route["rules"])
	}
	route["rules"] = rules
	a, _ := json.Marshal(ios)
	b, _ := json.Marshal(android)
	if string(a) != string(b) {
		t.Fatalf("iOS:\n%s\nAndroid:\n%s", a, b)
	}
}

// PROCESS-NAME with a package name matches the app on Android; other
// process rules are never-true conditions, with one warning.
func TestAndroidProcessRules(t *testing.T) {
	y := base + `
rules:
  - PROCESS-NAME,org.telegram.messenger,Proxy
  - PROCESS-NAME,Telegram,Proxy
  - PROCESS-PATH,/usr/bin/curl,Proxy
  - MATCH,DIRECT
`
	p, err := profile.Parse([]byte(y))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := SingBox(r, Options{Platform: PlatformAndroid})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(res.JSON(), &m); err != nil {
		t.Fatal(err)
	}
	var pkg, never int
	for _, rule := range rules(m) {
		if rule["package_name"] == "org.telegram.messenger" {
			pkg++
		}
		if rule["domain"] == neverDomain {
			never++
		}
	}
	if pkg != 1 || never != 2 {
		t.Fatalf("package rules %d, never-true %d: %v", pkg, never, rules(m))
	}
	if b := string(res.JSON()); strings.Contains(b, "process_name") || strings.Contains(b, "process_path") {
		t.Fatal(b)
	}
	warned := 0
	for _, w := range res.Warnings {
		if strings.Contains(w, "package name") {
			warned++
		}
	}
	if warned != 1 {
		t.Fatalf("warnings: %q", res.Warnings)
	}
}

// The per-app VPN becomes the TUN inbound's package lists on Android and
// is ignored elsewhere.
func TestAndroidPerApp(t *testing.T) {
	tunOf := func(m map[string]any) map[string]any {
		for _, in := range m["inbounds"].([]any) {
			if in := in.(map[string]any); in["type"] == "tun" {
				return in
			}
		}
		t.Fatal("no tun inbound")
		return nil
	}
	apps := "apps: [org.telegram.messenger, com.android.chrome]"
	for _, tc := range []struct {
		perApp, platform, key string
	}{
		{"include", PlatformAndroid, "include_package"},
		{"exclude", PlatformAndroid, "exclude_package"},
		{"off", PlatformAndroid, ""},
		{"include", PlatformIOS, ""},
	} {
		y := base + "android: {per_app: " + tc.perApp + ", " + apps + "}\n"
		tun := tunOf(build(t, y, Options{Platform: tc.platform}))
		for _, k := range []string{"include_package", "exclude_package"} {
			got, _ := json.Marshal(tun[k])
			want := "null"
			if k == tc.key {
				want = `["org.telegram.messenger","com.android.chrome"]`
			}
			if string(got) != want {
				t.Errorf("%s on %s: %s = %s", tc.perApp, tc.platform, k, got)
			}
		}
	}
	// A desktop ignores it too (and has no tun inbound unless asked).
	desk := build(t, base+"tun: true\nandroid: {per_app: include, "+apps+"}\n", Options{})
	if b, _ := json.Marshal(desk); strings.Contains(string(b), "_package") {
		t.Fatal(string(b))
	}
}

// On Android a plain WireGuard line runs on the AmneziaWG endpoint with
// every setting off (WireGuard on the wire, without sing-box's batches of
// 64 KB buffers); a WARP line with reserved bytes, and every line on the
// other platforms, stays on sing-box's endpoint.
func TestAndroidPlainWireGuardIsUnbatched(t *testing.T) {
	y := `proxies:
  - {name: WG, type: wireguard, server: 203.0.113.1, port: 51820, wireguard: {private_key: aaaa, local_address: [10.0.0.2/32], peers: [{public_key: bbbb}]}}
  - {name: WARP, type: wireguard, server: 203.0.113.2, port: 2408, wireguard: {private_key: aaaa, local_address: [10.0.0.3/32], peers: [{public_key: bbbb, reserved: [1, 2, 3]}]}}
  - {name: AWG, type: wireguard, server: 203.0.113.3, port: 51820, wireguard: {private_key: aaaa, local_address: [10.0.0.4/32], peers: [{public_key: bbbb}], amnezia: {jc: 4, jmin: 40, jmax: 70}}}
groups:
  - {name: Proxy, type: select, proxies: [WG, WARP, AWG]}
rules:
  - MATCH,Proxy
`
	types := func(platform string) map[string]string {
		got := map[string]string{}
		for _, e := range build(t, y, Options{Platform: platform})["endpoints"].([]any) {
			e := e.(map[string]any)
			typ := e["type"].(string)
			if a, ok := e["amnezia"].(map[string]any); ok && len(a) == 0 {
				typ += " (plain)"
			}
			got[e["tag"].(string)] = typ
		}
		return got
	}
	want := map[string]map[string]string{
		PlatformAndroid: {"WG": TypeAmneziaWG + " (plain)", "WARP": "wireguard", "AWG": TypeAmneziaWG},
		PlatformIOS:     {"WG": "wireguard", "WARP": "wireguard", "AWG": TypeAmneziaWG},
		"":              {"WG": "wireguard", "WARP": "wireguard", "AWG": TypeAmneziaWG},
	}
	for platform, w := range want {
		got := types(platform)
		for tag, typ := range w {
			if got[tag] != typ {
				t.Errorf("platform %q: %s is %q, want %q", platform, tag, got[tag], typ)
			}
		}
	}
}
