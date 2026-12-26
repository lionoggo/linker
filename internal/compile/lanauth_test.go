package compile

import (
	"net/netip"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/profile"
)

func lanInbounds(t *testing.T, y string, addrs ...string) (map[string]map[string]any, []string) {
	t.Helper()
	p, err := profile.Parse([]byte(y))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	var opt Options
	for _, a := range addrs {
		opt.LANAddrs = append(opt.LANAddrs, netip.MustParseAddr(a))
	}
	res, err := SingBox(r, opt)
	if err != nil {
		t.Fatal(err)
	}
	m := build(t, y, opt)
	out := map[string]map[string]any{}
	for _, in := range m["inbounds"].([]any) {
		in := in.(map[string]any)
		out[in["tag"].(string)] = in
	}
	return out, res.Warnings
}

// The LAN password: loopback without users, each LAN address with them;
// the extra ports likewise; nothing on the network without the password.
func TestLANPasswordCompile(t *testing.T) {
	y := base + "listen: 127.0.0.1:7890\nsocks_listen: 127.0.0.1:7892\nallow_lan: true\nlan_auth: {username: phone, password: \"p:w\"}\n"
	in, _ := lanInbounds(t, y, "192.168.1.22", "10.0.0.22")
	for _, tag := range []string{"mixed-in", "socks-in"} {
		if in[tag]["listen"] != "127.0.0.1" || in[tag]["users"] != nil {
			t.Errorf("%s: %v", tag, in[tag])
		}
	}
	for tag, ip := range map[string]string{"mixed-in-lan-0": "192.168.1.22", "mixed-in-lan-1": "10.0.0.22", "socks-in-lan-0": "192.168.1.22", "socks-in-lan-1": "10.0.0.22"} {
		l := in[tag]
		users, _ := l["users"].([]any)
		if l["listen"] != ip || len(users) != 1 || users[0].(map[string]any)["password"] != "p:w" {
			t.Errorf("%s: %v", tag, l)
		}
	}
	if in["mixed-in-lan-0"]["listen_port"] != in["mixed-in"]["listen_port"] || in["socks-in-lan-1"]["listen_port"] != in["socks-in"]["listen_port"] {
		t.Error("the LAN inbounds are not on the same ports")
	}
	// No LAN address (none found, or a phone): loopback only.
	in, _ = lanInbounds(t, y)
	if len(in) != 2 || in["mixed-in"]["listen"] != "127.0.0.1" {
		t.Errorf("no LAN address: %v", in)
	}
	// The password missing: loopback only, and a warning.
	in, warns := lanInbounds(t, base+"allow_lan: true\nlan_auth: {username: phone}\n", "192.168.1.22")
	if len(in) != 1 || in["mixed-in"]["listen"] != "127.0.0.1" || !strings.Contains(strings.Join(warns, "\n"), "password for devices on your network is missing") {
		t.Errorf("missing password: %v %v", in, warns)
	}
	// allow_lan off: lan_auth does nothing; the profile's own listen host.
	in, _ = lanInbounds(t, base+"listen: 127.0.0.1:7890\nlan_auth: {username: phone, password: x}\n", "192.168.1.22")
	if len(in) != 1 || in["mixed-in"]["listen"] != "127.0.0.1" {
		t.Errorf("allow_lan off: %v", in)
	}
	// Without lan_auth: the one wildcard socket, as before.
	in, _ = lanInbounds(t, base+"allow_lan: true\n", "192.168.1.22")
	if len(in) != 1 || in["mixed-in"]["listen"] != "::" {
		t.Errorf("no password: %v", in)
	}
}
