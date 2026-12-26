package compile

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/profile"
)

// The error Windows gave in #372, as the core reports it.
func TestTUNIPv6Refused(t *testing.T) {
	err := errors.New("reload: sing-box start: start inbound: start inbound/tun[tun-in]: configure tun interface: set ipv6 address: Element not found.")
	if !TUNIPv6Refused(err) {
		t.Fatal("not recognised")
	}
	for _, other := range []error{nil, errors.New("configure tun interface: set ipv4 address: Element not found."), errors.New("listen tcp 127.0.0.1:1180: bind: address already in use")} {
		if TUNIPv6Refused(other) {
			t.Fatalf("%v taken for a refused IPv6 address", other)
		}
	}
}

// Taking the IPv6 address out of a built config gives what TUNIPv4Only
// builds, for each kind of TUN and with fake IPs; a config without one
// is left as it is.
func TestWithoutTUNIPv6MatchesTUNIPv4Only(t *testing.T) {
	for _, c := range []struct{ name, y string }{
		{"enhanced mode (fake IPs on)", "tun: true\n"},
		{"enhanced mode, fake IPs off", "tun: true\nfake_ip: false\n"},
		{"enhanced mode, IPv6 off", "tun: true\nipv6: false\n"},
		{"router gateway", "gateway: {enabled: true, interfaces: [br-lan]}\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			p, err := profile.Parse([]byte(base + c.y + "rules:\n  - MATCH,Proxy\n"))
			if err != nil {
				t.Fatal(err)
			}
			r, err := p.Resolve(nil)
			if err != nil {
				t.Fatal(err)
			}
			build := func(v4 bool) []byte {
				res, err := SingBox(r, Options{TUNIPv4Only: v4, TUNDNS: "127.0.0.1:53"})
				if err != nil {
					t.Fatal(err)
				}
				return res.JSON()
			}
			full := build(false)
			if c.name == "enhanced mode (fake IPs on)" && !strings.Contains(string(full), `"inet6_range"`) {
				t.Fatal("the full build has no IPv6 fake IP range to take out")
			}
			got, ok, err := WithoutTUNIPv6(full)
			if err != nil || !ok {
				t.Fatalf("WithoutTUNIPv6: %v %v", ok, err)
			}
			var a, b any
			if err := json.Unmarshal(got, &a); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(build(true), &b); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(a, b) {
				t.Fatalf("stripped:\n%s\nTUNIPv4Only:\n%s", got, build(true))
			}
			// Again: nothing left to take out.
			if _, ok, _ := WithoutTUNIPv6(got); ok {
				t.Fatal("a config without a TUN IPv6 address changed")
			}
		})
	}
	p, _ := profile.Parse([]byte(base + "rules:\n  - MATCH,Proxy\n"))
	r, _ := p.Resolve(nil)
	res, _ := SingBox(r, Options{})
	if _, ok, err := WithoutTUNIPv6(res.JSON()); ok || err != nil {
		t.Fatalf("normal mode: %v %v", ok, err)
	}
}
