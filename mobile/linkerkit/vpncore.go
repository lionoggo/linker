package linkerkit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/core/remote"
	"github.com/chenhg5/linker/internal/core/singbox"
)

// Host is what the app (Swift or Kotlin) does for the daemon: turn the VPN
// on and off (iOS: NETunnelProviderManager; Android: VpnService.prepare,
// then start the service), and say which network the phone is on.
// Structured values cross the boundary as JSON.
type Host interface {
	// StartVPN starts the VPN (the first time, the system asks the person
	// to allow it). It may return before the VPN is up; Linker waits for
	// its control socket.
	StartVPN() error
	// StopVPN stops the VPN.
	StopVPN() error
	// NetworkJSON describes the current network for network policies and
	// SUBNET rules, as internal/netinfo.Snapshot JSON: {"interface":
	// "en0", "type": "wifi", "ssid": "Home", "addrs": ["192.168.1.5/24"],
	// "gateway": "192.168.1.1"}. "" when unknown.
	NetworkJSON() string
	// SecretGet, SecretSet and SecretDelete keep small secrets (an AI
	// assistant's API key, a WebDAV password) in the phone's own store: the
	// Keychain on iOS, values encrypted with an Android Keystore key on
	// Android. SecretGet returns "" for a secret that is not set (or cannot
	// be read). Names are
	// a-z, 0-9 and -; values are at most 1024 bytes.
	SecretGet(name string) string
	SecretSet(name, value string) error
	SecretDelete(name string) error
}

// startWait is how long Start waits for a tunnel it asked for to answer.
const startWait = 20 * time.Second

// vpnCore is the daemon's core inside the phone app: the core itself runs
// in the VPN (Tunnel) and is driven over its control socket. Starting
// writes the config for the tunnel to start from, then reloads a running
// tunnel or asks the app to start one; stopping stops the tunnel.
type vpnCore struct {
	*remote.Client
	dir   string
	host  Host
	check *singbox.Core // checks configs in the app; never started

	mu  sync.Mutex
	cfg []byte // last config written, for line choices (Select)
}

var _ core.Core = (*vpnCore)(nil)

func newVPNCore(dir string, host Host) *vpnCore {
	return &vpnCore{Client: remote.Dial(filepath.Join(dir, SocketFile)), dir: dir, host: host, check: singbox.NewWithPlatform(newPlatform(checkOnly{}))}
}

func (v *vpnCore) Name() string    { return v.check.Name() }
func (v *vpnCore) Version() string { return v.check.Version() }

// Check validates in the app's process, so a bad config never reaches the
// tunnel (and the check costs the tunnel no memory).
func (v *vpnCore) Check(config []byte) error { return v.check.Check(config) }

// Running reports whether the tunnel answers and runs a core.
func (v *vpnCore) Running() bool {
	if _, err := os.Stat(v.Socket()); err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if v.Ping(ctx) != nil {
		return false
	}
	return v.Client.Running()
}

func (v *vpnCore) writeConfig(config []byte) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := writeFile(filepath.Join(v.dir, ConfigFile), config); err != nil {
		return fmt.Errorf("save the tunnel config: %w", err)
	}
	v.cfg = append(v.cfg[:0], config...)
	return nil
}

// Start implements core.Core.
func (v *vpnCore) Start(config []byte) error {
	if err := v.writeConfig(config); err != nil {
		return err
	}
	if v.Running() {
		return v.Client.Start(config)
	}
	if v.host == nil {
		return errors.New("the VPN cannot be started from here")
	}
	if err := v.host.StartVPN(); err != nil {
		return fmt.Errorf("start the VPN: %w", err)
	}
	deadline := time.Now().Add(startWait)
	for time.Now().Before(deadline) {
		if v.Running() {
			return nil
		}
		time.Sleep(200 * time.Millisecond)
	}
	return errors.New("the VPN did not start; check the system's VPN settings")
}

// Stop implements core.Core.
func (v *vpnCore) Stop() error {
	if v.host == nil {
		return nil
	}
	if err := v.host.StopVPN(); err != nil {
		return err
	}
	for i := 0; i < 25 && v.Running(); i++ {
		time.Sleep(200 * time.Millisecond)
	}
	return nil
}

// Select switches the running tunnel and makes the choice part of the
// saved config, so a tunnel started later (without the app) keeps it.
func (v *vpnCore) Select(group, member string) error {
	if err := v.Client.Select(group, member); err != nil {
		return err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if len(v.cfg) == 0 {
		b, err := os.ReadFile(filepath.Join(v.dir, ConfigFile))
		if err != nil {
			return nil // nothing saved yet: the next Start writes it
		}
		v.cfg = b
	}
	next, err := withSelected(v.cfg, group, member)
	if err != nil {
		return nil // not ours to break the choice over; it applies now
	}
	if err := writeFile(filepath.Join(v.dir, ConfigFile), next); err != nil {
		return nil
	}
	v.cfg = next
	return nil
}

// withSelected sets the default member of the selector outbound group.
func withSelected(config []byte, group, member string) ([]byte, error) {
	var m map[string]any
	if err := json.Unmarshal(config, &m); err != nil {
		return nil, err
	}
	obs, _ := m["outbounds"].([]any)
	for _, o := range obs {
		ob, _ := o.(map[string]any)
		if ob["tag"] == group && ob["type"] == "selector" {
			ob["default"] = member
			return json.MarshalIndent(m, "", "  ")
		}
	}
	return nil, fmt.Errorf("no selector %q", group)
}

// writeFile replaces path atomically with mode 0600.
func writeFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// checkOnly is the platform of the app's config checker, a core that is
// never started. With a platform, sing-box leaves the network to it instead
// of watching it itself (Android forbids apps the netlink socket that takes);
// nothing here is called while only checking.
type checkOnly struct{}

func (checkOnly) OpenTun(string) (int32, error) {
	return -1, errors.New("the config checker opens no tunnel")
}
func (checkOnly) ProtectsSockets() bool                                { return false }
func (checkOnly) Protect(int32) error                                  { return nil }
func (checkOnly) StartDefaultInterfaceMonitor(InterfaceListener) error { return nil }
func (checkOnly) CloseDefaultInterfaceMonitor(InterfaceListener) error { return nil }
func (checkOnly) IncludeAllNetworks() bool                             { return false }
func (checkOnly) WiFiJSON() string                                     { return "" }
func (checkOnly) FindsConnectionOwners() bool                          { return false }
func (checkOnly) ConnectionOwnerJSON(int32, string, int32, string, int32) (string, error) {
	return "", errors.New("the config checker finds no connection owners")
}
