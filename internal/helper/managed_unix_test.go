//go:build unix

package helper

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/core/remote"
)

// A managed Helper restarts when its owner asks (Serve returns; launchd
// starts it again), stopping its core first; a Helper installed the old
// way has no /restart.
func TestServeManagedRestart(t *testing.T) {
	for _, managed := range []bool{true, false} {
		dir := t.TempDir()
		sock := filepath.Join(dir, "h.sock")
		fc := &fakeCore{}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			done <- Serve(ctx, Options{Socket: sock, Dir: filepath.Join(dir, "d"), OwnerUID: os.Getuid(), OwnerHome: dir, Core: fc, flush: func() {}, Managed: managed})
		}()
		for i := 0; i < 100; i++ {
			if _, err := os.Stat(sock); err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		c := remote.Dial(sock)
		err := c.Restart(context.Background())
		if !managed {
			if err == nil {
				t.Fatal("an unmanaged Helper restarted")
			}
			cancel()
			<-done
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("Serve: %v", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the managed Helper did not stop for the restart")
		}
		cancel()
	}
}
