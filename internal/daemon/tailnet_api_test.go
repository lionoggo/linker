package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/netaudit"
	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/secretstore"
)

func TestSetTailscale(t *testing.T) {
	s, _ := tailnetService(t, tailnetProfile)
	st := s.Tailscale(t.Context())
	if !st.Configured || st.Config == nil || st.Config.ControlURL != "https://hs.example.test" || st.ProfileRevision == "" {
		t.Fatalf("status: %+v", st)
	}
	var ae *api.Error
	// Exactly one of config and off.
	for _, req := range []api.TailscaleSet{{}, {Config: &profile.Tailscale{}, Off: true}} {
		if _, err := s.SetTailscale(req); !errors.As(err, &ae) || ae.Code != api.CodeBadRequest {
			t.Errorf("%+v: %v", req, err)
		}
	}
	// A revision that is not the profile's is a conflict.
	if _, err := s.SetTailscale(api.TailscaleSet{Config: st.Config, ProfileRevision: "stale"}); !errors.As(err, &ae) ||
		ae.Code != api.CodeConflict || ae.ReasonCode != api.ReasonProfileConflict {
		t.Errorf("stale revision: %v", err)
	}
	// A dry run changes nothing and says what would change.
	cfg := *st.Config
	cfg.AcceptRoutes = true
	ch, err := s.SetTailscale(api.TailscaleSet{Config: &cfg, ProfileRevision: st.ProfileRevision, DryRun: true})
	if err != nil || !ch.DryRun || !ch.Changed || ch.SummaryCode != api.SumTailscaleSettings || s.Tailscale(t.Context()).Config.AcceptRoutes {
		t.Fatalf("dry run: %+v %v", ch, err)
	}
	// Replace: the block changes, the name stays.
	ch, err = s.SetTailscale(api.TailscaleSet{Config: &cfg, ProfileRevision: st.ProfileRevision})
	if err != nil || !ch.Applied || !s.Tailscale(t.Context()).Config.AcceptRoutes {
		t.Fatalf("replace: %+v %v", ch, err)
	}
	renamed := cfg
	renamed.Name = "OTHER"
	if _, err := s.SetTailscale(api.TailscaleSet{Config: &renamed}); err == nil {
		t.Fatal("a rename was accepted")
	}
	// The profile is validated as a whole, with the compiler's reason code.
	bad := cfg
	bad.AdvertiseExitNode, bad.ExitNode = true, "exit"
	if _, err := s.SetTailscale(api.TailscaleSet{Config: &bad}); !errors.As(err, &ae) || ae.ReasonCode != api.ReasonTailscaleExitConflict {
		t.Errorf("exit node and advertising one: %v", err)
	}
	// Off removes the block and keeps the identity.
	ch, err = s.SetTailscale(api.TailscaleSet{Off: true})
	if err != nil || ch.SummaryCode != api.SumTailscaleOff || s.Tailscale(t.Context()).Configured {
		t.Fatalf("off: %+v %v", ch, err)
	}
	if _, err := s.SetTailscale(api.TailscaleSet{Off: true}); err == nil {
		t.Fatal("off without a block was accepted")
	}
	// A new block may be created, with its name.
	if _, err := s.SetTailscale(api.TailscaleSet{Config: &profile.Tailscale{Name: "HOME", Hostname: "mac"}}); err != nil {
		t.Fatal(err)
	}
	if got := s.Tailscale(t.Context()); got.Policy != "HOME" || got.Config.Hostname != "mac" {
		t.Fatalf("new block: %+v", got)
	}
}

// tailnetStatsCore is the tailnet fake with open connections (core.Stats).
type tailnetStatsCore struct {
	*tailnetFake
	open []core.Connection
}

func (c *tailnetStatsCore) Totals() (int64, int64, error)           { return 0, 0, nil }
func (c *tailnetStatsCore) Connections() ([]core.Connection, error) { return c.open, nil }
func (c *tailnetStatsCore) CloseConnection(string) error            { return nil }

