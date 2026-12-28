package daemon

import (
	"bytes"
	"context"
	"io"
	"log"
	"net/url"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/profile"
)

// Linker keeps the latest log lines of the core and of itself in memory,
// for the Logs page, `linker log` and the diagnostics export. Lines are
// redacted as they come in: what the buffer holds can be shown and
// exported as it is.

// LogLevels are the levels, most detailed first. A level keeps its own
// lines and those after it.
var LogLevels = core.LogLevels

// DefaultLogLevel is the level without a setting.
const DefaultLogLevel = "info"

// Buffer bounds. A line is cut to logMaxLine after its secrets are
// masked (core.MaxLogLine before).
const (
	logMaxLines = 2000
	logMaxBytes = 1 << 20
	logMaxLine  = 8 << 10
)

func logRank(level string) int { return core.LogRank(level) }

// logRing is the buffer: numbered lines, the oldest dropped first.
type logRing struct {
	mu    sync.Mutex
	lines []api.LogEntry
	bytes int
	next  int64
	subs  map[chan struct{}]struct{}
	boot  string // new for every ring (api.LogList.Boot)
}

func newLogRing() *logRing {
	return &logRing{next: 1, subs: map[chan struct{}]struct{}{}, boot: core.NewLogBoot()}
}

func (r *logRing) add(e api.LogEntry) {
	r.mu.Lock()
	e.ID = r.next
	r.next++
	r.lines = append(r.lines, e)
	r.bytes += len(e.Text)
	drop := 0
	for len(r.lines)-drop > logMaxLines || r.bytes > logMaxBytes && len(r.lines)-drop > 1 {
		r.bytes -= len(r.lines[drop].Text)
		drop++
	}
	if drop > 0 {
		r.lines = append(r.lines[:0], r.lines[drop:]...)
	}
	for c := range r.subs {
		select {
		case c <- struct{}{}:
		default:
		}
	}
	r.mu.Unlock()
}

// query returns up to limit lines after since that pass the filters,
// the latest ones, oldest first; and the cursor to ask from next.
func (r *logRing) query(since int64, level, source, q string, limit int) ([]api.LogEntry, int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if since >= r.next {
		since = 0 // a cursor from an earlier daemon: every line is new
	}
	min := logRank(level)
	q = strings.ToLower(q)
	out := []api.LogEntry{}
	for i := len(r.lines) - 1; i >= 0 && len(out) < limit; i-- {
		e := r.lines[i]
		if e.ID <= since {
			break
		}
		if logRank(e.Level) < min || source != "" && e.Source != source || q != "" && !strings.Contains(strings.ToLower(e.Text), q) {
			continue
		}
		out = append(out, e)
	}
	slices.Reverse(out)
	return out, r.next - 1
}

// subscribe returns a channel that is signalled when a line comes in, and
// a function that ends the subscription.
func (r *logRing) subscribe() (<-chan struct{}, func()) {
	c := make(chan struct{}, 1)
	r.mu.Lock()
	r.subs[c] = struct{}{}
	r.mu.Unlock()
	return c, func() {
		r.mu.Lock()
		delete(r.subs, c)
		r.mu.Unlock()
	}
}

// logState is what a line needs on its way in, read without s.mu: lines
// are written while it is held, too.
type logState struct {
	rank    atomic.Int32
	mu      sync.Mutex
	secret  *strings.Replacer
	longest int // the longest secret's length
}

// logLevel is the level in force: LINKER_CORE_LOG, else the setting,
// else DefaultLogLevel.
func (s *Service) logLevel() string {
	if v := os.Getenv("LINKER_CORE_LOG"); slices.Contains(LogLevels, v) {
		return v
	}
	if slices.Contains(LogLevels, s.st.LogLevel) {
		return s.st.LogLevel
	}
	return DefaultLogLevel
}

// applyLogLevel makes the level in force the buffer's filter. Callers
// hold s.mu (or own s alone, in New).
// The core is told too, so it skips the lines below it before formatting
// them.
func (s *Service) applyLogLevel() {
	level := s.logLevel()
	s.logState.rank.Store(int32(logRank(level)))
	if lv, ok := s.core.(core.LogLeveler); ok {
		lv.SetLogLevel(level)
	}
}

// addLog redacts and keeps a line, if its level passes.
func (s *Service) addLog(source, level, text string, at time.Time) {
	s.addLogCut(source, level, text, at, false)
}

