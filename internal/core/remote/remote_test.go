package remote

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/chenhg5/linker/internal/core"
)

type identityCore struct{ core.Core }

func (identityCore) Name() string    { return "fixture" }
func (identityCore) Version() string { return "fixture" }
func (identityCore) Running() bool   { return false }
func TestDeviceIdentityUsesOptionalHelperFeatures(t *testing.T) {
	if !slices.Contains(serve(t, Handler(identityCore{})).HelperFeatures(), core.FeatureDeviceMAC) {
		t.Fatal("device feature lost through RPC")
	}
	for _, features := range [][]string{nil, {core.FeatureLimits}} {
		old := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			info := map[string]any{"Revision": "same-or-other-revision"}
			if features != nil {
				info["Features"] = features
			}
			_ = json.NewEncoder(w).Encode(info)
		}))
		if slices.Contains(old.HelperFeatures(), core.FeatureDeviceMAC) {
			t.Fatal("absent device feature treated as supported")
		}
	}
}

func TestLifecycleVersionCheckHonorsDeadline(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	defer close(release)
	transport := &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "tcp", server.Listener.Addr().String())
	}}
	defer transport.CloseIdleConnections()
	c := &Client{hc: &http.Client{Transport: transport}}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := c.LinkerVersionContext(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("lifecycle check ignored deadline: %v", err)
	}
}

func TestRunningContextReportsUnknownHelperStatus(t *testing.T) {
	for _, tc := range []struct {
		body    string
		code    int
		running bool
		wantErr bool
	}{
		{`{"Running":false}`, http.StatusOK, false, false},
		{`{"Running":true}`, http.StatusOK, true, false},
		{`{}`, http.StatusOK, false, true},
		{`{"Running":null}`, http.StatusOK, false, true},
		{`{"Error":"fixture RPC error"}`, http.StatusInternalServerError, false, true},
	} {
		c := serve(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(tc.code)
			_, _ = w.Write([]byte(tc.body))
		}))
		running, err := c.RunningContext(t.Context())
		if running != tc.running || (err != nil) != tc.wantErr {
			t.Fatalf("status %d %s: got running=%t, err=%v", tc.code, tc.body, running, err)
		}
	}
}

type histCore struct{ core.Core }

func (histCore) ClosedConnections(since uint64) ([]core.Connection, uint64, error) {
	all := []core.Connection{{ID: "1", Host: "a.com", SourceIP: "192.0.2.2", SourcePort: "50000", SourceName: "TV.local"}, {ID: "2", Host: "b.com", End: time.Unix(5, 0)}}
	if since >= 2 {
		return nil, 2, nil
	}
	return all[since:], 2, nil
}

func serve(t *testing.T, h http.Handler) *Client {
	t.Helper()
	dir, err := os.MkdirTemp("", "lr")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Skipf("unix sockets: %v", err)
	}
	srv := &http.Server{Handler: h}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return Dial(sock)
}

func TestClosedConnections(t *testing.T) {
	c := serve(t, Handler(histCore{}))
	conns, next, err := c.ClosedConnections(0)
	if err != nil || next != 2 || len(conns) != 2 || conns[1].Host != "b.com" || !conns[1].End.Equal(time.Unix(5, 0)) {
		t.Fatalf("got %+v, %d, %v", conns, next, err)
	}
	if conns[0].SourceIP != "192.0.2.2" || conns[0].SourcePort != "50000" || conns[0].SourceName != "TV.local" {
		t.Fatalf("source metadata lost: %+v", conns[0])
	}
	conns, next, err = c.ClosedConnections(next)
	if err != nil || next != 2 || len(conns) != 0 {
		t.Fatalf("second read: %+v, %d, %v", conns, next, err)
	}
}

func TestClosedConnectionsOldHelper(t *testing.T) {
	// A helper from before /closed existed answers 404: no history, no error.
	mux := http.NewServeMux()
	mux.HandleFunc("POST /info", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("{}")) })
	c := serve(t, mux)
	conns, next, err := c.ClosedConnections(7)
	if err != nil || len(conns) != 0 || next != 7 {
		t.Fatalf("got %+v, %d, %v", conns, next, err)
	}
}

// logCore hands lines to its sink when told to and records the level
// it is asked to keep.
type logCore struct {
	histCore
	sink  *func(core.LogLine)
	level *string
}

func (c logCore) SetLogSink(fn func(core.LogLine)) { *c.sink = fn }
func (c logCore) SetLogLevel(level string)         { *c.level = level }

