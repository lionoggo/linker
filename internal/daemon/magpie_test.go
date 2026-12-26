package daemon

import (
	"net"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/portowner"
	"github.com/chenhg5/linker/internal/profile"
)

func TestMagpieOnPort(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	// This test program is not Magpie, whatever port it listens on. (Where
	// the OS does not say who listens, the port alone would count.)
	_, port, _ := profile.ListenerPort(addr)
	if owner, ok := portowner.Listening(port); ok && owner.Name() != "" && magpieOnPort(addr) {
		t.Fatal("another program's port taken for Magpie")
	}
	ln.Close()
	if magpieOnPort(addr) {
		t.Fatal("nothing listens, yet Magpie was found")
	}
	for name, want := range map[string]bool{"Magpie": true, "magpie": true, "magpie-gateway": true, "node": false, "": false} {
		if isMagpie(name) != want {
			t.Errorf("isMagpie(%q) = %v", name, !want)
		}
	}
}

func TestMagpieLooksRarely(t *testing.T) {
	n := 0
	w := magpieWatch{look: func() bool { n++; return true }}
	now := time.Now()
	for _, d := range []time.Duration{0, time.Second, magpieFresh - 1, magpieFresh} {
		if !w.running(now.Add(d)) {
			t.Fatal("not found")
		}
	}
	if n != 2 {
		t.Fatalf("looked %d times, want 2", n)
	}
}

func TestMagpiePort(t *testing.T) {
	s := newGroupService(t)
	on := false
	s.magpies.look = func() bool { return on }
	again := func() *api.Magpie { s.magpies.at = time.Time{}; return s.Apps().Magpie }

	if m := again(); m != nil {
		t.Fatalf("offered without Magpie: %+v", m)
	}
	on = true
	m := again()
	if m == nil || !m.Running || m.Listener != nil || m.Proxy != "" || m.FreeListen == "" {
		t.Fatalf("Magpie runs: %+v", m)
	}
	// A port another listener has is not offered, though nothing holds it
	// while Linker is off.
	free := m.FreeListen
	if _, err := s.SetListener(api.ListenerSet{Listener: profile.Listener{Name: "other", Listen: free}}); err != nil {
		t.Fatal(err)
	}
	if m = again(); m.FreeListen == free || m.FreeListen == "" {
		t.Fatalf("offered %q, taken by another listener", m.FreeListen)
	}
	if _, err := s.SetListener(api.ListenerSet{Listener: profile.Listener{Name: magpieListener, Listen: m.FreeListen, Policy: "DIRECT",
		Users: []profile.ListenerUser{{Username: "u", Password: "hidden"}}}}); err != nil {
		t.Fatal(err)
	}
	want := "http://" + m.FreeListen
	// It stays listed while Magpie is closed, so it can be removed.
	on = false
	m = again()
	if m == nil || m.Running || m.Listener == nil || m.Listener.Policy != "DIRECT" || m.Proxy != want || m.FreeListen != "" {
		t.Fatalf("with its port: %+v", m)
	}
	if m.Listener.Users[0].Password != secretPlaceholder || s.prof.Listeners[1].Users[0].Password != "hidden" {
		t.Fatal("the listener's password is shown, or was overwritten")
	}
	if _, err := s.RemoveListener(api.ListenerRemove{Name: magpieListener}); err != nil {
		t.Fatal(err)
	}
	if m = again(); m != nil {
		t.Fatalf("after removing: %+v", m)
	}
}

func TestProxyURL(t *testing.T) {
	for _, c := range []struct{ typ, listen, want string }{
		{"mixed", "127.0.0.1:7930", "http://127.0.0.1:7930"},
		{"http", "0.0.0.0:7930", "http://127.0.0.1:7930"},
		{"socks", ":7930", "socks5://127.0.0.1:7930"},
		{"mixed", "[::1]:7930", "http://[::1]:7930"},
	} {
		if got := proxyURL(profile.Listener{Type: c.typ, Listen: c.listen}); got != c.want {
			t.Errorf("%s %s: %s, want %s", c.typ, c.listen, got, c.want)
		}
	}
}
