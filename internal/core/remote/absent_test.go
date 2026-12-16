//go:build !windows

package remote

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestHelperAbsent(t *testing.T) {
	// A short directory: Unix socket paths are limited to about 100 bytes.
	dir, err := os.MkdirTemp("", "rh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })

	missing := filepath.Join(dir, "missing.sock")
	if err := Dial(missing).Stop(); !HelperAbsent(err) {
		t.Fatalf("missing socket not reported absent: %v", err)
	}

	// A socket file with nothing listening is refused, which a live Helper
	// with a full listen queue also does: not proof of absence.
	stale := filepath.Join(dir, "stale.sock")
	l, err := net.Listen("unix", stale)
	if err != nil {
		t.Fatal(err)
	}
	l.(*net.UnixListener).SetUnlinkOnClose(false)
	_ = l.Close()
	if err := Dial(stale).Stop(); err == nil || HelperAbsent(err) {
		t.Fatalf("a refused connection was reported absent: %v", err)
	}

	for _, err := range []error{nil, errors.New("Linker Helper: HTTP 500"), fmt.Errorf("Linker Helper: %w", context.DeadlineExceeded)} {
		if HelperAbsent(err) {
			t.Fatalf("%v must not prove the Helper is absent", err)
		}
	}
}

func TestUnreachable(t *testing.T) {
	dir, err := os.MkdirTemp("", "rh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if err := Dial(filepath.Join(dir, "missing.sock")).Stop(); !Unreachable(err) {
		t.Fatalf("no connection is not reported unreachable: %v", err)
	}
	if !Unreachable(fmt.Errorf("Linker Helper: %w", context.DeadlineExceeded)) {
		t.Fatal("a timeout is not reported unreachable")
	}
	// An answer, even an error, means the Helper's state is known.
	for _, err := range []error{nil, errors.New("Linker Helper: HTTP 500 Internal Server Error"), errNoPath} {
		if Unreachable(err) {
			t.Fatalf("%v reported unreachable", err)
		}
	}
}
