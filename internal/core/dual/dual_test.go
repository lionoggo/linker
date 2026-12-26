package dual

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/core"
)

type fake struct {
	running   bool
	failsLeft int // Start fails with a busy address this many times
	starts    int
	pingErr   error
}

func (f *fake) Name() string                       { return "fake" }
func (f *fake) Version() string                    { return "1" }
func (f *fake) Check([]byte) error                 { return nil }
func (f *fake) Stop() error                        { f.running = false; return nil }
func (f *fake) Running() bool                      { return f.running }
func (f *fake) Groups() ([]core.GroupState, error) { return nil, nil }
func (f *fake) Select(string, string) error        { return nil }
func (f *fake) Ping(context.Context) error         { return f.pingErr }
func (f *fake) Test(context.Context, []string, string, time.Duration) ([]core.Delay, error) {
	return nil, nil
}
func (f *fake) Start([]byte) error {
	f.starts++
	if f.failsLeft > 0 {
		f.failsLeft--
		return errors.New("listen tcp 127.0.0.1:9090: bind: address already in use")
	}
	f.running = true
	return nil
}

func TestSwitchStopsTheOtherCore(t *testing.T) {
	local, remote := &fake{}, &fake{}
	d := New(local, remote)
	if err := d.Start(nil); err != nil || !local.running {
		t.Fatal("local start")
	}
	if err := d.UseRemote(true); err != nil || local.running || !d.Remoted() {
		t.Fatalf("to remote: %v local running %v", err, local.running)
	}
	if err := d.Start(nil); err != nil || !remote.running {
		t.Fatal("remote start")
	}
	if err := d.UseRemote(false); err != nil || remote.running {
		t.Fatalf("to local: %v remote running %v", err, remote.running)
	}
}

func TestNoHelper(t *testing.T) {
	if err := New(&fake{}, nil).UseRemote(true); !errors.Is(err, ErrNoHelper) {
		t.Fatalf("no remote: %v", err)
	}
	d := New(&fake{}, &fake{pingErr: errors.New("down")})
	if err := d.UseRemote(true); !errors.Is(err, ErrNoHelper) || d.Remoted() {
		t.Fatalf("helper down: %v", err)
	}
}

// Right after a switch the other core may still hold a port: Start retries.
func TestStartRetriesBusyPortAfterSwitch(t *testing.T) {
	SwitchRetry = 5 * time.Second
	local, remote := &fake{failsLeft: 2}, &fake{running: true}
	d := New(local, remote)
	d.remote = true
	if err := d.UseRemote(false); err != nil {
		t.Fatal(err)
	}
	if err := d.Start(nil); err != nil || local.starts != 3 {
		t.Fatalf("start: %v after %d tries", err, local.starts)
	}
	// Long after a switch a busy port is the user's to fix: no retries.
	other := &fake{failsLeft: 1}
	d2 := New(other, nil)
	if err := d2.Start(nil); err == nil || other.starts != 1 {
		t.Fatalf("no switch: %v after %d tries", err, other.starts)
	}
}

type histFake struct {
	fake
	host string
}

func (h *histFake) ClosedConnections(since uint64) ([]core.Connection, uint64, error) {
	return []core.Connection{{Host: h.host}}, since + 1, nil
}

func TestClosedConnectionsFollowsCurrentCore(t *testing.T) {
	local, remote := &histFake{host: "local"}, &histFake{host: "remote"}
	d := New(local, remote)
	if c, _, _ := d.ClosedConnections(0); len(c) != 1 || c[0].Host != "local" {
		t.Fatalf("local: %+v", c)
	}
	if err := d.UseRemote(true); err != nil {
		t.Fatal(err)
	}
	if c, _, _ := d.ClosedConnections(0); len(c) != 1 || c[0].Host != "remote" {
		t.Fatalf("remote: %+v", c)
	}
}

type logFake struct {
	fake
	logs core.HelperLogs
}

func (f *logFake) HelperLogs(context.Context) (core.HelperLogs, error) { return f.logs, nil }

// HelperLogs reaches the Helper whichever core is in use; without a Helper
// that keeps logs (none, or the Windows app's own process) ErrNoHelper.
func TestHelperLogs(t *testing.T) {
	r := &logFake{logs: core.HelperLogs{Crash: "fatal error"}}
	if l, err := New(&fake{}, r).HelperLogs(context.Background()); err != nil || l.Crash != "fatal error" {
		t.Fatalf("got %+v, %v", l, err)
	}
	if _, err := New(&fake{}, nil).HelperLogs(context.Background()); !errors.Is(err, ErrNoHelper) {
		t.Fatalf("no remote: %v", err)
	}
	if _, err := New(&fake{}, &fake{}).HelperLogs(context.Background()); !errors.Is(err, ErrNoHelper) {
		t.Fatalf("remote without logs: %v", err)
	}
}
