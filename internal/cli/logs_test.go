package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/client"
)

// log tail prints the latest lines, then each new one once, passing the
// filters and since along; JSON output is one object per line.
func TestLogTail(t *testing.T) {
	var mu sync.Mutex
	lines := []api.LogEntry{{ID: 1, Level: "warn", Source: "core", Text: "first"}, {ID: 2, Level: "error", Source: "core", Text: "second"}}
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		queries = append(queries, r.URL.RawQuery)
		since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
		out := api.LogList{Logs: []api.LogEntry{}, Next: since, Level: "info"}
		for _, l := range lines {
			if l.ID > since {
				out.Logs = append(out.Logs, l)
				out.Next = l.ID
			}
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	defer srv.Close()
	old := tailPoll
	tailPoll = 10 * time.Millisecond
	defer func() { tailPoll = old }()

	var buf syncBuffer
	level, source, q, n := "warn", "core", "", 20
	e := &Env{Stdout: &buf, JSON: true, client: client.NewWith(strings.TrimPrefix(srv.URL, "http://"), "t"),
		vals: map[string]any{"level": &level, "source": &source, "q": &q, "lines": &n}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error)
	go func() { _, err := tailLogs(ctx, e); done <- err }()
	wait := func(n int) {
		t.Helper()
		for i := 0; i < 200 && strings.Count(buf.String(), "\n") < n; i++ {
			time.Sleep(5 * time.Millisecond)
		}
	}
	wait(2)
	mu.Lock()
	lines = append(lines, api.LogEntry{ID: 3, Level: "warn", Source: "core", Text: "third"})
	mu.Unlock()
	wait(3)
	// Wait for a few more polls after "third" (from since=3), so a line
	// printed twice would show. A fixed sleep was too short on slow CI.
	polledAfter := func() int {
		mu.Lock()
		defer mu.Unlock()
		n := 0
		for _, q := range queries {
			if strings.Contains(q, "since=3") {
				n++
			}
		}
		return n
	}
	for i := 0; i < 400 && polledAfter() < 2; i++ {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, l := range strings.Split(strings.TrimSpace(buf.String()), "\n") {
		var x api.LogEntry
		if err := json.Unmarshal([]byte(l), &x); err != nil {
			t.Fatalf("not one JSON object per line: %q", l)
		}
		texts = append(texts, x.Text)
	}
	if strings.Join(texts, ",") != "first,second,third" {
		t.Fatalf("printed %v", texts)
	}
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(queries[0], "level=warn") || !strings.Contains(queries[0], "source=core") || !strings.Contains(queries[0], "limit=20") ||
		!strings.Contains(queries[len(queries)-1], "since=3") {
		t.Fatalf("queries: %v", queries)
	}
}

// --lines 0 prints only new lines.
func TestLogTailNoEarlierLines(t *testing.T) {
	var queries []string
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		queries = append(queries, r.URL.RawQuery)
		mu.Unlock()
		out := api.LogList{Logs: []api.LogEntry{}, Next: 7}
		if r.URL.Query().Get("since") == "" {
			out.Logs = append(out.Logs, api.LogEntry{ID: 7, Text: "old"})
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	defer srv.Close()
	old := tailPoll
	tailPoll = 10 * time.Millisecond
	defer func() { tailPoll = old }()
	var buf syncBuffer
	level, source, q, n := "", "", "", 0
	e := &Env{Stdout: &buf, JSON: true, client: client.NewWith(strings.TrimPrefix(srv.URL, "http://"), "t"),
		vals: map[string]any{"level": &level, "source": &source, "q": &q, "lines": &n}}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := tailLogs(ctx, e); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if buf.String() != "" || len(queries) < 2 || !strings.Contains(queries[0], "limit=1") || !strings.Contains(queries[1], "since=7") {
		t.Fatalf("printed %q, queries %v", buf.String(), queries)
	}
}

type syncBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}
