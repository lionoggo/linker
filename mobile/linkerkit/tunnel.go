package linkerkit

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sync"
	"time"

	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/core/remote"
	"github.com/chenhg5/linker/internal/core/singbox"
)

// Files in the directory the app and its VPN share (the App Group
// container on iOS, the app's files directory on Android).
const (
	// ConfigFile is the compiled core config the tunnel starts from. The
	// app rewrites it whenever the profile or a line choice changes, so
	// the tunnel can start without the app (Control Center, Shortcuts,
	// On-Demand). It holds node secrets: mode 0600.
	ConfigFile = "tunnel.json"
	// SocketFile is the tunnel's control socket (internal/core/remote).
	// Unix socket paths are limited to 104 bytes; App Group paths are
	// about 90, so the name stays short.
	SocketFile = "l.sock"
	// HomeDir holds the daemon's files (profile, subscriptions, rule sets).
	HomeDir = "linker"
)

// MemoryLimit is the Go runtime's soft limit in the iOS Packet Tunnel,
// below the extension's limit (about 50 MiB, which iOS enforces by killing
// it). Android has no such limit for a VpnService.
const MemoryLimit = 45 << 20

// Tunnel is the core running in the VPN: the iOS Packet Tunnel or the
// Android VpnService.
type Tunnel struct {
	dir  string
	core *singbox.Core
	ln   net.Listener
	srv  *http.Server
	mu   sync.Mutex
}

// StartTunnel starts the core from dir's ConfigFile with p as its
// platform, and serves the control socket in dir (the directory NewManager
// got).
func StartTunnel(dir string, p Platform) (*Tunnel, error) {
	if p == nil {
		return nil, errors.New("linkerkit: no platform")
	}
	if runtime.GOOS == "ios" {
		debug.SetMemoryLimit(MemoryLimit)
		debug.SetGCPercent(50)
	}
	return startTunnel(dir, singbox.NewWithPlatform(newPlatform(p)))
}

// loadConfig reads the tunnel config. Tests replace it to swap the TUN
// inbound for a local proxy port.
var loadConfig = func(dir string) ([]byte, error) {
	return os.ReadFile(filepath.Join(dir, ConfigFile))
}

func startTunnel(dir string, c *singbox.Core) (*Tunnel, error) {
	cfg, err := loadConfig(dir)
	if err != nil {
		return nil, fmt.Errorf("read the tunnel config (open Linker once): %w", err)
	}
	if err := c.Start(cfg); err != nil {
		return nil, err
	}
	t := &Tunnel{dir: dir, core: c}
	sock := filepath.Join(dir, SocketFile)
	_ = os.Remove(sock) // left behind by a tunnel that was killed
	ln, err := net.Listen("unix", sock)
	if err != nil {
		_ = c.Stop()
		return nil, fmt.Errorf("control socket: %w", err)
	}
	_ = os.Chmod(sock, 0o600)
	t.ln = ln
	srv := &http.Server{Handler: remote.Handler(tunnelCore{c}), ReadHeaderTimeout: 10 * time.Second}
	t.srv = srv
	go func() { _ = srv.Serve(ln) }() // not t.srv: Close clears it
	return t, nil
}

// Reload restarts the core from the ConfigFile (the app changed it while
// the socket was not reachable).
func (t *Tunnel) Reload() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	cfg, err := loadConfig(t.dir)
	if err != nil {
		return err
	}
	err = t.core.Start(cfg)
	debug.FreeOSMemory()
	return err
}

// Running reports whether the core runs: after a Reload that failed, the
// config before it may run again, or nothing does (then the VPN should
// stop rather than hold apps' traffic with no core behind it).
func (t *Tunnel) Running() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.core.Running()
}

// Sleep is NEPacketTunnelProvider.sleep (or the device going idle):
// give memory back.
func (t *Tunnel) Sleep() { debug.FreeOSMemory() }

// Wake is NEPacketTunnelProvider.wake.
func (t *Tunnel) Wake() {}

// Close stops the socket and the core.
func (t *Tunnel) Close() error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = t.srv.Shutdown(ctx)
		cancel()
		t.srv = nil
		_ = os.Remove(filepath.Join(t.dir, SocketFile))
	}
	return t.core.Stop()
}

// tunnelCore is the core as the control socket offers it. Stopping it
// alone would leave the VPN up with nothing behind it, so the app ends the
// VPN instead (Host.StopVPN). Start reloads.
type tunnelCore struct{ *singbox.Core }

func (tunnelCore) Stop() error {
	return errors.New("stop the VPN instead of the core")
}

var _ core.Core = tunnelCore{}
