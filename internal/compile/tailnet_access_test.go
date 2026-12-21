package compile

import (
	"encoding/json"
	"net/netip"
	"slices"
	"testing"

	"github.com/chenhg5/linker/internal/profile"
)

// guardDecision evaluates only the endpoint guards before normal routing.
// Cases below verify first-match behavior at the service/forwarding boundary.
func guardDecision(t *testing.T, m map[string]any, address string, port int) string {
	t.Helper()
	addr := netip.MustParseAddr(address)
	for _, r := range rules(m) {
		if !slices.Contains(strs(r["inbound"]), profile.DefaultTailnetName) {
			continue
		}
		if raw, ok := r["port"]; ok {
			var ports []int
			if err := json.Unmarshal([]byte(mustJSON(t, raw)), &ports); err != nil {
				t.Fatal(err)
			}
			if !slices.Contains(ports, port) {
				continue
			}
		}
		if raw, ok := r["ip_cidr"]; ok {
			match := false
			for _, cidr := range strs(raw) {
				match = match || netip.MustParsePrefix(cidr).Contains(addr)
			}
			if r["invert"] == true {
				match = !match
			}
			if !match {
				continue
			}
		}
		if r["action"] == "reject" {
			return "reject"
		}
		if outbound, ok := r["outbound"].(string); ok {
			return outbound
		}
	}
	return "profile"
}

func TestTailnetDefaultServiceAccessAndForwardingBoundary(t *testing.T) {
	for _, config := range []string{"{}", "{advertise_routes: [192.168.7.0/24]}", "{advertise_exit_node: true}"} {
		m := build(t, base+"tailscale: "+config+"\n", tailnetOptions())
		for _, address := range []string{"127.0.0.1", "::1"} {
			if got := guardDecision(t, m, address, 8080); got != profile.PolicyDirect {
				t.Fatalf("%s local %s: %s", config, address, got)
			}
			for _, port := range []int{19090, 19190} {
				if got := guardDecision(t, m, address, port); got != "reject" {
					t.Fatalf("%s reserved %s:%d: %s", config, address, port, got)
				}
			}
		}
		if got := guardDecision(t, m, "192.168.7.2", 19090); got != "reject" {
			t.Fatalf("reserved LAN listener: %s", got)
		}
		wantLAN, wantPublic := "reject", "reject"
		if config != "{}" {
			wantLAN = "profile"
		}
		if config == "{advertise_exit_node: true}" {
			wantPublic = "profile"
		}
		if got := guardDecision(t, m, "192.168.7.2", 8080); got != wantLAN {
			t.Fatalf("%s LAN forwarding: %s, want %s", config, got, wantLAN)
		}
		if got := guardDecision(t, m, "203.0.113.2", 443); got != wantPublic {
			t.Fatalf("%s internet forwarding: %s, want %s", config, got, wantPublic)
		}
	}
}

func TestTailnetExplicitRestrictionSurvivesDefaultAccessChange(t *testing.T) {
	m := build(t, base+"tailscale: {allow_local_ports: [8080]}\n", tailnetOptions())
	for _, address := range []string{"127.0.0.1", "::1"} {
		for port, want := range map[int]string{8080: profile.PolicyDirect, 8081: "reject", 19090: "reject", 19190: "reject"} {
			if got := guardDecision(t, m, address, port); got != want {
				t.Fatalf("%s:%d = %s, want %s", address, port, got, want)
			}
		}
	}
}
