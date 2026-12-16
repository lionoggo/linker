package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/route"
)

func TestDeviceSource(t *testing.T) {
	locals := map[netip.Addr]bool{netip.MustParseAddr("198.51.100.1"): true}
	for _, tc := range []struct{ source, inbound, want string }{
		{"::ffff:198.51.100.2", "Mixed/mixed-in", "198.51.100.2"},
		{"2001:db8::2", "socks", "2001:db8::2"},
		{"198.51.100.1", "mixed", ""}, {"127.0.0.2", "mixed", ""}, {"::1", "mixed", ""},
		{"198.51.100.2", "tun", ""}, {"", "mixed", ""}, {"224.0.0.1", "mixed", ""}, {"fe80::2%en0", "mixed", ""},
	} {
		if got := sourceDeviceIP(core.Connection{SourceIP: tc.source, Inbound: tc.inbound}, locals, false); got != tc.want {
			t.Errorf("%+v: %s", tc, got)
		}
	}
	// Router mode: LAN devices arrive through the TUN inbound; the router's
	// own addresses still do not count.
	for _, tc := range []struct{ source, inbound, want string }{
		{"192.168.1.20", "tun/tun-in", "192.168.1.20"}, {"198.51.100.1", "tun", ""}, {"192.168.1.21", "mixed", "192.168.1.21"},
	} {
		if got := sourceDeviceIP(core.Connection{SourceIP: tc.source, Inbound: tc.inbound}, locals, true); got != tc.want {
			t.Errorf("gateway %+v: %s", tc, got)
		}
	}
}

func TestDeviceUsageAndRequestWindow(t *testing.T) {
	s, h := newHistService(t)
	now := time.Now()
	h.open = []core.Connection{{ID: "a", SourceIP: "::ffff:198.51.100.2", SourceName: "TV.local", Inbound: "mixed/mixed-in", Upload: 10, Download: 100, Start: now.Add(-time.Minute), Host: "one.example"}}
	s.sampleUsage(now)
	h.open[0].Upload = 20
	h.open[0].Download = 120
	s.sampleUsage(now)
	h.closed = append(h.closed, h.open[0])
	h.closed[0].Upload = 25
	h.closed[0].Download = 130
	h.closed[0].End = now
	h.open = nil
	s.sampleUsage(now)
	h.epoch++
	s.sampleUsage(now)
	got, err := s.Devices()
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Devices) != 1 {
		t.Fatalf("devices: %+v", got)
	}
	d := got.Devices[0]
	if d.IP != "198.51.100.2" || d.Name != "TV.local" || d.Up != 25 || d.Down != 130 || d.Active != 0 || !d.LastSeen.Equal(now) || len(d.Recent) != 1 {
		t.Fatalf("device: %+v", d)
	}
	// Usage lives beyond the request ring, in the existing stats file.
	s.usage.save()
	var reloaded usageLog
	reloaded.load(filepath.Join(s.home, "stats.json"))
	if reloaded.days[now.Format(time.DateOnly)].Devices[d.IP][1] != 130 {
		t.Fatal("device usage not persisted")
	}
	s.reqs.items = nil
	got, err = s.Devices()
	if err != nil || len(got.Devices) != 1 || got.Devices[0].Down != 130 || !got.Devices[0].LastSeen.IsZero() {
		t.Fatalf("outside request window: %+v %v", got, err)
	}
}

func TestDevicesRecentAndActive(t *testing.T) {
	s, h := newHistService(t)
	now := time.Now()
	for i := range 8 {
		h.closed = append(h.closed, core.Connection{ID: time.Unix(int64(i), 0).String(), SourceIP: "198.51.100.2", Inbound: "mixed", Host: "closed.example", Start: now.Add(time.Duration(i-20) * time.Second), End: now.Add(-time.Second), Download: 1})
	}
	h.open = []core.Connection{{ID: "open", SourceIP: "198.51.100.2", Inbound: "mixed", Start: now, Download: 2}, {ID: "local", SourceIP: "127.0.0.1", Inbound: "mixed", Download: 100}, {ID: "tun", SourceIP: "198.51.100.3", Inbound: "tun", Download: 100}}
	got, err := s.Devices()
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Devices) != 1 {
		t.Fatalf("devices: %+v", got)
	}
	d := got.Devices[0]
	if d.Active != 1 || d.Down != 10 || len(d.Recent) != 5 || d.Recent[0].ID != "open" || d.LastSeen.Before(now) {
		t.Fatalf("device %+v", d)
	}
	usage := usageOf(t, s, "")
	if item(usage.Days[0].Devices, "198.51.100.2").Down != 10 || len(usage.Months[0].Devices) != 1 {
		t.Fatalf("usage %+v", usage)
	}
}

func TestDeviceOldUsageFileAndRetention(t *testing.T) {
	s, h := newHistService(t)
	path := filepath.Join(t.TempDir(), "stats.json")
	today := time.Now().Format(time.DateOnly)
	b, _ := json.Marshal(usageFile{Version: 1, Days: map[string]*usageDay{today: {Apps: map[string]*[2]int64{"Other": {5, 6}}, Vias: map[string]*[2]int64{"DIRECT": {5, 6}}}}})
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	s.usage.load(path)
	h.closed = []core.Connection{{ID: "x", SourceIP: "198.51.100.2", Inbound: "mixed", Upload: 1, Download: 2}}
	s.sampleUsage(time.Now())
	if v := item(usageOf(t, s, "").Days[0].Devices, "198.51.100.2"); v.Down != 2 {
		t.Fatal(v)
	}
	s.usage.days[time.Now().AddDate(0, 0, -91).Format(time.DateOnly)] = &usageDay{Devices: map[string]*[2]int64{"198.51.100.9": {1, 999}}}
	got, err := s.Devices()
	if err != nil || len(got.Devices) != 1 {
		t.Fatalf("retention %+v %v", got, err)
	}
}

