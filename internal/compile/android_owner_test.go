package compile

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAndroidOwnerRules(t *testing.T) {
	rules := func(y string, opt Options) string {
		cfg := build(t, y, opt)
		b, _ := json.Marshal(cfg["route"].(map[string]any)["rules"])
		return string(b)
	}
	android := Options{Platform: PlatformAndroid, SelfUID: 10123}
	marker := `{"action":"reject","inbound":"tun-in","user_id":[-1]}`
	// Every Android config refuses apps the system cannot name or of
	// another user, after the DNS hijack.
	all := rules("mode: rule\n", android)
	if !strings.Contains(all, marker) || strings.Index(all, marker) < strings.Index(all, "hijack-dns") {
		t.Errorf("no per-app list:\n%s", all)
	}
	ex := rules("mode: rule\nandroid: {per_app: exclude, apps: [org.example.left]}\n", android)
	if !strings.Contains(ex, `{"action":"reject","inbound":"tun-in","package_name":["org.example.left"]}`) {
		t.Errorf("exclude:\n%s", ex)
	}
	in := rules("mode: rule\nandroid: {per_app: include, apps: [org.example.kept]}\n", android)
	if !strings.Contains(in, `{"invert":true,"package_name":["org.example.kept"]},{"invert":true,"user_id":[10123]}`) {
		t.Errorf("include:\n%s", in)
	}
	// Without its own uid Linker cannot let itself through: no include rule.
	if noSelf := rules("mode: rule\nandroid: {per_app: include, apps: [org.example.kept]}\n", Options{Platform: PlatformAndroid}); strings.Contains(noSelf, "org.example.kept") {
		t.Errorf("include without SelfUID:\n%s", noSelf)
	}
	for _, p := range []string{"", PlatformIOS} {
		if r := rules("mode: rule\ntun: true\nandroid: {per_app: exclude, apps: [org.example.left]}\n", Options{Platform: p}); strings.Contains(r, `"user_id"`) || strings.Contains(r, "org.example.left") {
			t.Errorf("platform %q:\n%s", p, r)
		}
	}
}
