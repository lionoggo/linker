package helper

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// helper.log rotates at the cap, keeps one old file, never splits a line,
// and a log already too big from before the cap is cut down at once.
func TestCappedHelperLog(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "helper.log")
	// A log from before the cap: 5000 lines.
	var old strings.Builder
	for i := 0; i < 5000; i++ {
		fmt.Fprintf(&old, "old line %04d: connection refused\n", i)
	}
	if err := os.WriteFile(path, []byte(old.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	const limit = 4096
	c, err := openCappedLog(path, limit)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	size := func(p string) int64 {
		fi, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		return fi.Size()
	}
	if size(path) != 0 || size(path+".1") > limit {
		t.Fatalf("at open: log %d, old %d bytes", size(path), size(path+".1"))
	}
	b, _ := os.ReadFile(path + ".1")
	if !strings.HasPrefix(string(b), "old line ") || !strings.HasSuffix(string(b), "old line 4999: connection refused\n") {
		t.Fatalf("old file keeps the end, from a line start: %q…%q", b[:20], b[len(b)-20:])
	}
	l := log.New(c, "", 0)
	for i := 0; i < 1000; i++ {
		l.Printf("new line %04d: dial tcp 192.0.2.1:443: i/o timeout", i)
		if size(path) > limit {
			t.Fatalf("line %d: log grew to %d", i, size(path))
		}
	}
	for _, p := range []string{path, path + ".1"} {
		b, _ := os.ReadFile(p)
		for _, line := range strings.Split(strings.TrimSuffix(string(b), "\n"), "\n") {
			if !strings.HasPrefix(line, "new line ") || !strings.HasSuffix(line, "i/o timeout") {
				t.Fatalf("%s: split or stale line %q", filepath.Base(p), line)
			}
		}
		if fi, _ := os.Stat(p); runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
			t.Fatalf("%s: mode %v", filepath.Base(p), fi.Mode().Perm())
		}
	}
	b, _ = os.ReadFile(path)
	if !strings.Contains(string(b), "new line 0999") {
		t.Fatal("the newest line is not in helper.log")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "helper.log*")); len(left) != 2 {
		t.Fatalf("files: %v", left)
	}
}
