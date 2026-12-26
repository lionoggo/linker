package daemon

import (
	"errors"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/helperrev"
	"github.com/chenhg5/linker/internal/netinfo"
)

func TestMACDeviceDoesNotBorrowAnotherDHCPLeasesName(t *testing.T) {
	previous := dhcpLeases
	t.Cleanup(func() { dhcpLeases = previous })
	dhcpLeases = filepath.Join(t.TempDir(), "leases")
	if err := os.WriteFile(dhcpLeases, []byte("0 02:00:00:00:00:01 198.51.100.20 former-device *\n"), 0600); err != nil {
		t.Fatal(err)
	}
	s, h := newHistService(t)
	s.usage.noLocals = true
	ip := netip.MustParseAddr("198.51.100.20")
	mac := "02:00:00:00:00:02"
	s.readNeighbors = func() (map[netip.Addr]string, error) { return map[netip.Addr]string{ip: mac}, nil }
	h.open = []core.Connection{{ID: "new", SourceIP: ip.String(), SourceMAC: mac, Inbound: "mixed"}}
	list, err := s.Devices()
	if err != nil || len(list.Devices) != 1 || list.Devices[0].Name != "" {
		t.Fatal("borrowed former DHCP occupant's name", list, err)
	}
	if err := os.WriteFile(dhcpLeases, []byte("0 "+mac+" 198.51.100.20 current-device *\n"), 0600); err != nil {
		t.Fatal(err)
	}
	list, err = s.Devices()
	if err != nil || list.Devices[0].Name != "current-device" {
		t.Fatal("lost a DHCP name belonging to the same MAC", list, err)
	}
}

type capableDeviceHelper struct{ versionedHelperCore }

func (capableDeviceHelper) HelperFeatures() []string { return []string{core.FeatureDeviceMAC} }

type limitsOnlyDeviceHelper struct{ versionedHelperCore }

func (limitsOnlyDeviceHelper) HelperFeatures() []string { return []string{core.FeatureLimits} }

func TestOldHelperMACStartsWithoutRevisionGate(t *testing.T) {
	s, revision, starts := newStaleService(t, true, "old")
	ip := netip.MustParseAddr("198.51.100.20")
	mac := "02:00:00:00:00:01"
	table := map[netip.Addr]string{ip: mac}
	s.readNeighbors = func() (map[netip.Addr]string, error) { return table, nil }
	if _, err := s.RouteDevice(api.DeviceRoute{MAC: mac, Via: "direct"}); err != nil || *starts == 0 || !s.core.Running() {
		t.Fatal("old Helper MAC profile did not start", err)
	}
	cfg, err := s.Compiled()
	if err != nil || !strings.Contains(string(cfg), ip.String()+"/32") || strings.Contains(string(cfg), "source_mac_address") {
		t.Fatal(string(cfg), err)
	}
	p := s.prof.Clone()
	p.SubRules = map[string][]string{"devices": {"NOT,((SRC-MAC,02:00:00:00:00:ff)),DIRECT"}}
	if _, _, _, err := s.build(p); err != nil {
		t.Fatal("nested unknown MAC prevents starting", err)
	}
	// Same revision is not a capability, and another revision is not a denial.
	*revision = helperrev.Revision
	if _, _, _, err := s.build(s.prof); err != nil || s.builtDeviceFallback == nil {
		t.Fatal("revision substituted for capability", err)
	}
	*revision = "old"
	s.stopBackground() // the fixture swaps an otherwise immutable Core after joining its locator
	legacy := s.core.(versionedHelperCore)
	s.core = limitsOnlyDeviceHelper{legacy}
	if _, _, _, err := s.build(s.prof); err != nil || s.builtDeviceFallback == nil {
		t.Fatal("unrelated Helper feature enabled native MAC matching", err)
	}
	s.core = capableDeviceHelper{legacy}
	_, _, cfg, err = s.build(s.prof)
	if err != nil || s.builtDeviceFallback != nil || !strings.Contains(string(cfg), "source_mac_address") {
		t.Fatal("capable different-revision Helper downgraded", err)
	}
}

