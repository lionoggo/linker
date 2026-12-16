package singbox

import (
	"context"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/sagernet/sing-box/log"

	"github.com/chenhg5/linker/internal/core"
)

// The sink gets the box's lines of every level, even below the config's
// level, as plain text: no colors, no level or time prefix.
func TestLogSink(t *testing.T) {
	var mu sync.Mutex
	var lines []core.LogLine
	c := New()
	c.SetLogSink(func(l core.LogLine) {
		mu.Lock()
		lines = append(lines, l)
		mu.Unlock()
	})
	cfg := fmt.Sprintf(`{"log": {"level": "error"}, "inbounds": [{"type": "mixed", "tag": "mixed-in", "listen": "127.0.0.1", "listen_port": %d}], "outbounds": [{"type": "direct"}]}`, freePort(t))
	if err := c.Start([]byte(cfg)); err != nil {
		t.Fatal(err)
	}
	if err := c.Stop(); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	var info bool
	for _, l := range lines {
		if strings.ContainsAny(l.Text, "\x1b\n") || strings.HasPrefix(l.Text, "INFO") || l.Time.IsZero() {
			t.Errorf("not clean: %q", l.Text)
		}
		info = info || l.Level == "info" && strings.Contains(l.Text, "mixed-in")
	}
	if !info {
		t.Fatalf("no info line about the inbound in %d lines: %+v", len(lines), lines)
	}
	// Stopped sink: nothing more.
	c.SetLogSink(nil)
}

func TestCleanLogText(t *testing.T) {
	for in, want := range map[string]string{
		"\x1b[36mINFO\x1b[0m[0003] inbound/mixed[in]: started\n": "inbound/mixed[in]: started",
		"+0800 2026-12-03 10:00:00 WARN dns: slow":               "dns: slow",
		"plain text": "plain text",
	} {
		if got := cleanLogText(in); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}

// Below the level set, lines are dropped before any work; long ones are
// cut and say so.
func TestLogWriterLevelAndCut(t *testing.T) {
	var got []core.LogLine
	c := New()
	c.SetLogSink(func(l core.LogLine) { got = append(got, l) })
	c.SetLogLevel("warn")
	w := logWriter{c}
	w.WriteMessage(log.LevelDebug, "debug line")
	w.WriteMessage(log.LevelInfo, "info line")
	w.WriteMessage(log.LevelWarn, "WARN[0001] warn line")
	w.WriteMessage(log.LevelError, strings.Repeat("x", core.MaxLogLine+10))
	if len(got) != 2 || got[0].Text != "warn line" || got[0].Cut || !got[1].Cut || len(got[1].Text) != core.MaxLogLine {
		t.Fatalf("got %d lines: %+v", len(got), got)
	}
}

// What a trace line costs at info, through sing-box's logger: without
// Linker's writer (but with the Clash API's observer, as Linker runs it),
// and with the writer attached. sing-box builds the message either way;
// the writer adds its formatting and a level check.
//
//	go test -tags "$(TAGS)" -bench LogBelowLevel -benchmem ./internal/core/singbox
func BenchmarkLogBelowLevel(b *testing.B) {
	for _, tc := range []struct {
		name   string
		attach bool
		level  string // what the writer passes on
	}{{"observer only", false, "info"}, {"with writer", true, "info"}, {"with writer, no level check", true, "trace"}} {
		attach := tc.attach
		b.Run(tc.name, func(b *testing.B) {
			c := New()
			c.SetLogSink(func(core.LogLine) {})
			c.SetLogLevel(tc.level)
			f := log.NewDefaultFactory(context.Background(), log.Formatter{}, io.Discard, "", nil, true)
			f.SetLevel(log.LevelInfo)
			if attach {
				f.(interface{ AttachPlatformWriter(log.PlatformWriter) }).AttachPlatformWriter(logWriter{c})
			}
			if err := f.Start(); err != nil {
				b.Fatal(err)
			}
			defer f.Close()
			l := f.NewLogger("outbound/shadowsocks[Tokyo 01]")
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				l.Trace("outbound connection to www.example.com:443 via 203.0.113.5:8388, attempt ", i)
			}
		})
	}
}