func TestDeviceRulePlacementAndDryRun(t *testing.T) {
	s, _ := newHistService(t)
	s.prof.Rules = []string{"DOMAIN-SUFFIX,example.com,REJECT", "SRC-IP-CIDR,198.51.100.0/24,REJECT", "SRC-IP-CIDR,198.51.100.2/32,REJECT", "MATCH,DIRECT"}
	before := slices.Clone(s.prof.Rules)
	for _, dry := range []bool{true, false} {
		ch, err := s.RouteDevice(api.DeviceRoute{IP: "::ffff:198.51.100.2", Via: "direct", DryRun: dry})
		if err != nil {
			t.Fatal(err)
		}
		if ch.DryRun != dry {
			t.Fatal(ch)
		}
		if dry && !slices.Equal(s.prof.Rules, before) {
			t.Fatal("dry run changed rules")
		}
	}
	want := []string{"SRC-IP-CIDR,198.51.100.2/32,DIRECT", before[0], before[1], before[3]}
	if !slices.Equal(s.prof.Rules, want) {
		t.Fatalf("rules: %v", s.prof.Rules)
	}
	got, err := s.Devices()
	if err != nil || len(got.Devices) != 1 || got.Devices[0].Route != "direct" {
		t.Fatalf("configured device %+v %v", got, err)
	}
	if _, err := s.RouteDevice(api.DeviceRoute{IP: "198.51.100.2", Via: "follow"}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(s.prof.Rules, []string{before[0], before[1], before[3]}) {
		t.Fatal(s.prof.Rules)
	}
	if _, err := s.RouteDevice(api.DeviceRoute{IP: "2001:db8::2", Via: "reject"}); err != nil {
		t.Fatal(err)
	}
	if s.prof.Rules[0] != "SRC-IP-CIDR,2001:db8::2/128,REJECT" {
		t.Fatal(s.prof.Rules)
	}
	for _, req := range []api.DeviceRoute{{IP: "bad", Via: "direct"}, {IP: "198.51.100.2/32", Via: "direct"}, {IP: "127.0.0.1", Via: "direct"}, {IP: "198.51.100.2", Via: "bad"}, {IP: "198.51.100.2"}} {
		if _, err := s.RouteDevice(req); err == nil {
			t.Fatalf("accepted %+v", req)
		}
	}
	if r, err := profile.ParseRule(s.prof.Rules[0]); err != nil || !exactSourceRule(r, "2001:db8::2") {
		t.Fatal(r, err)
	}
}

type flakyHist struct {
	*histCore
	fail bool
}

func (h *flakyHist) Connections() ([]core.Connection, error) {
	if h.fail {
		return nil, fmt.Errorf("temporary snapshot failure")
	}
	return h.histCore.Connections()
}

func TestDeviceUsageRetainsCountersOnSnapshotFailure(t *testing.T) {
	s, h := newHistService(t)
	f := &flakyHist{histCore: h}
	s.core = f
	h.open = []core.Connection{{ID: "a", SourceIP: "198.51.100.2", Inbound: "mixed", Download: 100}}
	s.sampleUsage(time.Now())
	f.fail = true
	s.sampleUsage(time.Now())
	f.fail = false
	h.open[0].Download = 150
	s.sampleUsage(time.Now())
	d, err := s.Devices()
	if err != nil || len(d.Devices) != 1 || d.Devices[0].Down != 150 {
		t.Fatalf("device usage %+v %v", d, err)
	}
}

// A TV explicitly set to direct must not be proxied or blocked by a
// pre-existing site/app rule. Other devices must keep those rules.
func TestDeviceChoiceOverridesExistingRules(t *testing.T) {
	s, _ := newHistService(t)
	s.prof.Rules = []string{"PROCESS-NAME,TV,REJECT", "DOMAIN-SUFFIX,example.com,REJECT", "SRC-IP-CIDR,198.51.100.0/24,REJECT", "MATCH,DIRECT"}
	explain := func(source, host, process, want string) {
		t.Helper()
		ex, err := s.Explain(context.Background(), api.ExplainRequest{Request: route.Request{SrcIP: source, Host: host, Process: process}})
		if err != nil || ex.Policy != want {
			t.Fatalf("source %s host %s process %s: %+v %v; want %s", source, host, process, ex, err, want)
		}
	}
	explain("198.51.100.2", "video.example.com", "TV", "REJECT")
	if _, err := s.RouteDevice(api.DeviceRoute{IP: "198.51.100.2", Via: "direct"}); err != nil {
		t.Fatal(err)
	}
	explain("198.51.100.2", "video.example.com", "TV", "DIRECT")
	explain("198.51.100.2", "other.test", "TV", "DIRECT")
	explain("198.51.100.2", "other.test", "other", "DIRECT")
	explain("198.51.100.3", "video.example.com", "TV", "REJECT")
	if _, err := s.RouteDevice(api.DeviceRoute{IP: "198.51.100.2", Via: "follow"}); err != nil {
		t.Fatal(err)
	}
	explain("198.51.100.2", "video.example.com", "TV", "REJECT")
}
