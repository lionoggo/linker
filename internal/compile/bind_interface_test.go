package compile

import "testing"

// TestBindInterfaceOnlyWhenCapturing (#445): system-proxy mode leaves
// sockets to the OS, so a VPN's routes (a utun with 10.16.0.0/16) and DNS
// servers reach as for any app; enhanced mode and the phones' VPN still
// bind to the real interface so nothing loops back into the TUN.
func TestBindInterfaceOnlyWhenCapturing(t *testing.T) {
	for _, tc := range []struct {
		name string
		y    string
		opt  Options
		want bool
	}{
		{"system proxy", base + "rules:\n  - DOMAIN-SUFFIX,corp.example,DIRECT\n  - MATCH,Proxy\n", Options{Platform: PlatformDarwin}, false},
		{"system proxy, direct mode", base + "mode: direct\nrules:\n  - MATCH,Proxy\n", Options{Platform: PlatformWindows}, false},
		{"enhanced mode", base + "tun: true\nrules:\n  - MATCH,Proxy\n", Options{Platform: PlatformDarwin}, true},
		{"phone", base + "rules:\n  - MATCH,Proxy\n", Options{Platform: PlatformIOS}, true},
	} {
		m := build(t, tc.y, tc.opt)
		route, _ := m["route"].(map[string]any)
		if got := route["auto_detect_interface"] == true; got != tc.want {
			t.Errorf("%s: auto_detect_interface %v, want %v", tc.name, got, tc.want)
		}
	}
}