// The helper serves its core's log lines after a cursor, at info and
// above until the daemon asks for a level; then it keeps that level and
// tells the core.
func TestLogs(t *testing.T) {
	var sink func(core.LogLine)
	var level string
	c := serve(t, Handler(logCore{sink: &sink, level: &level}))
	if sink == nil || level != "info" {
		t.Fatalf("Handler did not take the core's log (level %q)", level)
	}
	sink(core.LogLine{Level: "debug", Text: "dropped"})
	sink(core.LogLine{Level: "info", Text: "one"})
	sink(core.LogLine{Level: "warn", Text: "two"})
	lines, next, boot, err := c.Logs(context.Background(), 0, "")
	if err != nil || next != 2 || len(lines) != 2 || lines[1].Text != "two" || lines[1].ID != 2 || boot == "" {
		t.Fatalf("%+v %d %q %v", lines, next, boot, err)
	}
	sink(core.LogLine{Level: "info", Text: "three"})
	if lines, next, _, err = c.Logs(context.Background(), next, "warn"); err != nil || next != 3 || len(lines) != 0 || level != "warn" {
		t.Fatalf("warn: %+v %d %v, core level %q", lines, next, err, level)
	}
	sink(core.LogLine{Level: "info", Text: "four"}) // below warn now: not kept
	sink(core.LogLine{Level: "error", Text: "five"})
	if lines, next, _, err = c.Logs(context.Background(), next, "warn"); err != nil || next != 4 || len(lines) != 1 || lines[0].Text != "five" {
		t.Fatalf("after: %+v %d %v", lines, next, err)
	}
}

// The ring keeps at most its lines and bytes, cuts long lines, and a
// new ring has a new boot.
func TestLogRingBounds(t *testing.T) {
	r := core.NewLogRing(3, 100)
	for _, s := range []string{"a", "b", "c", "d"} {
		r.Add(core.LogLine{Text: s})
	}
	lines, next := r.Since(0, "")
	if len(lines) != 3 || lines[0].Text != "b" || next != 4 {
		t.Fatalf("%+v %d", lines, next)
	}
	// A cursor from before a restart (beyond the ring) reads everything.
	if lines, _ := r.Since(99, ""); len(lines) != 3 {
		t.Fatalf("restart: %+v", lines)
	}
	r.Add(core.LogLine{Text: strings.Repeat("x", 100)})
	if lines, _ := r.Since(0, ""); len(lines) != 1 || len(lines[0].Text) != 100 {
		t.Fatalf("byte bound: %d lines", len(lines))
	}
	big := core.NewLogRing(10, 1<<30)
	big.Add(core.LogLine{Text: strings.Repeat("é", core.MaxLogLine)})
	if lines, _ := big.Since(0, ""); len(lines[0].Text) > core.MaxLogLine || !lines[0].Cut || !utf8.ValidString(lines[0].Text) {
		t.Fatalf("long line: %d bytes, cut %v", len(lines[0].Text), lines[0].Cut)
	}
	if core.NewLogRing(1, 1).Boot == r.Boot {
		t.Fatal("two rings share a boot")
	}
}

type stopCore struct {
	core.Core
	stops, forced *int
}

func (c stopCore) Stop() error      { *c.stops++; return nil }
func (c stopCore) ForceStop() error { *c.forced++; return nil }

// /stop stops the usual way; with Force it asks a core that can for a
// forced stop. An empty body (an older client) is a plain stop.
func TestStopForce(t *testing.T) {
	var stops, forced int
	c := serve(t, Handler(stopCore{stops: &stops, forced: &forced}))
	if err := c.Stop(); err != nil || stops != 1 || forced != 0 {
		t.Fatalf("stop: %v, stops %d, forced %d", err, stops, forced)
	}
	if err := c.ForceStop(); err != nil || stops != 1 || forced != 1 {
		t.Fatalf("force stop: %v, stops %d, forced %d", err, stops, forced)
	}
}

// statsCore has three open connections and lists them on request.
type statsCore struct {
	core.Core
	lists *int
}

func (statsCore) Totals() (int64, int64, error) { return 0, 0, nil }
func (c statsCore) Connections() ([]core.Connection, error) {
	*c.lists++
	return []core.Connection{{ID: "1"}, {ID: "2"}, {ID: "3"}}, nil
}
func (statsCore) CloseConnection(string) error { return nil }

func TestConnectionCount(t *testing.T) {
	lists := 0
	c := serve(t, Handler(statsCore{lists: &lists}))
	if n, err := c.ConnectionCount(); err != nil || n != 3 {
		t.Fatalf("got %d, %v", n, err)
	}
}

func TestConnectionCountOldHelper(t *testing.T) {
	// A helper from before /connection-count existed answers 404: the
	// client lists the connections instead, and stops asking for a count.
	counts := 0
	mux := http.NewServeMux()
	mux.HandleFunc("POST /connection-count", func(w http.ResponseWriter, r *http.Request) {
		counts++
		http.NotFound(w, r)
	})
	mux.HandleFunc("POST /connections", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"id":"1"},{"id":"2"}]`))
	})
	c := serve(t, mux)
	for range 3 {
		if n, err := c.ConnectionCount(); err != nil || n != 2 {
			t.Fatalf("got %d, %v", n, err)
		}
	}
	if counts != 1 {
		t.Fatalf("asked an old helper for a count %d times", counts)
	}
}

// A Helper older than POST /helper-logs answers 404: "update Linker",
// not an obscure HTTP error.
func TestHelperLogsOldHelper(t *testing.T) {
	c := serve(t, Handler(histCore{}))
	if _, err := c.HelperLogs(context.Background()); !errors.Is(err, core.ErrHelperTooOld) {
		t.Fatalf("got %v, want ErrHelperTooOld", err)
	}
}