func tailnetStatsService(t *testing.T, yaml string) (*Service, *tailnetStatsCore) {
	t.Helper()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	c := &tailnetStatsCore{tailnetFake: newTailnetFake()}
	s, err := New(Config{Home: home, Core: c, SystemProxy: nopProxy{}, Secrets: secretstore.NewFileStore(filepath.Join(home, "secrets"))})
	if err != nil {
		t.Fatal(err)
	}
	old := externalTailnet
	externalTailnet = func() string { return "" }
	t.Cleanup(func() { externalTailnet = old })
	return s, c
}

func TestTailnetDeviceRows(t *testing.T) {
	s, c := tailnetStatsService(t, tailnetProfile)
	// A peer sharing this computer's node, and one with two addresses.
	c.st.Peers = append(c.st.Peers,
		core.TailnetPeer{ID: "nS", HostName: "shared", DNSName: "shared.tn.test", IPs: []string{"100.64.0.1"}, Online: true},
		core.TailnetPeer{ID: "nD", HostName: "dual", DNSName: "dual.tn.test", IPs: []string{"fd7a:115c:a1e0::5", "100.64.0.5"}, Online: true})
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	s.prof.Rules = []string{
		"SRC-IP-CIDR,100.64.0.4/32,DIRECT",         // the offline peer
		"SRC-IP-CIDR,fd7a:115c:a1e0::5/128,REJECT", // the dual-stack peer's IPv6 address
		"SRC-IP-CIDR,192.0.2.20/32,DIRECT",         // a LAN device
		"MATCH,DIRECT",
	}
	now := time.Now()
	c.open = []core.Connection{{ID: "x", SourceIP: "fd7a:115c:a1e0::5", Inbound: "tailscale/TAILNET", Upload: 5, Download: 7, Start: now, Host: "one.example"}}
	list, err := s.Devices()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, d := range list.Devices {
		got = append(got, d.IP+"/"+d.Source)
	}
	// LAN first; among the tailnet peers the one with an open connection
	// comes first, then by address. The peer sharing this computer's node
	// and the dual-stack peer's second address have no row of their own.
	want := []string{"192.0.2.20/lan", "100.64.0.5/tailnet", "100.64.0.2/tailnet", "100.64.0.3/tailnet", "100.64.0.4/tailnet"}
	if !slices.Equal(got, want) {
		t.Fatalf("devices %v, want %v", got, want)
	}
	dual := list.Devices[1]
	if dual.Name != "dual" || dual.Tailnet == nil || !dual.Tailnet.Online || !dual.Tailnet.UsesThisMachine ||
		!slices.Equal(dual.Tailnet.Addresses, []string{"fd7a:115c:a1e0::5", "100.64.0.5"}) ||
		dual.Active != 1 || len(dual.Recent) != 1 || dual.Up != 5 || dual.Down != 7 || dual.Route != "reject" {
		t.Fatalf("dual-stack peer: %+v %+v", dual, dual.Tailnet)
	}
	offline := list.Devices[4]
	if offline.Name != "sleepy" || offline.Tailnet == nil || offline.Tailnet.Online || offline.Tailnet.UsesThisMachine || offline.Route != "direct" {
		t.Fatalf("offline peer with a rule: %+v %+v", offline, offline.Tailnet)
	}
	if list.Devices[2].Name != "exit" || list.Devices[2].Tailnet.UsesThisMachine {
		t.Fatalf("peer that never used this computer: %+v", list.Devices[2])
	}
	// An offline peer without a rule is not listed.
	s.prof.Rules = []string{"MATCH,DIRECT"}
	if list, err = s.Devices(); err != nil || len(list.Devices) != 3 {
		t.Fatalf("without device rules: %+v %v", list, err)
	}
	// With the tailnet stopped, a device rule for a tailnet address still
	// marks its row as a tailnet device.
	if _, err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	s.prof.Rules = []string{"SRC-IP-CIDR,100.64.0.4/32,DIRECT", "MATCH,DIRECT"}
	if list, err = s.Devices(); err != nil {
		t.Fatal(err)
	}
	var stopped *api.Device
	for i := range list.Devices {
		if list.Devices[i].IP == "100.64.0.4" {
			stopped = &list.Devices[i]
		}
	}
	if stopped == nil || stopped.Source != "tailnet" || stopped.Tailnet == nil || stopped.Tailnet.Online || stopped.Route != "direct" {
		t.Fatalf("tailnet stopped: %+v %+v", list.Devices, stopped)
	}
}

