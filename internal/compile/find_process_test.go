package compile

import "testing"

// TestFindProcessOnlyWhereRoutingNeedsIt: the connection views alone do
// not make the core look each connection's app up before routing (the
// core names it afterwards); enhanced mode and app rules still do.
func TestFindProcessOnlyWhereRoutingNeedsIt(t *testing.T) {
	ctl := Options{Controller: "127.0.0.1:9090", Secret: "s"}
	for _, tc := range []struct {
		name string
		y    string
		want bool
	}{
		{"system proxy", base + "rules:\n  - MATCH,Proxy\n", false},
		{"app rule", base + "rules:\n  - PROCESS-NAME,curl,DIRECT\n  - MATCH,Proxy\n", true},
		{"enhanced mode", base + "tun: true\nrules:\n  - MATCH,Proxy\n", true},
	} {
		m := build(t, tc.y, ctl)
		route, _ := m["route"].(map[string]any)
		if got := route["find_process"] == true; got != tc.want {
			t.Errorf("%s: find_process %v, want %v", tc.name, got, tc.want)
		}
	}
}
