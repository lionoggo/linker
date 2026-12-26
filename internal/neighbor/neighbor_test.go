package neighbor

import (
	"net/netip"
	"testing"
)

func TestIndexRejectsInvalidAndConflictingIdentity(t *testing.T) {
	ip := netip.MustParseAddr("192.0.2.10")
	for _, bad := range []string{"", "00:00:00:00:00:00", "ff:ff:ff:ff:ff:ff", "01:00:5e:00:00:01", "02:00:00:00:00:01:02:03"} {
		if _, ok := MAC(bad); ok {
			t.Fatalf("accepted invalid Ethernet identity %q", bad)
		}
	}
	first := Index([]Entry{{IP: ip, MAC: "02-00-00-00-00-01"}, {IP: ip, MAC: "02:00:00:00:00:01"}})
	if first[ip] != "02:00:00:00:00:01" {
		t.Fatal(first)
	}
	second := Index([]Entry{{IP: ip, MAC: "02:00:00:00:00:01"}, {IP: ip, MAC: "02:00:00:00:00:02"}, {IP: ip, MAC: "02:00:00:00:00:01"}})
	if _, ok := second[ip]; ok {
		t.Fatal("conflicting interfaces should not select one device")
	}
	if len(Index([]Entry{{IP: ip, MAC: "02:00:00:00:00:01"}, {IP: ip, MAC: ""}})) != 0 {
		t.Fatal("an unresolved overlapping interface must not borrow another interface's MAC")
	}
	if len(Index(nil)) != 0 {
		t.Fatal("deleted snapshot retained identity")
	}
	reused := Index([]Entry{{IP: ip, MAC: "02:00:00:00:00:02"}})
	if reused[ip] == first[ip] {
		t.Fatal("address reuse retained old identity")
	}
}

func TestIndexGroupsIPv4AndIPv6AndNormalizesMappedAddresses(t *testing.T) {
	m := Index([]Entry{{IP: netip.MustParseAddr("::ffff:192.0.2.10"), MAC: "02:00:00:00:00:01"}, {IP: netip.MustParseAddr("2001:db8::10"), MAC: "02:00:00:00:00:01"}})
	if len(m) != 2 || m[netip.MustParseAddr("192.0.2.10")] != m[netip.MustParseAddr("2001:db8::10")] {
		t.Fatal(m)
	}
}
