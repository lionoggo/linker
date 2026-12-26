//go:build !windows

package dual

import (
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/core/remote"
)

// helperSocket is a socket path for a Helper that is not there yet.
func helperSocket(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "lh") // short: socket paths are limited
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return filepath.Join(dir, "s")
}

// fakeHelper serves the Helper's /start and /info on sock, answering
// /start with status, and counts the starts it got.
func fakeHelper(t *testing.T, sock string, status int, starts *atomic.Int32) {
	os.Remove(sock) // the socket file of a Helper that went away
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Error(err)
		return
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /start", func(w http.ResponseWriter, r *http.Request) {
		starts.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		if status != http.StatusOK {
			json.NewEncoder(w).Encode(map[string]string{"Error": "the core did not start: bad config"})
			return
		}
		w.Write([]byte(`{"forwarding":"on"}`))
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
}

// staleSocket leaves a socket file at sock with nothing listening, as a
// Helper that has just exited does.
func staleSocket(t *testing.T, sock string) {
	t.Helper()
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	ln.Close()
}

// onHelper is a dual core whose current core is the Helper at sock.
func onHelper(sock string) *Core {
	d := New(&fake{}, remote.Dial(sock))
	d.remote = true
	return d
}

// A start while the Helper restarts waits for it, then starts: whether
// its old socket is still there (refused) or not there yet.
func TestStartWaitsForARestartingHelper(t *testing.T) {
	for _, stale := range []bool{true, false} {
		sock := helperSocket(t)
		if stale {
			staleSocket(t, sock)
		}
		var starts atomic.Int32
		time.AfterFunc(1200*time.Millisecond, func() { fakeHelper(t, sock, http.StatusOK, &starts) })
		began := time.Now()
		fw, err := onHelper(sock).StartForwarding([]byte("{}"), true)
		if err != nil || fw != "on" {
			t.Fatalf("stale socket %v: %q %v", stale, fw, err)
		}
		if took := time.Since(began); took < time.Second || starts.Load() != 1 {
			t.Fatalf("stale socket %v: started after %s, %d starts", stale, took, starts.Load())
		}
	}
}

// A Helper that does not come back fails the start after
// HelperRestartWait, saying it is restarting and what the dial said.
func TestStartGivesUpOnAnAbsentHelper(t *testing.T) {
	old := HelperRestartWait
	HelperRestartWait = time.Second
	defer func() { HelperRestartWait = old }()
	for _, stale := range []bool{true, false} {
		sock := helperSocket(t)
		want := "no such file"
		if stale {
			staleSocket(t, sock)
			want = "connection refused"
		}
		began := time.Now()
		err := onHelper(sock).Start([]byte("{}"))
		took := time.Since(began)
		if !errors.Is(err, ErrHelperRestarting) || !strings.HasPrefix(err.Error(), ErrHelperRestarting.Error()) || !strings.Contains(err.Error(), want) {
			t.Fatalf("stale socket %v: %v", stale, err)
		}
		if took < 700*time.Millisecond || took > 3*time.Second {
			t.Fatalf("stale socket %v: gave up after %s", stale, took)
		}
	}
}

// A Helper that answers, even with an error, is not asked again.
func TestStartDoesNotRetryAHelperAnswer(t *testing.T) {
	sock := helperSocket(t)
	var starts atomic.Int32
	fakeHelper(t, sock, http.StatusInternalServerError, &starts)
	d := onHelper(sock)
	if err := d.Start([]byte("{}")); err == nil || err.Error() != "the core did not start: bad config" || starts.Load() != 1 {
		t.Fatalf("%v (%d starts)", err, starts.Load())
	}
	if _, err := d.StartForwarding([]byte("{}"), false); err == nil || errors.Is(err, ErrHelperRestarting) || starts.Load() != 2 {
		t.Fatalf("forwarding: %v (%d starts)", err, starts.Load())
	}
}

// refusingCore is a core whose start fails like a refused dial.
type refusingCore struct {
	fake
	err error
}

func (r *refusingCore) Start([]byte) error { r.starts++; return r.err }

// The local core is never waited on as if it were the Helper.
func TestLocalStartIsNotHeldUp(t *testing.T) {
	refused := &net.OpError{Op: "dial", Net: "unix", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
	if !helperAway(refused) {
		t.Fatal("a refused dial is the Helper away")
	}
	local := &refusingCore{err: refused}
	d := New(local, nil)
	began := time.Now()
	if err := d.Start(nil); err == nil || errors.Is(err, ErrHelperRestarting) || local.starts != 1 || time.Since(began) > 500*time.Millisecond {
		t.Fatalf("local: %v after %s, %d starts", err, time.Since(began), local.starts)
	}
}