func TestTailnetDeviceRouteEveryAddress(t *testing.T) {
	s, f := tailnetService(t, tailnetProfile)
	f.st.Peers = append(f.st.Peers, core.TailnetPeer{ID: "nD", HostName: "dual", DNSName: "dual.tn.test", IPs: []string{"100.64.0.5", "fd7a:115c:a1e0::5"}, Online: true})
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	s.prof.Rules = []string{"MATCH,DIRECT"}
	ch, err := s.RouteDevice(api.DeviceRoute{IP: "100.64.0.5", Via: "direct"})
	if err != nil || len(ch.Warnings) != 0 {
		t.Fatalf("route: %+v %v", ch, err)
	}
	want := []string{"SRC-IP-CIDR,100.64.0.5/32,DIRECT", "SRC-IP-CIDR,fd7a:115c:a1e0::5/128,DIRECT", "MATCH,DIRECT"}
	if !slices.Equal(s.prof.Rules, want) {
		t.Fatalf("rules %v, want %v", s.prof.Rules, want)
	}
	// follow removes the rules of every address.
	if _, err := s.RouteDevice(api.DeviceRoute{IP: "fd7a:115c:a1e0::5", Via: "follow"}); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(s.prof.Rules, []string{"MATCH,DIRECT"}) {
		t.Fatalf("follow left rules: %v", s.prof.Rules)
	}
	// The tailnet's own name is a policy, warned about without an exit node.
	ch, err = s.RouteDevice(api.DeviceRoute{IP: "100.64.0.5", Via: "TAILNET"})
	if err != nil || !slices.ContainsFunc(ch.Warnings, func(w string) bool { return len(w) > 0 }) || s.prof.Rules[0] != "SRC-IP-CIDR,100.64.0.5/32,TAILNET" {
		t.Fatalf("tailnet policy: %+v %v %v", ch, err, s.prof.Rules)
	}
	// With the tailnet stopped the addresses cannot be looked up: the one
	// given is routed, and the change says so.
	if _, err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	s.prof.Rules = []string{"MATCH,DIRECT"}
	ch, err = s.RouteDevice(api.DeviceRoute{IP: "100.64.0.5", Via: "reject"})
	if err != nil || len(ch.Warnings) != 1 || !slices.Equal(s.prof.Rules, []string{"SRC-IP-CIDR,100.64.0.5/32,REJECT", "MATCH,DIRECT"}) {
		t.Fatalf("tailnet stopped: %+v %v %v", ch, err, s.prof.Rules)
	}
	// An ordinary device is unaffected.
	s.prof.Rules = []string{"MATCH,DIRECT"}
	ch, err = s.RouteDevice(api.DeviceRoute{IP: "192.0.2.20", Via: "direct"})
	if err != nil || len(ch.Warnings) != 0 || !slices.Equal(s.prof.Rules, []string{"SRC-IP-CIDR,192.0.2.20/32,DIRECT", "MATCH,DIRECT"}) {
		t.Fatalf("LAN device: %+v %v %v", ch, err, s.prof.Rules)
	}
}

