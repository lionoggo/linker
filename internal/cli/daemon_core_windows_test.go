//go:build windows

package cli

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/core/dual"
	"github.com/chenhg5/linker/internal/helperrev"
)

type fakeCore struct{}

func (fakeCore) Name() string                       { return "fake" }
func (fakeCore) Version() string                    { return "1" }
func (fakeCore) Check([]byte) error                 { return nil }
func (fakeCore) Start([]byte) error                 { return nil }
func (fakeCore) Stop() error                        { return nil }
func (fakeCore) Running() bool                      { return false }
func (fakeCore) Groups() ([]core.GroupState, error) { return nil, nil }
func (fakeCore) Select(string, string) error        { return nil }
func (fakeCore) Test(context.Context, []string, string, time.Duration) ([]core.Delay, error) {
	return nil, nil
}

func TestPlatformRemoteElevation(t *testing.T) {
	old := NewCore
	defer func() { NewCore = old }()
	NewCore = func() core.Core { return fakeCore{} }

	if r := platformRemoteFor(false); r != nil {
		t.Fatalf("an ordinary launch got a privileged core: %T", r)
	}
	r := platformRemoteFor(true)
	if r == nil {
		t.Fatal("an elevated launch has no privileged core")
	}
	if err := r.Ping(context.Background()); err != nil {
		t.Fatalf("in-process core does not answer: %v", err)
	}
	v, ok := r.(interface{ HelperRevision() string })
	if !ok {
		t.Fatal("in-process core reports no Helper revision")
	}
	if v.HelperRevision() != helperrev.Revision {
		t.Fatalf("helper revision = %q, want %q", v.HelperRevision(), helperrev.Revision)
	}
	d := dual.New(fakeCore{}, r)
	if got := d.HelperRevision(); got != helperrev.Revision {
		t.Fatalf("dual helper revision = %q; helperState would report outdated", got)
	}
	if !d.HelperReady(context.Background()) {
		t.Fatal("dual does not see the elevated core as ready")
	}
	if err := d.UseRemote(true); err != nil || !d.Remoted() {
		t.Fatalf("enhanced mode: %v", err)
	}
	if d.PrivateRuleSets() {
		t.Fatal("the elevated core counts as one with private rule set copies: every changed list would restart it")
	}

	NewCore = nil
	if r := platformRemoteFor(true); r != nil {
		t.Fatalf("elevated launch without a constructor got %T", r)
	}
}

// probingCore can do what the daemon asks of the core in use beyond
// core.Core.
type probingCore struct {
	fakeCore
	asked []string
}

func (c *probingCore) Probe(_ context.Context, outbound string, req core.ProbeRequest) (core.ProbeResponse, error) {
	c.asked = append(c.asked, "probe "+outbound)
	return core.ProbeResponse{Status: 200}, nil
}

func (c *probingCore) ProbeGroup(_ context.Context, group, dest string, _ bool) (core.GroupProbe, error) {
	c.asked = append(c.asked, "group "+group)
	return core.GroupProbe{Group: group, Dest: dest}, nil
}

func (c *probingCore) QueryDNS(_ context.Context, name, _ string) (*core.DNSResponse, error) {
	c.asked = append(c.asked, "dns "+name)
	return &core.DNSResponse{Rcode: "NOERROR"}, nil
}

func (c *probingCore) URLTestAlive(tag string) (bool, bool) {
	c.asked = append(c.asked, "alive "+tag)
	return true, true
}

// #315: in enhanced mode on Windows (the app elevated, the core in this
// process) every service check failed at once with "this core cannot
// check services": the in-process core hid core.Prober, and with it the
// group probe, DNS queries and url-test history. dual.Core reaches them
// all now.
func TestElevatedCorePassesOptionalInterfaces(t *testing.T) {
	old := NewCore
	defer func() { NewCore = old }()
	pc := &probingCore{}
	NewCore = func() core.Core { return pc }
	d := dual.New(fakeCore{}, platformRemoteFor(true))
	if err := d.UseRemote(true); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if r, err := d.Probe(ctx, "TW home", core.ProbeRequest{Method: "GET", URL: "https://chatgpt.com/"}); err != nil || r.Status != 200 {
		t.Fatalf("service check in enhanced mode: %+v %v", r, err)
	}
	if _, err := d.ProbeGroup(ctx, "Smart", "example.com", true); err != nil {
		t.Fatalf("group probe in enhanced mode: %v", err)
	}
	if _, err := d.QueryDNS(ctx, "example.com", "A"); err != nil {
		t.Fatalf("DNS query in enhanced mode: %v", err)
	}
	if alive, known := d.URLTestAlive("HK"); !alive || !known {
		t.Fatal("url-test history in enhanced mode")
	}
	want := "probe TW home,group Smart,dns example.com,alive HK"
	if got := strings.Join(pc.asked, ","); got != want {
		t.Fatalf("the core was asked %q, want %q", got, want)
	}
}

