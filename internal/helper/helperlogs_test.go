package helper

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadHelperLogsMissing(t *testing.T) {
	dir := t.TempDir()
	l := readHelperLogs(dir)
	if l.Dir != dir || l.Crash != "" || l.Log != "" || l.CrashSize != 0 || l.CrashModified != nil || l.LogModified != nil {
		t.Fatalf("no logs: %+v", l)
	}
}

// crash.log: its end, 64 KiB at most, with its whole size and time;
// helper.log: its last 200 lines.
func TestReadHelperLogsTails(t *testing.T) {
	dir := t.TempDir()
	crash := strings.Repeat("x", crashTailMax) + "fatal error: concurrent map writes\ngoroutine 1 [running]:\n"
	if err := os.WriteFile(filepath.Join(dir, "crash.log"), []byte(crash), 0o600); err != nil {
		t.Fatal(err)
	}
	var log strings.Builder
	for i := 1; i <= 500; i++ {
		fmt.Fprintf(&log, "2026/12/21 02:05:%02d linker helper: line %d\n", i%60, i)
	}
	if err := os.WriteFile(filepath.Join(dir, "helper.log"), []byte(log.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	l := readHelperLogs(dir)
	if len(l.Crash) != crashTailMax || !strings.HasSuffix(l.Crash, "goroutine 1 [running]:\n") || l.CrashSize != int64(len(crash)) || l.CrashModified == nil {
		t.Fatalf("crash: %d bytes, size %d, modified %v", len(l.Crash), l.CrashSize, l.CrashModified)
	}
	lines := strings.Split(strings.TrimSuffix(l.Log, "\n"), "\n")
	if len(lines) != logTailLines || !strings.HasSuffix(lines[0], "line 301") || !strings.HasSuffix(lines[len(lines)-1], "line 500") {
		t.Fatalf("log: %d lines, %q … %q", len(lines), lines[0], lines[len(lines)-1])
	}
	if l.LogSize != int64(log.Len()) || l.LogModified == nil {
		t.Fatalf("log size %d, modified %v", l.LogSize, l.LogModified)
	}
}

// A helper.log larger than what is read: the partial first line is
// dropped, whole lines only.
func TestReadHelperLogsLongLog(t *testing.T) {
	dir := t.TempDir()
	line := strings.Repeat("y", 2000) + "\n"
	body := strings.Repeat(line, 100) // 200 KB: more than helperLogRead
	if err := os.WriteFile(filepath.Join(dir, "helper.log"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	l := readHelperLogs(dir)
	for _, ln := range strings.Split(strings.TrimSuffix(l.Log, "\n"), "\n") {
		if len(ln) != 2000 {
			t.Fatalf("a partial line of %d bytes", len(ln))
		}
	}
	if len(l.Log) > helperLogRead || l.LogSize != int64(len(body)) {
		t.Fatalf("log %d bytes, size %d", len(l.Log), l.LogSize)
	}
}

func TestLastLines(t *testing.T) {
	for _, c := range []struct {
		in   string
		n    int
		cut  bool
		want string
	}{
		{"a\nb\nc\n", 2, false, "b\nc\n"},
		{"a\nb\nc", 2, false, "b\nc"},
		{"a\nb\n", 5, false, "a\nb\n"},
		{"rtial\nb\nc\n", 5, true, "b\nc\n"},
		{"", 3, false, ""},
	} {
		if got := string(lastLines([]byte(c.in), c.n, c.cut)); got != c.want {
			t.Errorf("lastLines(%q, %d, %v) = %q, want %q", c.in, c.n, c.cut, got, c.want)
		}
	}
}

// The Helper runs as root: a link in place of a log is not followed.
func TestReadHelperLogsNoLinks(t *testing.T) {
	dir := t.TempDir()
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("root's secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(dir, "crash.log")); err != nil {
		t.Skip(err)
	}
	if err := os.Symlink(secret, filepath.Join(dir, "helper.log")); err != nil {
		t.Skip(err)
	}
	if l := readHelperLogs(dir); l.Crash != "" || l.Log != "" {
		t.Fatalf("followed a link: %+v", l)
	}
}
