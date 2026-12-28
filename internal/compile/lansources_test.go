package compile

import (
	"net/netip"
	"slices"
	"testing"
)

// lanSourceCIDRs is the allowed source list of the first route rule when
// that rule refuses other sources on the LAN ports; nil otherwise.
func lanSourceCIDRs(t *testing.T, cfg map[string]any) (inbounds, cidrs []string) {
	t.Helper()
	route, _ := cfg["route"].(map[string]any)
	rules, _ := route["rules"].([]any)
	if len(rules) == 0 {
		return nil, nil
	}
	r, _ := rules[0].(map[string]any)
	if r["type"] != "logical" || r["action"] != "reject" {
		return nil, nil
	}
	sub := r["rules"].([]any)
	for _, x := range sub[0].(map[string]any)["inbound"].([]any) {
		inbounds = append(inbounds, x.(string))
	}
	for _, x := range sub[1].(map[string]any)["source_ip_cidr"].([]any) {
		cidrs = append(cidrs, x.(string))
	}
	return inbounds, cidrs
}

func TestLANSourceRule(t *testing.T) {
	opt := Options{LANSources: []netip.Prefix{
		netip.MustParsePrefix("2001:db8:1::/64"),
		netip.MustParsePrefix("192.168.1.0/24"), // inside 192.168.0.0/16 already
		netip.MustParsePrefix("203.0.113.0/24"),
	}}
	const open = "mode: rule\nallow_lan: true\nhttp_listen: 127.0.0.1:17893\n"
	ins, cidrs := lanSourceCIDRs(t, build(t, open, opt))
	if !slices.Equal(ins, []string{TagMixedIn, TagHTTPIn}) {
		t.Errorf("inbounds %v", ins)
	}
	for _, want := range []string{"127.0.0.0/8", "::ffff:127.0.0.0/104", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "169.254.0.0/16", "100.64.0.0/10", "::1/128", "fc00::/7", "fe80::/10", "2001:db8:1::/64", "203.0.113.0/24", "::ffff:203.0.113.0/120"} {
		if !slices.Contains(cidrs, want) {
			t.Errorf("%s missing from %v", want, cidrs)
		}
	}
	if slices.Contains(cidrs, "192.168.1.0/24") {
		t.Errorf("a prefix inside a private range is listed again: %v", cidrs)
	}
	for name, y := range map[string]string{
		"allow_lan off":  "mode: rule\n",
		"a LAN password": "mode: rule\nallow_lan: true\nlan_auth: {username: phone, password: pw}\n",
	} {
		if ins, _ := lanSourceCIDRs(t, build(t, y, opt)); ins != nil {
			t.Errorf("%s: a source rule for %v", name, ins)
		}
	}
	for _, platform := range []string{PlatformAndroid, PlatformIOS} {
		if ins, _ := lanSourceCIDRs(t, build(t, open, Options{Platform: platform})); ins != nil {
			t.Errorf("%s (no proxy port): a source rule for %v", platform, ins)
		}
	}
}
