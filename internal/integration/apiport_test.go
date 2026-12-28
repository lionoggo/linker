package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/core/singbox"
	"github.com/chenhg5/linker/internal/daemon"
	"github.com/chenhg5/linker/internal/secretstore"
)

// Port 9097, the app's default API port, held by another program (the
// owner's Windows PC: a program in WSL, forwarded by wslrelay; #237: Clash
// Verge): the daemon still starts, on a free port recorded in daemon.json,
// and the CLI finds it there.
func TestDaemonStartsWhenTheDefaultAPIPortIsTaken(t *testing.T) {
	const defaultAddr = "127.0.0.1:9097"
	// Hold 9097 for the test. If something else already holds it, it is
	// taken all the same, which is the case under test.
	if held, err := net.Listen("tcp", defaultAddr); err == nil {
		defer held.Close()
	}

	home := t.TempDir()
	prof := fmt.Sprintf("mode: rule\nlisten: 127.0.0.1:%d\ndns: {direct: [system]}\nrules:\n  - MATCH,DIRECT\n", freePort(t))
	if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(prof), 0o600); err != nil {
		t.Fatal(err)
	}
	svc, err := daemon.New(daemon.Config{Home: home, Core: singbox.New(), SystemProxy: &fakeProxy{},
		Secrets: secretstore.NewFileStore(filepath.Join(home, "secrets"))})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	ready := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- daemon.Run(ctx, svc, daemon.RunOptions{Addr: defaultAddr, Ready: ready, FallbackPort: true})
	}()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("daemon did not stop")
		}
	}()
	select {
	case <-ready:
	case err := <-done:
		t.Fatalf("daemon did not start with %s taken: %v", defaultAddr, err)
	case <-time.After(20 * time.Second):
		t.Fatal("daemon did not start")
	}

	ep, err := daemon.ReadEndpoint(home)
	if err != nil {
		t.Fatal(err)
	}
	if ep.Addr == defaultAddr || !strings.HasPrefix(ep.Addr, "127.0.0.1:") {
		t.Fatalf("daemon.json addr %q, want another loopback port", ep.Addr)
	}
	h := &harness{t: t, home: home}
	var st map[string]any
	h.ok(&st, "status")
	if _, ok := st["running"]; !ok {
		t.Fatalf("status through daemon.json: %v", st)
	}
	b, _ := json.Marshal(st)
	t.Logf("CLI found the daemon on %s: %.80s", ep.Addr, b)

	// The same address given explicitly (no fallback) still fails clearly.
	svc2, err := daemon.New(daemon.Config{Home: t.TempDir(), Core: singbox.New(), SystemProxy: &fakeProxy{},
		Secrets: secretstore.NewFileStore(filepath.Join(t.TempDir(), "secrets"))})
	if err != nil {
		t.Fatal(err)
	}
	err = daemon.Run(context.Background(), svc2, daemon.RunOptions{Addr: defaultAddr})
	if err == nil || !strings.Contains(err.Error(), "listen "+defaultAddr) {
		t.Fatalf("explicit %s: %v", defaultAddr, err)
	}
}
