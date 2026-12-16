package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"strconv"
	"time"

	"github.com/chenhg5/linker/internal/api"
)

// logLevels are the levels `log list` and `log tail` filter by.
var logLevels = []string{"trace", "debug", "info", "warn", "error"}

// logFlags are the filters `log list` and `log tail` share.
var logFlags = []FlagSpec{
	{Name: "level", Kind: KindString, Usage: "this level and above", Enum: logLevels},
	{Name: "source", Kind: KindString, Usage: "core (the proxy core, and the Linker Helper's in enhanced mode) or linker", Enum: []string{"core", "linker"}},
	{Name: "q", Kind: KindString, Usage: "only lines with this text (any case)"},
}

// logPath is GET /v1/logs with the shared filters, since and limit.
func logPath(e *Env, since int64, limit int) string {
	q := url.Values{}
	for _, k := range []string{"level", "source", "q"} {
		if v := e.Str(k); v != "" {
			q.Set(k, v)
		}
	}
	if since > 0 {
		q.Set("since", strconv.FormatInt(since, 10))
	}
	if limit > 0 {
		q.Set("limit", strconv.Itoa(limit))
	}
	return "/v1/logs?" + q.Encode()
}

func listLogs(ctx context.Context, e *Env) (any, error) {
	var out api.LogList
	err := call(ctx, e, "GET", logPath(e, 0, e.Int("limit")), nil, &out)
	return out, err
}

// tailPoll is how often `log tail` asks for new lines.
var tailPoll = time.Second

// tailLogs prints the latest --lines lines, then new ones as they come
// (one JSON object per line when output is JSON), until interrupted.
func tailLogs(ctx context.Context, e *Env) (any, error) {
	// --lines 0 prints no earlier line: one is asked for, for the cursor.
	n := e.Int("lines")
	var first api.LogList
	if err := call(ctx, e, "GET", logPath(e, 0, max(n, 1)), nil, &first); err != nil {
		return nil, err
	}
	if n <= 0 {
		first.Logs = nil
	}
	enc := json.NewEncoder(e.Stdout)
	write := func(lines []api.LogEntry) {
		for _, l := range lines {
			if e.JSON {
				_ = enc.Encode(l)
			} else {
				writeLogLine(e.Stdout, l)
			}
		}
	}
	write(first.Logs)
	next := first.Next
	for {
		select {
		case <-ctx.Done():
			return nil, nil
		case <-time.After(tailPoll):
		}
		var more api.LogList
		if err := call(ctx, e, "GET", logPath(e, next, 2000), nil, &more); err != nil {
			if ctx.Err() != nil {
				return nil, nil
			}
			return nil, err
		}
		write(more.Logs)
		next = more.Next
	}
}

func writeLogLine(w io.Writer, l api.LogEntry) {
	fmt.Fprintf(w, "%s %-5s %-6s %s\n", l.Time.Local().Format("15:04:05.000"), l.Level, l.Source, l.Text)
}

func humanLogs(w io.Writer, v any) {
	list := v.(api.LogList)
	for _, l := range list.Logs {
		writeLogLine(w, l)
	}
	if len(list.Logs) == 0 {
		fmt.Fprintf(w, "no log lines (keeping %s and above; change with `linker settings set --log-level`)\n", list.Level)
	}
}
