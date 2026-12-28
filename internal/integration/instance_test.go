package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/cli"
	"github.com/chenhg5/linker/internal/core/singbox"
	"github.com/chenhg5/linker/internal/daemon"
	"github.com/chenhg5/linker/internal/instance"
	"github.com/chenhg5/linker/internal/secretstore"
)

// Two daemons on one home: the second finds the first by the instance
// lock and hands over to it (exit 0, "already running") instead of
// starting a core that fails on the first one's ports.
func TestSecondDaemonHandsOff(t *testing.T) {
	home := t.TempDir()
	mixed := freePort(t)
	prof := fmt.Sprintf("mode: rule\nlisten: 127.0.0.1:%d\ndns: {direct: [system]}\nrules:\n  - MATCH,DIRECT\n", mixed)
	if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(prof), 0o600); err != nil {
		t.Fatal(err)
	}
	// The first: holds the lock, serves the API, runs the core.
	lock, _, err := instance.Acquire(home)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	svc, err := daemon.New(daemon.Config{Home: home, Core: singbox.New(), SystemProxy: &fakeProxy{}, Secrets: secretstore.NewFileStore(filepath.Join(home, "secrets"))})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	ready := make(chan struct{})
	addr := fmt.Sprintf("127.0.0.1:%d", freePort(t))
	go func() { done <- daemon.Run(ctx, svc, daemon.RunOptions{Addr: addr, Ready: ready}) }()
	defer func() { cancel(); <-done }()
	select {
	case <-ready:
	case err := <-done:
		t.Fatal(err)
	}
	if _, err := svc.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}

	// The second: same home, another API port.
	var out, errb bytes.Buffer
	start := time.Now()
	code := cli.Main([]string{"--home", home, "daemon", "run", "--addr", fmt.Sprintf("127.0.0.1:%d", freePort(t))}, strings.NewReader(""), &out, &errb)
	if code != 0 {
		t.Fatalf("second daemon: exit %d\n%s\n%s", code, out.String(), errb.String())
	}
	var r cli.DaemonRunning
	if err := json.Unmarshal(out.Bytes(), &r); err != nil || !r.AlreadyRunning || r.PID != os.Getpid() {
		t.Fatalf("second daemon said %q (%v)", out.String(), err)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("hand-off took %v", time.Since(start))
	}
	// The first is untouched: its API file, its running core.
	ep, err := daemon.ReadEndpoint(home)
	if err != nil || ep.Addr != addr {
		t.Fatalf("endpoint %+v %v", ep, err)
	}
	if st := svc.Status(); !st.Running || st.LastError != "" {
		t.Fatalf("first daemon: running %v, last error %q", st.Running, st.LastError)
	}
}

// A holder that does not answer: the CLI daemon says which process holds
// the folder (and never ends it).
func TestDaemonNamesAnUnansweringHolder(t *testing.T) {
	home := t.TempDir()
	lock, _, err := instance.Acquire(home)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Release()
	var out, errb bytes.Buffer
	code := cli.Main([]string{"--home", home, "--json", "daemon", "run", "--addr", fmt.Sprintf("127.0.0.1:%d", freePort(t))}, strings.NewReader(""), &out, &errb)
	if code == 0 || !strings.Contains(errb.String()+out.String(), fmt.Sprintf("process %d", os.Getpid())) {
		t.Fatalf("exit %d\n%s\n%s", code, out.String(), errb.String())
	}
}