// addLogCut is addLog for a line a core already cut (cut).
func (s *Service) addLogCut(source, level, text string, at time.Time, cut bool) {
	if logRank(level) < int(s.logState.rank.Load()) || strings.TrimSpace(text) == "" {
		return
	}
	s.logState.mu.Lock()
	rep, longest := s.logState.secret, s.logState.longest
	s.logState.mu.Unlock()
	s.logs.add(api.LogEntry{Time: at.UTC(), Level: level, Source: source, Text: cutRedact(text, cut, rep, longest)})
}

// cutRedact masks a line's secrets and cuts it to logMaxLine. A line
// already cut (at core.MaxLogLine) can end in part of a secret, which
// masking does not see: its last longest bytes go too.
func cutRedact(text string, cut bool, rep *strings.Replacer, longest int) string {
	text, c := core.CutLogLine(text, core.MaxLogLine)
	cut = cut || c
	text = redactLog(text, rep)
	if cut {
		text, _ = core.CutLogLine(text, max(0, len(text)-max(longest, 64)))
	}
	if short, c := core.CutLogLine(text, logMaxLine); c || cut {
		text = short + " …(cut)"
	}
	return text
}

// maskLogURL keeps an address with nothing after its host (Linker's own
// "API on http://127.0.0.1:9097") and masks every other one: a path or
// query may hold a token.
func maskLogURL(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.User == nil && (u.Path == "" || u.Path == "/") && u.RawQuery == "" && u.Fragment == "" {
		return raw
	}
	return MaskURL(raw)
}

var shareLinkUser = regexp.MustCompile(`\b([a-z][a-z0-9+.-]*://)[^\s/@"'<>]+@`)

// authPassword is the password the core quotes when a proxy port turns a
// client away ("authentication failed, username=…, password=…"): a near
// miss of the real one, so masked too.
var authPassword = regexp.MustCompile(`\b(password=)[^\s,]+`)

// redactLog masks secrets in a log line: every http(s) URL down to its
// host, the user part of any other link (share links carry the UUID or
// password there), and the known secrets wherever they appear.
func redactLog(text string, known *strings.Replacer) string {
	text = anyURL.ReplaceAllStringFunc(text, maskLogURL)
	text = shareLinkUser.ReplaceAllString(text, "${1}***@")
	text = authPassword.ReplaceAllString(text, "${1}***")
	if known != nil {
		text = known.Replace(text)
	}
	return text
}

// updateLogSecrets refreshes the secrets lines are masked with: node
// passwords, UUIDs and keys (profile and subscriptions), share links,
// subscription URLs with their tokens, and the LAN and listener passwords. Callers hold s.mu.
func (s *Service) updateLogSecrets() {
	var parts []string
	add := func(n profile.ProxyEntry) {
		if r, err := n.Resolve(); err == nil {
			parts = append(parts, r.Secrets()...)
		}
		parts = append(parts, n.Secrets()...)
		if n.URI != "" {
			parts = append(parts, n.URI)
		}
	}
	if s.prof != nil {
		for _, e := range s.prof.Proxies {
			add(e)
		}
		for _, sub := range s.prof.Subscriptions {
			parts = append(parts, urlSecretParts(sub.URL)...)
		}
		// Rule lists, the test URL and DNS servers can carry a token too
		// (in any scheme: tls://, quic://, h3:// are not masked as URLs).
		for _, rs := range s.prof.RuleSets {
			parts = append(parts, tokenURLParts(rs.URL)...)
		}
		parts = append(parts, tokenURLParts(s.prof.TestURL)...)
		// The passwords other devices give: the LAN password, listeners'.
		if a := s.prof.LANAuth; a != nil {
			parts = append(parts, a.Password)
		}
		for _, l := range s.prof.Listeners {
			for _, u := range l.Users {
				parts = append(parts, u.Password)
			}
		}
		for _, d := range slices.Concat(s.prof.DNS.Remote, s.prof.DNS.Direct, s.prof.DNS.ProxyServer) {
			parts = append(parts, tokenURLParts(d)...)
			parts = append(parts, dnsAccountID(d)...)
		}
		for _, resolver := range s.prof.DNS.Servers {
			parts = append(parts, urlSecretParts(resolver.URL)...)
		}
	}
	for _, m := range s.st.Modules {
		parts = append(parts, urlSecretParts(m.URL)...)
	}
	for _, c := range s.subs {
		for _, n := range c.Nodes {
			parts = append(parts, n.Secrets()...)
		}
	}
	// Longest first; very short values would mask ordinary words.
	parts = append(parts, s.extraSecrets...)
	parts = slices.DeleteFunc(parts, func(p string) bool { return len(p) < 4 })
	sort.Slice(parts, func(i, j int) bool { return len(parts[i]) > len(parts[j]) })
	parts = slices.Compact(parts)
	var rep *strings.Replacer
	if len(parts) > 0 {
		pairs := make([]string, 0, 2*len(parts))
		for _, p := range parts {
			pairs = append(pairs, p, "***")
		}
		rep = strings.NewReplacer(pairs...)
	}
	s.logState.mu.Lock()
	s.logState.secret = rep
	s.logState.longest = 0
	if len(parts) > 0 {
		s.logState.longest = len(parts[0])
	}
	s.logState.mu.Unlock()
}

