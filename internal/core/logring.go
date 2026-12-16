package core

import (
	"crypto/rand"
	"encoding/hex"
	"slices"
	"sync"
	"sync/atomic"
	"unicode/utf8"
)

// LogLevels are the log levels, most detailed first. A level keeps its
// own lines and those after it.
var LogLevels = []string{"trace", "debug", "info", "warn", "error"}

// LogRank orders levels: higher is more important. fatal and panic rank
// above error; an unknown level ranks as info.
func LogRank(level string) int {
	switch level {
	case "fatal", "panic":
		return len(LogLevels)
	}
	if i := slices.Index(LogLevels, level); i >= 0 {
		return i
	}
	return slices.Index(LogLevels, "info")
}

// MaxLogLine is the longest line a core hands on, in bytes: a longer one
// is cut (CutLogLine). Readers cut again after masking secrets, shorter.
const MaxLogLine = 64 << 10

// CutLogLine shortens s to at most max bytes, on a character boundary,
// and says whether it did.
func CutLogLine(s string, max int) (string, bool) {
	if len(s) <= max {
		return s, false
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut], true
}

// LogLeveler is implemented by cores that can skip log lines below a
// level before formatting them; the level is the least important one
// wanted.
type LogLeveler interface {
	SetLogLevel(level string)
}

// LogRing keeps the latest log lines at or above a level, each numbered:
// a reader asks for the lines after the last number it saw. It is what a
// core's sink can feed when someone else reads the lines later (the
// Linker Helper). Boot is new for every ring, so a reader can tell that
// the numbering started again.
type LogRing struct {
	mu       sync.Mutex
	maxLines int
	maxBytes int
	bytes    int
	lines    []NumberedLine
	next     int64
	rank     atomic.Int32
	Boot     string
}

// NumberedLine is a LogLine with its number in the ring.
type NumberedLine struct {
	ID int64 `json:"id"`
	LogLine
}

// NewLogBoot is a new random ID for a log whose numbering starts at 1.
func NewLogBoot() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// NewLogRing keeps at most maxLines lines and maxBytes bytes of text,
// at info and above until SetLevel.
func NewLogRing(maxLines, maxBytes int) *LogRing {
	r := &LogRing{maxLines: maxLines, maxBytes: maxBytes, next: 1, Boot: NewLogBoot()}
	r.rank.Store(int32(LogRank("info")))
	return r
}

// SetLevel makes the ring keep only lines at level and above from now.
func (r *LogRing) SetLevel(level string) { r.rank.Store(int32(LogRank(level))) }

// Wants reports whether a line at level would be kept.
func (r *LogRing) Wants(level string) bool { return LogRank(level) >= int(r.rank.Load()) }

// Add keeps l if its level is wanted, cut to MaxLogLine, dropping the
// oldest lines past the bounds.
func (r *LogRing) Add(l LogLine) {
	if !r.Wants(l.Level) {
		return
	}
	var cut bool
	l.Text, cut = CutLogLine(l.Text, MaxLogLine)
	l.Cut = l.Cut || cut
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines = append(r.lines, NumberedLine{ID: r.next, LogLine: l})
	r.next++
	r.bytes += len(l.Text)
	drop := 0
	for len(r.lines)-drop > r.maxLines || r.bytes > r.maxBytes && len(r.lines)-drop > 1 {
		r.bytes -= len(r.lines[drop].Text)
		drop++
	}
	if drop > 0 {
		r.lines = append(r.lines[:0], r.lines[drop:]...)
	}
}

// Since returns the lines numbered above since at level and above (all
// kept ones for ""), oldest first, and the number to ask from next time.
// A since beyond the ring (it restarted) returns every line.
func (r *LogRing) Since(since int64, level string) ([]NumberedLine, int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if since >= r.next {
		since = 0
	}
	min := 0
	if level != "" {
		min = LogRank(level)
	}
	var out []NumberedLine
	for _, l := range r.lines {
		if l.ID > since && LogRank(l.Level) >= min {
			out = append(out, l)
		}
	}
	return out, r.next - 1
}
