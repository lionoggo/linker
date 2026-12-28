package daemon

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
)

// listener serves each connection with serve until the test ends.
func listener(t *testing.T, serve func(net.Conn)) (net.Listener, int) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go serve(c)
		}
	}()
	return l, l.Addr().(*net.TCPAddr).Port
}

func socksServer(c net.Conn) {
	defer c.Close()
	b := make([]byte, 3)
	if _, err := c.Read(b); err == nil {
		_, _ = c.Write([]byte{5, 0})
	}
}

// hung accepts and never answers, as a core out of file descriptors or
// with a stuck listener looks from outside.
func hung(c net.Conn) { time.Sleep(time.Minute); c.Close() }

func shortWatchdog(t *testing.T) {
	old := watchdogTimeout
	watchdogTimeout = 200 * time.Millisecond
	t.Cleanup(func() { watchdogTimeout = old })
}

func TestSocksAnswers(t *testing.T) {
	shortWatchdog(t)
	ctx := context.Background()
	_, ok := listener(t, socksServer)
	_, stuck := listener(t, hung)
	_, http := listener(t, func(c net.Conn) { defer c.Close(); _, _ = c.Write([]byte("HTTP/1.1 400 Bad Request\r\n\r\n")) })
	closed, _ := net.Listen("tcp", "127.0.0.1:0")
	gone := closed.Addr().String()
	closed.Close()
	at := func(p int) string { return fmt.Sprintf("127.0.0.1:%d", p) }
	if !socksAnswers(ctx, at(ok), watchdogTimeout) {
		t.Error("a SOCKS server did not count")
	}
	for name, addr := range map[string]string{"hung": at(stuck), "not SOCKS": at(http), "closed": gone} {
		if socksAnswers(ctx, addr, watchdogTimeout) {
			t.Errorf("%s counted as alive", name)
		}
	}
}

// TestCoreWatchdog: a core that stops answering on its port is reloaded
// after three misses in a row, three times an hour at most; one that
// answers, or that is stopped, is left alone.
func TestCoreWatchdog(t *testing.T) {
	shortWatchdog(t)
	_, stuck := listener(t, hung)
	home := t.TempDir()
	prof := fmt.Sprintf("mode: rule\nlisten: 127.0.0.1:%d\nrules:\n  - MATCH,DIRECT\n", stuck)
	if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(prof), 0o600); err != nil {
		t.Fatal(err)
	}
	c := &liveCore{}
	s, err := New(Config{Home: home, Core: c, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	now := time.Now()
	s.checkCore(ctx, now) // not running: nothing to greet
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	starts := c.starts
	check := func(n int) {
		for i := 0; i < n; i++ {
			now = now.Add(watchdogEvery)
			s.checkCore(ctx, now)
		}
	}
	check(2)
	if c.starts != starts {
		t.Fatal("reloaded after two misses")
	}
	check(1)
	if c.starts != starts+1 {
		t.Fatalf("not reloaded after three misses: %d starts", c.starts-starts)
	}
	check(6)
	if c.starts != starts+3 {
		t.Fatalf("%d reloads, want 3", c.starts-starts)
	}
	check(3) // a fourth within the hour: left as it is
	if c.starts != starts+3 {
		t.Fatalf("reloaded more than 3 times an hour: %d", c.starts-starts)
	}
	ev := watchdogEvents(s)
	if !strings.Contains(ev, "did not answer on 127.0.0.1:") || !strings.Contains(ev, "left as it is") {
		t.Errorf("events: %s", ev)
	}
	now = now.Add(time.Hour)
	check(3)
	if c.starts != starts+4 {
		t.Fatalf("not reloaded an hour later: %d", c.starts-starts)
	}

	// A core that answers is left alone; so is one that was stopped.
	_, ok := listener(t, socksServer)
	s.mu.Lock()
	s.prof.Listen = fmt.Sprintf("127.0.0.1:%d", ok)
	s.mu.Unlock()
	starts = c.starts
	check(6)
	if c.starts != starts {
		t.Fatal("a core that answers was reloaded")
	}
	s.mu.Lock()
	s.prof.Listen = fmt.Sprintf("127.0.0.1:%d", stuck)
	s.mu.Unlock()
	if _, err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	check(6)
	if c.starts != starts {
		t.Fatal("a stopped core was started")
	}
}

func watchdogEvents(s *Service) string {
	var b strings.Builder
	for _, e := range s.Events(0).Events {
		b.WriteString(e.Text + "\n")
	}
	return b.String()
}