// capableCore can run everything enhanced mode is refused without.
type capableCore struct {
	fakeCore
	core.Taildrop
	sink  func(core.LogLine)
	level string
	stops int
}

func (*capableCore) SupportsNamedDNS() bool { return true }
func (*capableCore) SupportsIPv6ULA() bool  { return true }
func (*capableCore) SupportsTailnet() bool  { return true }
func (*capableCore) TailnetStatus(context.Context) (core.TailnetStatus, error) {
	return core.TailnetStatus{State: core.TailnetRunning}, nil
}
func (*capableCore) TailnetSetExitNode(context.Context, string) error { return nil }
func (*capableCore) TailnetLogout(context.Context) error              { return nil }
func (*capableCore) TaildropInbox(context.Context) (core.TaildropInbox, error) {
	return core.TaildropInbox{Files: []core.TaildropFile{{Name: "note.txt"}}}, nil
}
func (c *capableCore) SetLogSink(fn func(core.LogLine)) { c.sink = fn }
func (c *capableCore) SetLogLevel(level string)         { c.level = level }
func (c *capableCore) Stop() error                      { c.stops++; return nil }

// Named DNS, ipv6_allow_ula and the tailnet work in enhanced mode on
// Windows, and the core's log can be read; a core that cannot do them says
// so.
func TestElevatedCorePassesCapabilities(t *testing.T) {
	old := NewCore
	defer func() { NewCore = old }()
	ctx := context.Background()
	cc := &capableCore{}
	for _, tc := range []struct {
		c    core.Core
		want bool
	}{{cc, true}, {fakeCore{}, false}} {
		NewCore = func() core.Core { return tc.c }
		d := dual.New(fakeCore{}, platformRemoteFor(true))
		for name, ask := range map[string]func(context.Context) (bool, error){
			"named DNS": d.HelperSupportsNamedDNSContext, "ipv6_allow_ula": d.HelperSupportsIPv6ULAContext, "tailnet": d.HelperSupportsTailnetContext,
		} {
			if ok, err := ask(ctx); err != nil || ok != tc.want {
				t.Errorf("%T: %s = %t %v, want %t", tc.c, name, ok, err, tc.want)
			}
		}
	}

	NewCore = func() core.Core { return cc }
	r := platformRemoteFor(true)
	d := dual.New(fakeCore{}, r)
	if err := d.UseRemote(true); err != nil {
		t.Fatal(err)
	}
	if st, err := d.TailnetStatus(ctx); err != nil || st.State != core.TailnetRunning {
		t.Fatalf("tailnet: %+v %v", st, err)
	}
	if in, err := d.TaildropInbox(ctx); err != nil || len(in.Files) != 1 {
		t.Fatalf("Taildrop: %+v %v", in, err)
	}
	stops := cc.stops
	if err := d.SuspendHelperDNSReload(); err != nil || cc.stops != stops+1 {
		t.Fatalf("suspend: %v, %d stops", err, cc.stops-stops)
	}
	cc.sink(core.LogLine{Level: "warn", Text: "fixture"})
	lines, next, boot, err := r.(inProcessRemote).Logs(ctx, 0, "warn")
	if err != nil || len(lines) != 1 || lines[0].Text != "fixture" || boot == "" || cc.level != "warn" {
		t.Fatalf("logs: %+v %q %v, level %q", lines, boot, err, cc.level)
	}
	if lines, _, _, _ := r.(inProcessRemote).Logs(ctx, next, "warn"); len(lines) != 0 {
		t.Fatalf("the same lines again: %+v", lines)
	}
}
