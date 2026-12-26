package helper

import (
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/core/remote"
	"github.com/chenhg5/linker/internal/lanforward"
)

type fakeSwitch struct{ on map[string]bool }

func (f *fakeSwitch) Get(k string) (bool, error) {
	v, ok := f.on[k]
	if !ok {
		return false, errors.New("no switch " + k)
	}
	return v, nil
}
func (f *fakeSwitch) Set(k string, v bool) error { f.on[k] = v; return nil }

// The desktop gateway: forwarding goes on only when asked and the config
// has a TUN, and back off on a start without it, on Stop and when a
// Helper starts after one that did not stop cleanly.
func TestHelperForwarding(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("Unix helper")
	}
	sw := &fakeSwitch{on: map[string]bool{"ipv4": false}}
	old := forwardingSystem
	forwardingSystem = sw
	defer func() { forwardingSystem = old }()

	sock, fc := serve(t, os.Getuid())
	c := remote.Dial(sock)
	tun := []byte(`{"inbounds": [{"type": "tun", "tag": "tun-in"}, {"type": "direct", "tag": "lan-dns-0", "listen": "192.168.1.20", "listen_port": 53}]}`)
	fw, err := c.StartForwarding(tun, true)
	if err != nil || fw != core.ForwardingOn || !sw.on["ipv4"] {
		t.Fatalf("start with forwarding: %q %v %v", fw, err, sw.on)
	}
	// A reload that does not ask for it puts it back.
	if fw, err := c.StartForwarding(tun, false); err != nil || fw != "" || sw.on["ipv4"] {
		t.Fatalf("reload without: %q %v %v", fw, err, sw.on)
	}
	// No TUN: nothing to forward to.
	if fw, err := c.StartForwarding([]byte(`{}`), true); err != nil || !strings.Contains(fw, "no TUN") || sw.on["ipv4"] {
		t.Fatalf("no TUN: %q %v %v", fw, err, sw.on)
	}
	if _, err := c.StartForwarding(tun, true); err != nil || !sw.on["ipv4"] {
		t.Fatal("on again")
	}
	if err := c.Stop(); err != nil || sw.on["ipv4"] || fc.Running() {
		t.Fatalf("stop: %v %v", err, sw.on)
	}
	// An old client's Start (no lan_forwarding) also leaves it off.
	if err := c.Start(tun); err != nil || sw.on["ipv4"] {
		t.Fatalf("plain start: %v %v", err, sw.on)
	}
}

func TestHelperRestoresForwardingAtStart(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("Unix helper")
	}
	sw := &fakeSwitch{on: map[string]bool{"ipv4": false}}
	old := forwardingSystem
	forwardingSystem = sw
	defer func() { forwardingSystem = old }()
	dir := t.TempDir()
	if err := lanforward.Enable(dir, sw, []string{"ipv4"}); err != nil {
		t.Fatal(err)
	}
	// What Serve does first: a helper that crashed left forwarding on.
	if err := restoreForwarding(dir); err != nil || sw.on["ipv4"] {
		t.Fatalf("recovery: %v %v", err, sw.on)
	}
}

// Direct inbounds (DNS) listen only on loopback or a private address.
func TestSanitizeDirectListen(t *testing.T) {
	home, dir := t.TempDir(), t.TempDir()
	for listen, ok := range map[string]bool{"127.0.0.1": true, "192.168.1.20": true, "10.0.0.2": true, "0.0.0.0": false, "::": false, "8.8.8.8": false, "": false} {
		_, err := Sanitize([]byte(`{"inbounds": [{"type": "direct", "tag": "d", "listen": "`+listen+`", "listen_port": 53}]}`), home, dir)
		if (err == nil) != ok {
			t.Errorf("listen %q: %v", listen, err)
		}
	}
}