// coreLogSink is what the core hands its lines to.
func (s *Service) coreLogSink(l core.LogLine) { s.addLogCut("core", l.Level, l.Text, l.Time, l.Cut) }

// LinkerLogWriter is an io.Writer for Linker's own log (the log
// package's output): each line becomes a "linker" line.
func (s *Service) LinkerLogWriter() io.Writer { return &lineWriter{line: s.addLinkerLine} }

func (s *Service) addLinkerLine(text string) {
	text = logStamp.ReplaceAllString(text, "")
	s.addLog("linker", linkerLevel(text), text, time.Now())
}

// lineWriter splits what is written into lines and hands each on, in the
// writer's goroutine: it never blocks on a reader. A line longer than
// core.MaxLogLine is handed on cut, and the rest of it dropped.
type lineWriter struct {
	mu   sync.Mutex
	buf  []byte
	skip bool // dropping the rest of an over-long line
	line func(string)
}

func (w *lineWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := len(p)
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		chunk := p
		if i >= 0 {
			chunk = p[:i]
		}
		if !w.skip {
			room := core.MaxLogLine + 1 - len(w.buf) // one more: to know it was cut
			w.buf = append(w.buf, chunk[:min(len(chunk), room)]...)
			if len(w.buf) > core.MaxLogLine {
				w.line(string(w.buf))
				w.buf, w.skip = w.buf[:0], true
			}
		}
		if i < 0 {
			break
		}
		if !w.skip {
			w.line(strings.TrimRight(string(w.buf), "\r"))
		}
		w.buf, w.skip = w.buf[:0], false
		p = p[i+1:]
	}
	return n, nil
}

// logStamp is the log package's date and time before a message.
var logStamp = regexp.MustCompile(`^\d{4}/\d{2}/\d{2} \d{2}:\d{2}:\d{2}(\.\d+)? `)

// linkerLevel guesses the level of one of Linker's own lines.
func linkerLevel(text string) string {
	t := strings.ToLower(text)
	switch {
	case strings.Contains(t, "panic") || strings.Contains(t, "fatal"):
		return "error"
	case strings.Contains(t, "error") || strings.Contains(t, "failed") || strings.Contains(t, "refused") || strings.Contains(t, "cannot"):
		return "warn"
	}
	return "info"
}

// CaptureLog sends Linker's own log to s's buffer too, keeping where it
// went (stderr, or the app's app.log). The daemon and the app call it
// once; tests need not.
func CaptureLog(s *Service) {
	log.SetOutput(io.MultiWriter(log.Writer(), s.LinkerLogWriter()))
}

// Logs answers GET /v1/logs.
func (s *Service) Logs(q api.LogQuery) api.LogList {
	limit := q.Limit
	if limit <= 0 {
		limit = 200
	}
	limit = min(limit, logMaxLines)
	lines, next := s.logs.query(q.Since, q.Level, q.Source, q.Q, limit)
	s.mu.Lock()
	level := s.logLevel()
	s.mu.Unlock()
	return api.LogList{Logs: lines, Next: next, Level: level, Boot: s.logs.boot}
}

// FollowLogs calls fn with each new batch of lines that pass q, starting
// after q.Since, until ctx ends or fn fails.
func (s *Service) FollowLogs(ctx context.Context, q api.LogQuery, fn func([]api.LogEntry) error) error {
	ch, stop := s.logs.subscribe()
	defer stop()
	since := q.Since
	for {
		lines, next := s.logs.query(since, q.Level, q.Source, q.Q, logMaxLines)
		since = next
		if len(lines) > 0 {
			if err := fn(lines); err != nil {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ch:
		}
	}
}
