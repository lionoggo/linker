package daemon

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"

	"github.com/chenhg5/linker/internal/core"
)

func diagOpen(t *testing.T, p string, share uint32) *os.File {
	t.Helper()
	n, _ := windows.UTF16PtrFromString(p)
	h, err := windows.CreateFile(n, windows.GENERIC_READ, share, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	return os.NewFile(uintptr(h), p)
}

func diagNames(t *testing.T, dir string) string {
	es, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var n []string
	for _, e := range es {
		n = append(n, e.Name())
	}
	return strings.Join(n, " ")
}

func TestDiagSharing(t *testing.T) {
	v := windows.RtlGetVersion()
	t.Logf("DIAG windows %d.%d.%d", v.MajorVersion, v.MinorVersion, v.BuildNumber)
	const rw = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE
	for _, c := range []struct {
		name string
		open func(string) *os.File
	}{
		{"os.Open", func(p string) *os.File {
			f, err := os.Open(p)
			if err != nil {
				t.Fatal(err)
			}
			return f
		}},
		{"share rw", func(p string) *os.File { return diagOpen(t, p, rw) }},
		{"share rw+delete", func(p string) *os.File { return diagOpen(t, p, rw|windows.FILE_SHARE_DELETE) }},
	} {
		dir := t.TempDir()
		p := filepath.Join(dir, "a.srs")
		_ = os.WriteFile(p, []byte("old"), 0o600)
		f := c.open(p)
		_ = os.WriteFile(p+".x", []byte("new"), 0o600)
		err := os.Rename(p+".x", p)
		var no syscall.Errno
		errors.As(err, &no)
		t.Logf("DIAG %s: rename over the open file: errno %d, %v", c.name, uint32(no), err)
		start := time.Now()
		err = writeFileSynced(p, []byte("newer"))
		t.Logf("DIAG %s: writeFileSynced: %v after %v; folder: %s", c.name, err, time.Since(start).Round(time.Millisecond), diagNames(t, dir))
		b := make([]byte, 10)
		n, rerr := f.Read(b)
		t.Logf("DIAG %s: the open handle reads %q %v", c.name, b[:n], rerr)
		f.Close()
		err = writeFileSynced(p, []byte("last"))
		now, _ := os.ReadFile(p)
		t.Logf("DIAG %s: once closed: %v, file %q", c.name, err, now)
	}
}

// What the enhanced mode of Windows really does: the core in Linker's own
// process, its files held by a reader for a short and for a long time.
func TestDiagWindowsCore(t *testing.T) {
	r := newInPlaceRigWith(t, func(c updatingHelper) core.Core { return ownFilesCore{c} }, "Ads")
	path := ruleListFile(r.ruleListBase("Ads"), "binary")
	for i, hold := range []time.Duration{0, 300 * time.Millisecond, 4 * time.Second} {
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		if hold == 0 {
			f.Close()
		} else {
			time.AfterFunc(hold, func() { f.Close() })
		}
		before := r.loads
		r.h.got = nil
		r.serve("Ads", fmt.Sprintf("v%d.example", i+2))
		start := time.Now()
		res, err := r.updateRuleSets(t.Context(), nil, false, true)
		b, _ := os.ReadFile(path)
		t.Logf("DIAG in-process core, held %v: %v after %v, %+v, starts %d, delivered %q, new content stored %v, folder %s", hold, err, time.Since(start).Round(time.Millisecond), res, r.loads-before, r.h.got,
			strings.Contains(string(b), fmt.Sprintf("v%d.example", i+2)), diagNames(t, filepath.Dir(path)))
		time.Sleep(max(0, hold-time.Since(start)) + 100*time.Millisecond)
		before = r.loads
		res, err = r.updateRuleSets(t.Context(), nil, false, true)
		b, _ = os.ReadFile(path)
		t.Logf("DIAG   the next update: %v %+v, starts %d, stored %v", err, res, r.loads-before, strings.Contains(string(b), fmt.Sprintf("v%d.example", i+2)))
	}
}

// The failing test's steps, with who holds the file.
func TestDiagDelivery(t *testing.T) {
	r := newInPlaceRig(t, "Ads")
	path := ruleListFile(r.ruleListBase("Ads"), "binary")
	written := make(chan error, 1)
	r.h.update = func(_ context.Context, tag, _ string) error {
		start := time.Now()
		err := os.Rename(path, path+".moved")
		t.Logf("DIAG inside the delivery: moving the file away: %v", err)
		if err == nil {
			_ = os.Rename(path+".moved", path)
		}
		go func() {
			err := writeFileSynced(path, []byte("newer"))
			t.Logf("DIAG a writer beside the delivery: %v after %v", err, time.Since(start).Round(time.Millisecond))
			written <- err
		}()
		time.Sleep(100 * time.Millisecond)
		return nil
	}
	r.serve("Ads", "v2.example")
	res := r.update("a writer beside it", false, 0, "set-Ads binary")
	t.Logf("DIAG %+v %v, stale %v", res, <-written, r.staleSets(r.ruleSetFiles(r.prof)))
}