func TestOldHelperMACFallbackSurvivesFlappingAndBatchesAdditions(t *testing.T) {
	s, _, starts := newStaleService(t, true, "old")
	s.usage.noLocals = true
	network := netinfo.Snapshot{Interface: "test0", Gateway: netip.MustParseAddr("192.0.2.1")}
	s.setNetwork(network)
	mac := "02:00:00:00:00:01"
	ip := netip.MustParseAddr("198.51.100.20")
	v6 := netip.MustParseAddr("2001:db8::20")
	table := map[netip.Addr]string{ip: mac, v6: mac}
	var readErr error
	s.readNeighbors = func() (map[netip.Addr]string, error) { return table, readErr }
	if _, err := s.RouteDevice(api.DeviceRoute{MAC: mac, Via: "direct"}); err != nil {
		t.Fatal(err)
	}
	before := *starts
	now := time.Unix(1000, 0)
	s.deviceFallbackAt = now
	for i := 0; i < 6; i++ {
		delete(table, ip)
		delete(table, v6)
		s.refreshDeviceBindingsAt(now.Add(time.Duration(2*i+1) * time.Second))
		table[ip], table[v6] = mac, mac
		s.refreshDeviceBindingsAt(now.Add(time.Duration(2*i+2) * time.Second))
	}
	readErr = errors.New("neighbor table temporarily unavailable")
	s.refreshDeviceBindingsAt(now.Add(13 * time.Second))
	readErr = nil
	delete(table, ip)
	delete(table, v6)
	newIP := netip.MustParseAddr("198.51.100.21")
	table[newIP] = mac
	s.refreshDeviceBindingsAt(now.Add(15 * time.Second))
	s.refreshDeviceBindingsAt(now.Add(29 * time.Second))
	if *starts != before {
		t.Fatal("expiration, read error or early addition reloaded the core")
	}
	s.refreshDeviceBindingsAt(now.Add(30 * time.Second))
	if *starts != before+1 || !slices.Equal(s.runDeviceFallback[mac], []string{ip.String() + "/32", newIP.String() + "/32", v6.String() + "/128"}) {
		t.Fatal("addition was not batched or disappeared addresses were lost", s.runDeviceFallback)
	}
	// Reuse removes the old predicate without waiting for the 30 s window.
	table[ip] = "02:00:00:00:00:02"
	s.refreshDeviceBindingsAt(now.Add(31 * time.Second))
	if *starts != before+2 || slices.Contains(s.runDeviceFallback[mac], ip.String()+"/32") {
		t.Fatal("takeover was throttled", s.runDeviceFallback)
	}
	table[netip.MustParseAddr("198.51.100.99")] = "02:00:00:00:00:99"
	newerIP := netip.MustParseAddr("198.51.100.22")
	table[newerIP] = mac
	s.refreshDeviceBindingsAt(now.Add(32 * time.Second))
	s.refreshDeviceBindingsAt(now.Add(60 * time.Second))
	if *starts != before+2 {
		t.Fatal("unrelated churn or a second early addition reloaded")
	}
	s.refreshDeviceBindingsAt(now.Add(61 * time.Second))
	if *starts != before+3 || !slices.Contains(s.runDeviceFallback[mac], newerIP.String()+"/32") {
		t.Fatal("next addition did not become live")
	}
	// A real network transition clears retained addresses immediately, even
	// with no SUBNET rule or matching network policy to trigger a reload.
	clear(table)
	network.Gateway = netip.MustParseAddr("192.0.2.254")
	s.setNetwork(network)
	if *starts != before+4 || len(s.runDeviceFallback[mac]) != 0 {
		t.Fatal("network change retained old device addresses", s.runDeviceFallback)
	}
	s.setNetwork(network)
	s.refreshDeviceBindingsAt(now.Add(62 * time.Second))
	if *starts != before+4 {
		t.Fatal("same network reloaded again")
	}
}

