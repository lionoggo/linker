package singbox

import (
	"context"
	"net"
	"net/netip"
	"testing"

	box "github.com/sagernet/sing-box"
	"github.com/sagernet/sing-box/adapter"
	M "github.com/sagernet/sing/common/metadata"
)

func TestPinnedRouterDeviceMatchReadsFreshIdentityAndFailsClosed(t *testing.T) {
	c := New()
	ctx, cancel := context.WithCancel(c.baseContext())
	defer cancel()
	opts, err := parse(ctx, []byte(`{"outbounds":[{"type":"direct","tag":"DIRECT"}],"route":{"rules":[{"source_mac_address":"02:00:00:00:00:01","action":"route","outbound":"DIRECT"}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	b, err := box.New(box.Options{Context: ctx, Options: opts})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	rules := b.Router().Rules()
	if len(rules) != len(opts.Route.Rules) {
		t.Fatal("pinned Router rule layout changed")
	}
	name, action := rules[0].String(), rules[0].Action()
	ip := netip.MustParseAddr("198.51.100.10")
	table := map[netip.Addr]string{ip: "02:00:00:00:00:01"}
	bindDeviceIdentity(rules, func(ip netip.Addr) (string, bool) { m, ok := table[ip]; return m, ok })
	if _, ok := b.Router().Rules()[0].(*deviceRule); !ok {
		t.Fatal("Router.Rules stopped exposing the backing rule slice")
	}
	if rules[0].String() != name || rules[0].Action() != action {
		t.Fatal("wrapping changed lifecycle/action metadata")
	}
	if err := b.Start(); err != nil {
		t.Fatal("MAC rules must start even on Windows with the native resolver stub", err)
	}
	md := adapter.InboundContext{Source: M.Socksaddr{Addr: ip}}
	if !rules[0].Match(&md) {
		t.Fatal("known MAC did not match")
	}
	table[ip] = "02:00:00:00:00:02"
	md.SourceHostname = "former-device"
	if rules[0].Match(&md) || md.SourceHostname != "" {
		t.Fatal("reused IP retained the former device's rule or DHCP name")
	}
	delete(table, ip)
	md.SourceMACAddress, _ = net.ParseMAC("02:00:00:00:00:01") // stale resolver / inferred EUI64
	md.SourceHostname = "former-device"
	if rules[0].Match(&md) || len(md.SourceMACAddress) != 0 || md.SourceHostname != "" {
		t.Fatal("unknown neighbor retained a stale or inferred identity")
	}
	md.Source.Addr = netip.MustParseAddr("2001:db8::10")
	table[md.Source.Addr] = "02:00:00:00:00:01"
	if !rules[0].Match(&md) {
		t.Fatal("same MAC at IPv6 address did not match")
	}
}
