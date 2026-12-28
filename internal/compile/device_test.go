package compile

import "testing"

func TestOldHelperMACFallbackNeverUsesEmptyMatcher(t *testing.T) {
	for _, ips := range [][]string{nil, {"192.0.2.20/32", "2001:db8::20/128"}} {
		m := build(t, base+"rules: [\"SRC-MAC,02:00:00:00:00:01,DIRECT\", \"MATCH,Proxy\"]\n", Options{DeviceMACFallback: map[string][]string{"02:00:00:00:00:01": ips}})
		found := false
		for _, r := range rules(m) {
			if r["source_mac_address"] != nil {
				t.Fatal("native MAC sent to old Helper")
			}
			if r["outbound"] == "DIRECT" {
				if len(ips) == 0 {
					if r["invert"] != true || r["network"] == nil {
						t.Fatal("unknown MAC matched everyone", r)
					}
				} else if r["source_ip_cidr"] == nil {
					t.Fatal(r)
				}
				found = true
			}
		}
		if !found {
			t.Fatal("missing fallback device rule")
		}
	}
}

func TestMACDeviceRuleCompilesToNativeMatcher(t *testing.T) {
	m := build(t, base+"rules: [\"SRC-MAC,02:00:00:00:00:01,DIRECT\", \"MATCH,Proxy\"]\n", Options{})
	for _, r := range rules(m) {
		if r["source_mac_address"] == "02:00:00:00:00:01" {
			if r["outbound"] != "DIRECT" {
				t.Fatal(r)
			}
			return
		}
	}
	t.Fatal("MAC matcher missing", rules(m))
}