func TestOldHelperMACExpirationAfterLongIdleDoesNotReload(t *testing.T) {
	s, _, starts := newStaleService(t, true, "old")
	mac := "02:00:00:00:00:01"
	ip := netip.MustParseAddr("198.51.100.20")
	table := map[netip.Addr]string{ip: mac}
	s.readNeighbors = func() (map[netip.Addr]string, error) { return table, nil }
	if _, err := s.RouteDevice(api.DeviceRoute{MAC: mac, Via: "direct"}); err != nil {
		t.Fatal(err)
	}
	before := *starts
	for i := 1; i <= 6; i++ {
		delete(table, ip)
		s.refreshDeviceBindingsAt(s.deviceFallbackAt.Add(time.Duration(2*i) * time.Hour))
		// An ordinary build must not accidentally drop retained bindings either.
		_, _, cfg, err := s.build(s.prof)
		if err != nil || !strings.Contains(string(cfg), ip.String()+"/32") {
			t.Fatal("ordinary build lost an expired address", string(cfg), err)
		}
		table[ip] = mac
		s.refreshDeviceBindingsAt(s.deviceFallbackAt.Add(time.Duration(2*i+1) * time.Hour))
	}
	if *starts != before || !slices.Equal(s.runDeviceFallback[mac], []string{ip.String() + "/32"}) {
		t.Fatal("expiration or return after the rate window reloaded", s.runDeviceFallback)
	}
}

func TestMACRowShowsEffectiveAddressRuleAndGoneMarker(t *testing.T) {
	s, _ := newHistService(t)
	ip := netip.MustParseAddr("198.51.100.20")
	mac := "02:00:00:00:00:01"
	s.readNeighbors = func() (map[netip.Addr]string, error) { return map[netip.Addr]string{ip: mac}, nil }
	s.prof.DeviceNames = map[string]string{"mac:" + mac: "TV"}
	s.prof.Rules = append([]string{"SRC-IP-CIDR," + ip.String() + "/32,REJECT"}, s.prof.Rules...)
	check := func() {
		t.Helper()
		list, err := s.Devices()
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range list.Devices {
			if d.MAC == mac {
				if d.Route != "reject" || d.AddressRule != ip.String() || len(d.AddressRules) != 1 || d.BindMAC != mac {
					t.Fatal("MAC row falsely says follow", d)
				}
				return
			}
		}
		t.Fatal("missing MAC row")
	}
	check()
	if _, err := s.RouteDevice(api.DeviceRoute{MAC: mac, Via: "follow"}); err != nil {
		t.Fatal(err)
	}
	check()
	s.prof.Rules = append([]string{"SRC-MAC," + mac + ",missing-line"}, s.prof.Rules...)
	list, err := s.Devices()
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range list.Devices {
		if d.MAC == mac && (d.Gone == nil || d.Route != "node:missing-line") {
			t.Fatal("MAC rule lost gone marker", d)
		}
	}
}

func TestMACRouteFollowsCurrentIdentityAndBindIsExplicit(t *testing.T) {
	s, _ := newHistService(t)
	ip := netip.MustParseAddr("198.51.100.20")
	mac := "02:00:00:00:00:01"
	table := map[netip.Addr]string{ip: mac}
	s.readNeighbors = func() (map[netip.Addr]string, error) { return table, nil }
	old := "SRC-IP-CIDR,198.51.100.20/32,REJECT"
	s.prof.Rules = append([]string{old}, s.prof.Rules...)
	before := slices.Clone(s.prof.Rules)
	if _, err := s.RouteDevice(api.DeviceRoute{IP: ip.String(), Via: "direct", DryRun: true}); err != nil || !slices.Equal(before, s.prof.Rules) {
		t.Fatal("dry-run changed rules", err)
	}
	if _, err := s.RouteDevice(api.DeviceRoute{IP: ip.String(), Via: "direct"}); err != nil {
		t.Fatal(err)
	}
	if s.prof.Rules[0] != "SRC-MAC,"+mac+",DIRECT" || !slices.Contains(s.prof.Rules, old) {
		t.Fatal("silently converted old IP rule", s.prof.Rules)
	}
	if _, err := s.RouteDevice(api.DeviceRoute{IP: ip.String(), MAC: mac, Bind: true}); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(s.prof.Rules, old) || s.prof.Rules[0] != "SRC-MAC,"+mac+",REJECT" {
		t.Fatal(s.prof.Rules)
	}
	table[ip] = "02:00:00:00:00:02"
	if _, err := s.RouteDevice(api.DeviceRoute{IP: ip.String(), MAC: mac, Bind: true}); err == nil {
		t.Fatal("stale identity converted a reused address")
	}
	delete(table, ip)
	if _, err := s.RouteDevice(api.DeviceRoute{MAC: mac, Via: "follow"}); err != nil {
		t.Fatal(err)
	}
	for _, line := range s.prof.Rules {
		if line == "SRC-MAC,"+mac+",REJECT" {
			t.Fatal("offline MAC rule could not be removed")
		}
	}
}