func TestPolicyForAcceptsTheTailnet(t *testing.T) {
	s, _ := tailnetService(t, tailnetProfile)
	s.mu.Lock()
	defer s.mu.Unlock()
	policy, added, err := s.policyFor(s.prof.Clone(), "tailnet")
	if err != nil || policy != "TAILNET" || added != "" {
		t.Fatalf("policyFor: %q %q %v", policy, added, err)
	}
	if w := s.tailnetRouteWarning(s.prof, policy); w == "" {
		t.Fatal("no warning without an exit node")
	}
	if w := s.tailnetRouteWarning(s.prof, profile.PolicyDirect); w != "" {
		t.Fatalf("warning for DIRECT: %q", w)
	}
	if s.st.Selected == nil {
		s.st.Selected = map[string]string{}
	}
	s.st.Selected["TAILNET"] = "exit"
	if w := s.tailnetRouteWarning(s.prof, policy); w != "" {
		t.Fatalf("warning with an exit node chosen: %q", w)
	}
}

func TestTailnetAuditFindings(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(tailnetProfile), 0o600); err != nil {
		t.Fatal(err)
	}
	f := newTailnetFake()
	s, err := New(Config{Home: home, Core: f, SystemProxy: nopProxy{}, Secrets: secretstore.NewFileStore(filepath.Join(home, "secrets")),
		NetworkAudit: func(context.Context, []string) netaudit.Report {
			return netaudit.Report{Supported: true, Platform: "darwin", KnownSoftware: []string{"tailscale"}}
		}})
	if err != nil {
		t.Fatal(err)
	}
	old := externalTailnet
	externalTailnet = func() string { return "utun5" }
	t.Cleanup(func() { externalTailnet = old })
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	findings := func() map[string]string {
		r, err := s.NetworkAudit(t.Context(), nil, false)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, f := range r.Findings {
			out[f.ID] = f.Severity
		}
		return out
	}
	got := findings()
	for id, want := range map[string]string{
		"tailnet_state":              "info",
		"tailnet_external_client":    "info", // normal mode
		"tailnet_inbound_protection": "info",
	} {
		if got[id] != want {
			t.Fatalf("%s = %q, want %q (%v)", id, got[id], want, got)
		}
	}
	if _, ok := got["tailscale_coexistence"]; ok {
		t.Fatalf("the external-client note is still shown with a built-in tailnet: %v", got)
	}
	if _, ok := got["tailnet_exit_node"]; ok {
		t.Fatalf("exit node finding without an exit node: %v", got)
	}
	if _, ok := got["taildrop_pending"]; ok {
		t.Fatalf("taildrop finding with nothing waiting: %v", got)
	}
	// Enhanced mode, an exit node that is not in use, files waiting.
	s.mu.Lock()
	s.prof.TUN = true
	if s.st.Selected == nil {
		s.st.Selected = map[string]string{}
	}
	s.st.Selected["TAILNET"] = "gone"
	s.tn.exitErr, s.tn.exitCode = "gone is unknown", api.ReasonTailscalePeerUnknown
	s.tsync.dropErr = &api.Error{Code: api.CodeUnavailable, Message: "no room", ReasonCode: api.ReasonTaildropNoSpace}
	s.mu.Unlock()
	got = findings()
	for id, want := range map[string]string{
		"tailnet_external_client": "warning",
		"tailnet_exit_node":       "warning",
		"taildrop_pending":        "warning",
	} {
		if got[id] != want {
			t.Fatalf("%s = %q, want %q (%v)", id, got[id], want, got)
		}
	}
	// Not logged in: a warning.
	f.st.State = core.TailnetNeedsLogin
	if got = findings(); got["tailnet_state"] != "warning" {
		t.Fatalf("needs login: %v", got)
	}
	// Without a tailscale block the old note is back.
	s.mu.Lock()
	s.prof.Tailscale = nil
	s.mu.Unlock()
	if got = findings(); got["tailscale_coexistence"] != "warning" {
		t.Fatalf("external client without a built-in tailnet: %v", got)
	}
}
