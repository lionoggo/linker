package helper

import (
	"context"
	"errors"
	"testing"

	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/lanforward"
	"github.com/chenhg5/linker/internal/power"
)

func TestHelperRestoresDNSBeforeClosingItsProvider(t *testing.T) {
	d, dns := fixtureDNS(t)
	dns.values["Wi-Fi"] = []string{"127.0.0.1"}
	if err := d.apply("127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	c := &fakeCore{started: []byte(`{}`)}
	f := &filtered{Core: c, dir: t.TempDir(), flush: func() {}, dnsRestore: func() error {
		if !c.Running() {
			t.Fatal("DNS provider stopped before recovery")
		}
		return d.restore()
	}}
	if err := f.Stop(); err != nil {
		t.Fatal(err)
	}
	if c.Running() || len(dns.values["Wi-Fi"]) != 0 {
		t.Fatal("core or DNS did not finish recovery")
	}
}

func TestHelperKeepsProviderWhenDNSRecoveryFails(t *testing.T) {
	d, dns := fixtureDNS(t)
	dns.values["Wi-Fi"] = []string{"127.0.0.1"}
	if err := d.apply("127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	dns.providerErr = errors.New("cannot inspect DNS provider")
	c := &fakeCore{started: []byte(`{}`)}
	f := &filtered{Core: c, dir: t.TempDir(), flush: func() {}, dnsRestore: d.restore}
	if err := f.Stop(); err == nil {
		t.Fatal("DNS recovery error lost")
	}
	if !c.Running() {
		t.Fatal("stopped provider while DNS still depended on it")
	}
	dns.providerErr = nil
	if err := f.Stop(); err != nil {
		t.Fatal(err)
	}
	if c.Running() || len(dns.values["Wi-Fi"]) != 0 {
		t.Fatal("retry did not recover")
	}
}

type lidSwitch struct{ on bool }

func (s *lidSwitch) Read() (bool, error) { return s.on, nil }
func (s *lidSwitch) Write(v bool) error  { s.on = v; return nil }

// gatewayFixture is a Helper whose core serves the desktop gateway:
// forwarding on, a keep-awake lease held, the DNS restore failing.
func gatewayFixture(t *testing.T) (*filtered, *fakeCore, *fakeSwitch, *lidSwitch, *error) {
	t.Helper()
	fw := &fakeSwitch{on: map[string]bool{"ipv4": false}}
	old := forwardingSystem
	forwardingSystem = fw
	t.Cleanup(func() { forwardingSystem = old })
	dir := t.TempDir()
	if err := lanforward.Enable(dir, fw, []string{"ipv4"}); err != nil {
		t.Fatal(err)
	}
	lid := &lidSwitch{}
	sleep := power.NewLidManager(dir, lid)
	if _, err := sleep.Acquire(); err != nil {
		t.Fatal(err)
	}
	c := &fakeCore{started: []byte(`{}`)}
	restoreErr := errors.New("DNS restore failed")
	f := &filtered{Core: c, dir: dir, flush: func() {}, gatewayActive: true, sleep: sleep, dnsRestore: func() error { return restoreErr }}
	return f, c, fw, lid, &restoreErr
}

// When the DNS restore fails the core keeps serving, so what the gateway
// needs stays too; the retry finishes all of it.
func TestFailedDNSRestoreLeavesTheGatewayServing(t *testing.T) {
	f, c, fw, lid, restoreErr := gatewayFixture(t)
	if err := f.Stop(); !errors.Is(err, *restoreErr) {
		t.Fatalf("stop: %v", err)
	}
	if !c.Running() || !fw.on["ipv4"] || !lid.on || !f.gatewayActive {
		t.Fatalf("a refused stop changed something: running %v, forwarding %v, awake %v, active %v", c.Running(), fw.on["ipv4"], lid.on, f.gatewayActive)
	}
	*restoreErr = nil
	if err := f.Stop(); err != nil {
		t.Fatal(err)
	}
	if c.Running() || fw.on["ipv4"] || lid.on || f.gatewayActive {
		t.Fatalf("stop left: running %v, forwarding %v, awake %v, active %v", c.Running(), fw.on["ipv4"], lid.on, f.gatewayActive)
	}
}

func TestForceStopFinishesTheRestAndReportsDNS(t *testing.T) {
	f, c, fw, lid, restoreErr := gatewayFixture(t)
	if err := f.ForceStop(); !errors.Is(err, *restoreErr) {
		t.Fatalf("force stop: %v", err)
	}
	if c.Running() || fw.on["ipv4"] || lid.on || f.gatewayActive {
		t.Fatalf("force stop left: running %v, forwarding %v, awake %v", c.Running(), fw.on["ipv4"], lid.on)
	}
}

// A core suspended after a failed DNS reload serves no gateway.
func TestSuspendedReloadEndsTheGateway(t *testing.T) {
	f, c, fw, lid, _ := gatewayFixture(t)
	if err := f.SuspendDNSReload(); err != nil {
		t.Fatal(err)
	}
	if c.Running() || fw.on["ipv4"] || lid.on || f.gatewayActive {
		t.Fatalf("suspend left: running %v, forwarding %v, awake %v", c.Running(), fw.on["ipv4"], lid.on)
	}
}

// The desktop gateway's start hands the tailnet's identity over as well.
func TestStartWithTailnetStateForwards(t *testing.T) {
	f, _, fw, _, restoreErr := gatewayFixture(t)
	*restoreErr = nil
	f.home, f.ownerUID = t.TempDir(), 501
	f.prepare = func(_ context.Context, b []byte) (preparedConfig, error) { return preparedConfig{data: b}, nil }
	if err := restoreForwarding(f.dir); err != nil {
		t.Fatal(err)
	}
	cfg := []byte(`{"inbounds":[{"type":"tun","tag":"tun-in"}],"endpoints":[{"type":"tailscale","tag":"TAILNET"}]}`)
	id := map[string][]byte{core.TailnetStateFile: []byte(`{}`)}
	got, err := f.StartWithTailnetState(context.Background(), cfg, core.TailnetState{Name: "tailnet", Generation: 3, Files: id}, true)
	if err != nil {
		t.Fatal(err)
	}
	st, err := f.ExportTailnetState("tailnet")
	if err != nil || st.Generation != 3 {
		t.Fatalf("identity: %+v %v", st, err)
	}
	if keys, kerr := lanforward.Keys("", ""); kerr == nil && len(keys) == 1 && (got != core.ForwardingOn || !fw.on["ipv4"]) {
		t.Fatalf("forwarding: %q %v", got, fw.on)
	}
}
