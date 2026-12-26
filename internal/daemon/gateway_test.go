package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
)

func TestGatewayNeedsLinuxRoot(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(home+"/profile.yaml", []byte("mode: rule\nlisten: 127.0.0.1:27997\ngateway: {enabled: true}\nrules:\n  - MATCH,DIRECT\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := gatewayAllowed
	t.Cleanup(func() { gatewayAllowed = old })
	gatewayAllowed = func() bool { return false }
	var on bool
	s, err := New(Config{Home: home, Core: fakeCore{on: &on}, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Start(api.StartRequest{})
	var ae *api.Error
	if !errors.As(err, &ae) || ae.Code != api.CodeUnsupported || !strings.Contains(ae.Suggestion, "OpenWrt") {
		t.Fatalf("got %v", err)
	}
	gatewayAllowed = func() bool { return true }
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatalf("allowed: %v", err)
	}
}

func TestGatewayToggleAndLeases(t *testing.T) {
	oldAllowed, oldLeases, oldDNS := gatewayAllowed, dhcpLeases, lanDNSForwarded
	t.Cleanup(func() { gatewayAllowed, dhcpLeases, lanDNSForwarded = oldAllowed, oldLeases, oldDNS })
	gatewayAllowed = func() bool { return false }
	lanDNSForwarded = func() bool { return true }
	dhcpLeases = filepath.Join(t.TempDir(), "dhcp.leases")
	if err := os.WriteFile(dhcpLeases, []byte(strings.Join([]string{
		"1767312000 aa:bb:cc:dd:ee:01 192.168.1.20 phone 01:aa:bb:cc:dd:ee:01",
		"0 aa:bb:cc:dd:ee:02 192.168.1.21 * *", // a static lease without a name
		"1767312000 not-a-mac 192.168.1.22 bad *",
		"short line",
	}, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, h := newHistService(t)
	s.usage.noLocals = true

	// A computer: no router mode in /v1/lan, and it cannot be turned on.
	if lan, _ := s.LAN(false); lan.Gateway != nil {
		t.Fatalf("gateway on a computer: %+v", lan.Gateway)
	}
	if _, err := s.SetGateway(api.GatewaySet{Enabled: true}); err == nil || err.(*api.Error).Code != api.CodeUnsupported {
		t.Fatalf("enable on a computer: %v", err)
	}
	// Outside router mode, leases only name devices Linker knows: from
	// traffic, or from a device rule.
	s.prof.Rules = append([]string{"SRC-IP-CIDR,192.168.1.21/32,DIRECT"}, s.prof.Rules...)
	h.open = []core.Connection{{ID: "a", SourceIP: "192.168.1.20", Inbound: "mixed/mixed-in", Upload: 1, Download: 2, Start: time.Now()}}
	list, err := s.Devices()
	names := []string{}
	for _, d := range list.Devices {
		names = append(names, d.IP+"="+d.Name+"/"+d.MAC)
	}
	slices.Sort(names)
	if err != nil || !slices.Equal(names, []string{"192.168.1.20=phone/", "192.168.1.21=/"}) {
		t.Fatalf("devices: %v %v", names, err)
	}

	// A router.
	gatewayAllowed = func() bool { return true }
	ch, err := s.SetGateway(api.GatewaySet{Enabled: true, DryRun: true})
	if err != nil || ch.SummaryCode != api.SumGatewayOn || s.prof.GatewayOn() {
		t.Fatalf("dry run: %+v %v (on: %v)", ch, err, s.prof.GatewayOn())
	}
	if ch, err = s.SetGateway(api.GatewaySet{Enabled: true}); err != nil || ch.SummaryArgs["interfaces"] != "br-lan" {
		t.Fatalf("on: %+v %v", ch, err)
	}
	lan, _ := s.LAN(false)
	if g := lan.Gateway; g == nil || !g.Supported || !g.Enabled || !slices.Equal(g.Interfaces, []string{"br-lan"}) || g.DNSListen != "127.0.0.1:1053" || !g.LANDNS {
		t.Fatalf("gateway status: %+v", lan.Gateway)
	}
	// Router mode: TUN traffic counts, and every leased device is listed.
	h.open = []core.Connection{{ID: "b", SourceIP: "192.168.1.30", Inbound: "tun/tun-in", Upload: 1, Download: 2, Start: time.Now()}}
	list, _ = s.Devices()
	ips := []string{}
	for _, d := range list.Devices {
		ips = append(ips, d.IP+"="+d.Name+"/"+d.MAC)
	}
	slices.Sort(ips)
	want := []string{"192.168.1.20=phone/", "192.168.1.21=/", "192.168.1.30=/", "=phone/aa:bb:cc:dd:ee:01", "=/aa:bb:cc:dd:ee:02"}
	slices.Sort(want) // DHCP identities remain separate from unattributed historical IP counters.
	if !slices.Equal(ips, want) {
		t.Fatalf("router devices %v, want %v", ips, want)
	}
	// Other interfaces; then off keeps them for next time.
	if _, err := s.SetGateway(api.GatewaySet{Enabled: true, Interfaces: []string{"br-lan", "br-guest"}}); err != nil {
		t.Fatal(err)
	}
	if ch, err := s.SetGateway(api.GatewaySet{Enabled: false}); err != nil || ch.SummaryCode != api.SumGatewayOff || s.prof.GatewayOn() || !slices.Equal(s.prof.GatewayInterfaces(), []string{"br-lan", "br-guest"}) {
		t.Fatalf("off: %+v %v %v", ch, err, s.prof.Gateway)
	}
	// Not together with enhanced mode.
	s.prof.TUN = true
	if _, err := s.SetGateway(api.GatewaySet{Enabled: true}); err == nil {
		t.Fatal("router mode turned on with enhanced mode on")
	}
}
