//go:build darwin && !ios

package helper

import (
	"context"
	"errors"
	"github.com/chenhg5/linker/internal/core/remote"
	"github.com/chenhg5/linker/internal/power"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

type sleepSwitch struct {
	mu sync.Mutex
	on bool
}

func (s *sleepSwitch) Read() (bool, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.on, nil }
func (s *sleepSwitch) Write(v bool) error  { s.mu.Lock(); defer s.mu.Unlock(); s.on = v; return nil }

func sleepHarness(t *testing.T, owner int) (string, *filtered, *sleepSwitch) {
	t.Helper()
	dir, err := os.MkdirTemp("", "lk-power-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	sw := new(sleepSwitch)
	f := &filtered{Core: &fakeCore{started: []byte(`{}`)}, dir: dir, home: dir, flush: func() {}, gatewayActive: true, sleep: power.NewLidManager(dir, sw)}
	srv := &http.Server{Handler: http.HandlerFunc(f.gatewaySleep), ConnContext: func(ctx context.Context, c net.Conn) context.Context { return sleepOwnerContext(ctx, c, owner) }}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close(); _ = f.sleep.Restore() })
	return sock, f, sw
}

func waitSleep(t *testing.T, sw *sleepSwitch, on bool) {
	t.Helper()
	until := time.Now().Add(3 * time.Second)
	for time.Now().Before(until) {
		v, _ := sw.Read()
		if v == on {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("sleep setting did not become %v", on)
}

func TestGatewaySleepOwnerStopAndDisconnect(t *testing.T) {
	sock, f, sw := sleepHarness(t, os.Getuid())
	c := remote.Dial(sock)
	ctx, cancel := context.WithCancel(context.Background())
	l, err := c.KeepGatewayLid(ctx)
	if err != nil || !l.State().Held {
		t.Fatalf("lease: %v %v", l, err)
	}
	waitSleep(t, sw, true)
	cancel() // Client disconnect, with no graceful off RPC.
	waitSleep(t, sw, false)
	// Wait for the previous HTTP handler to leave before a new connection.
	select {
	case <-l.Done():
	case <-time.After(time.Second):
		t.Fatal("client lease did not finish")
	}
	old := l
	l, err = c.KeepGatewayLid(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err = old.Close(); err != nil {
		t.Fatal(err)
	}
	waitSleep(t, sw, true)
	if err = f.Stop(); err != nil {
		t.Fatal(err)
	}
	waitSleep(t, sw, false)
	select {
	case <-l.Done():
	case <-time.After(time.Second):
		t.Fatal("core stop kept lease alive")
	}
	if _, err = c.KeepGatewayLid(context.Background()); err == nil {
		t.Fatal("stopped gateway granted lease")
	}
	_ = l.Close()
}
func TestGatewaySleepRefusesOtherOwner(t *testing.T) {
	sock, _, sw := sleepHarness(t, os.Getuid()+1)
	if _, err := remote.Dial(sock).KeepGatewayLid(context.Background()); err == nil {
		t.Fatal("non-owner acquired lease")
	}
	waitSleep(t, sw, false)
}

func TestGatewaySleepClientKilled(t *testing.T) {
	if sock := os.Getenv("LINKER_TEST_SLEEP_SOCKET"); sock != "" {
		if _, err := remote.Dial(sock).KeepGatewayLid(context.Background()); err != nil {
			os.Exit(2)
		}
		select {}
	}
	sock, _, sw := sleepHarness(t, os.Getuid())
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestGatewaySleepClientKilled$")
	c.Env = append(os.Environ(), "LINKER_TEST_SLEEP_SOCKET="+sock)
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Process.Kill(); _ = c.Wait() }()
	waitSleep(t, sw, true)
	if err := c.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	waitSleep(t, sw, false)
}

type failedSleepRestore struct {
	on   bool
	fail bool
}

func (s *failedSleepRestore) Read() (bool, error) { return s.on, nil }
func (s *failedSleepRestore) Write(v bool) error {
	if !v && s.fail {
		return errors.New("synthetic pmset failure")
	}
	s.on = v
	return nil
}
func TestGatewaySleepRecoveryDoesNotBlockCore(t *testing.T) {
	dir := t.TempDir()
	sw := new(failedSleepRestore)
	m := power.NewLidManager(dir, sw)
	if _, err := m.Acquire(); err != nil {
		t.Fatal(err)
	}
	sw.fail = true
	c := &fakeCore{started: []byte(`{}`)}
	f := &filtered{Core: c, dir: dir, home: dir, ownerUID: os.Getuid(), sleep: m, flush: func() {}}
	if err := f.StartContext(context.Background(), []byte(`{}`)); err != nil {
		t.Fatal("sleep recovery blocked connection start", err)
	}
	if !c.Running() {
		t.Fatal("core did not start")
	}
	if err := f.Stop(); err != nil {
		t.Fatal("successful core stop reported failure", err)
	}
	if c.Running() {
		t.Fatal("core did not stop")
	}
	if st := f.GatewaySleepState(); st.Reason != "restore_failed" {
		t.Fatalf("sleep failure hidden: %+v", st)
	}
	if _, err := os.Stat(filepath.Join(dir, "sleep-backup.json")); err != nil {
		t.Fatal("recovery record lost")
	}
}