func TestDeviceNameDryRunPersistsWithMACAndDoesNotRestartCore(t *testing.T) {
	s, h := newHistService(t)
	ip := netip.MustParseAddr("198.51.100.20")
	mac := "02:00:00:00:00:01"
	s.readNeighbors = func() (map[netip.Addr]string, error) { return map[netip.Addr]string{ip: mac}, nil }
	starts := 0
	s.core = countingCore{fakeCore: h.fakeCore, n: &starts}
	rev := s.rev
	if _, err := s.NameDevice(api.DeviceName{IP: ip.String(), Name: "Living room", DryRun: true}); err != nil || s.rev != rev || len(s.prof.DeviceNames) != 0 {
		t.Fatal(err)
	}
	if _, err := s.NameDevice(api.DeviceName{IP: ip.String(), Name: "Living room"}); err != nil {
		t.Fatal(err)
	}
	if s.prof.DeviceNames["mac:"+mac] != "Living room" || !h.Running() || starts != 0 {
		t.Fatal("name did not follow MAC")
	}
	list, err := s.Devices()
	if err != nil || len(list.Devices) != 1 || list.Devices[0].Name != "Living room" || !list.Devices[0].CustomName {
		t.Fatal(list, err)
	}
	for _, bad := range []string{"bad\nname", string([]byte{0xff})} {
		if _, err := s.NameDevice(api.DeviceName{MAC: mac, Name: bad}); err == nil {
			t.Fatal("accepted invalid name")
		}
	}
}

func TestMACUsageSurvivesAddressChangesAndLegacyUsageIsNotClaimed(t *testing.T) {
	s, h := newHistService(t)
	s.usage.noLocals = true
	mac := "02:00:00:00:00:01"
	ip := netip.MustParseAddr("198.51.100.20")
	table := map[netip.Addr]string{ip: mac}
	s.readNeighbors = func() (map[netip.Addr]string, error) { return table, nil }
	now := time.Now()
	h.open = []core.Connection{{ID: "old", SourceIP: ip.String(), Inbound: "mixed", Download: 25}}
	s.sampleUsage(now)
	h.open = []core.Connection{{ID: "one", SourceIP: ip.String(), SourceMAC: mac, Inbound: "mixed", Download: 100}}
	s.sampleUsage(now)
	delete(table, ip)
	table[netip.MustParseAddr("198.51.100.21")] = mac
	table[netip.MustParseAddr("2001:db8::21")] = mac
	h.open = []core.Connection{{ID: "two", SourceIP: "198.51.100.21", SourceMAC: mac, Inbound: "mixed", Download: 200}, {ID: "v6", SourceIP: "2001:db8::21", SourceMAC: mac, Inbound: "mixed", Download: 300}}
	s.sampleUsage(now)
	list, err := s.Devices()
	if err != nil {
		t.Fatal(err)
	}
	var current, legacy api.Device
	for _, d := range list.Devices {
		if d.MAC == mac {
			current = d
		}
		if d.ID == "ip:"+ip.String() {
			legacy = d
		}
	}
	if current.Down != 600 || len(current.Addresses) != 2 || legacy.Down != 25 || legacy.MAC != "" {
		t.Fatalf("current=%+v legacy=%+v", current, legacy)
	}
	series, err := s.UsageSeries(url.Values{"by": {"device"}, "range": {"today"}})
	if err != nil || series.Down != 625 {
		t.Fatal(series, err)
	}
}
