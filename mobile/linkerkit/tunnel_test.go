package linkerkit

import (
	"errors"
	"fmt"
	"os"
	"testing"

	"github.com/chenhg5/linker/internal/core/singbox"
)

// A Reload that cannot read its config fails without stopping the core,
// and Running says so; after Close nothing runs.
func TestTunnelRunningAfterFailedReload(t *testing.T) {
	dir, err := os.MkdirTemp("", "lk") // unix sockets want a short path
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	port := freePort(t)
	cfg := fmt.Sprintf(`{"log":{"level":"error"},"inbounds":[{"type":"mixed","tag":"tun-in","listen":"127.0.0.1","listen_port":%d}],"outbounds":[{"type":"direct","tag":"DIRECT"}],"route":{"final":"DIRECT"}}`, port)
	old := loadConfig
	t.Cleanup(func() { loadConfig = old })
	loadConfig = func(string) ([]byte, error) { return []byte(cfg), nil }

	tun, err := startTunnel(dir, singbox.New())
	if err != nil {
		t.Fatal(err)
	}
	if !tun.Running() {
		t.Fatal("not running after start")
	}
	loadConfig = func(string) ([]byte, error) { return nil, errors.New("gone") }
	if err := tun.Reload(); err == nil {
		t.Fatal("reload without a config succeeded")
	}
	if !tun.Running() {
		t.Fatal("a reload that could not read its config stopped the core")
	}
	if err := tun.Close(); err != nil {
		t.Fatal(err)
	}
	if tun.Running() {
		t.Fatal("running after Close")
	}
}
