package daemon

import (
	"encoding/json"
	"net/netip"
	"slices"
	"testing"

	"github.com/chenhg5/linker/internal/api"
)

func TestOnLinkPrefixes(t *testing.T) {
	var in []netip.Prefix
	for _, s := range []string{
		"192.168.1.5/24",       // private: every network may use it already
		"203.0.113.7/24",       // a public IPv4 subnet
		"2001:db8:1::5/64",     // an IPv6 /64...
		"2001:db8:1::abcd/64",  // ...and a temporary address in it
		"fe80::1/64",           // link-local
		"fd7a:115c:a1e0::1/48", // ULA (a tailnet)
		"198.51.0.9/8",         // too wide to be one network
		"2001:db8::1/16",       // too wide
		"::ffff:203.0.113.8/120",
	} {
		in = append(in, netip.MustParsePrefix(s))
	}
	got := onLinkPrefixes(in)
	want := []netip.Prefix{netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("2001:db8:1::/64")}
	if !slices.Equal(got, want) {
		t.Fatalf("onLinkPrefixes = %v, want %v", got, want)
	}
}

// lanRule is the first route rule of s's config when it is the refusal
// of sources outside the local networks.
func lanRule(t *testing.T, s *Service) (inbounds, cidrs []string) {
	t.Helper()
	s.mu.Lock()
	_, _, cfg, err := s.build(s.prof)
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		Route struct {
			Rules []struct {
				Type, Action string
				Rules        []struct {
					Inbound      []string `json:"inbound"`
					SourceIPCIDR []string `json:"source_ip_cidr"`
					Invert       bool     `json:"invert"`
				} `json:"rules"`
			} `json:"rules"`
		} `json:"route"`
	}
	if err := json.Unmarshal(cfg, &c); err != nil {
		t.Fatal(err)
	}
	if len(c.Route.Rules) == 0 {
		return nil, nil
	}
	r := c.Route.Rules[0]
	if r.Type != "logical" || r.Action != "reject" || len(r.Rules) != 2 || !r.Rules[1].Invert {
		return nil, nil
	}
	return r.Rules[0].Inbound, r.Rules[1].SourceIPCIDR
}

// allow_lan without a password: the proxy ports take local networks
// only, this computer's own public prefixes among them; a change of
// those prefixes (another network) calls for a reload.
func TestLANSourcesFollowTheNetwork(t *testing.T) {
	s, _ := lanService(t)
	prefixes := []netip.Prefix{netip.MustParsePrefix("2001:db8:1::/64")}
	s.listPrefixes = func() []netip.Prefix { return prefixes }
	if ins, _ := lanRule(t, s); ins != nil {
		t.Fatalf("allow_lan off: a source rule for %v", ins)
	}
	on, socks := true, "127.0.0.1:17892"
	if _, err := s.PatchSettings(api.SettingsPatch{AllowLAN: &on, SOCKSListen: &socks}); err != nil {
		t.Fatal(err)
	}
	ins, cidrs := lanRule(t, s)
	if !slices.Equal(ins, []string{"mixed-in", "socks-in"}) {
		t.Errorf("inbounds %v, want the mixed and SOCKS ports", ins)
	}
	for _, want := range []string{"127.0.0.0/8", "192.168.0.0/16", "100.64.0.0/10", "fc00::/7", "fe80::/10", "2001:db8:1::/64"} {
		if !slices.Contains(cidrs, want) {
			t.Errorf("%s is not among the allowed sources %v", want, cidrs)
		}
	}
	s.mu.Lock()
	if s.lanSourcesChanged() {
		t.Error("changed without a change")
	}
	prefixes = []netip.Prefix{netip.MustParsePrefix("2001:db8:2::/64")}
	if !s.lanSourcesChanged() {
		t.Error("a new prefix did not call for a reload")
	}
	s.mu.Unlock()

	setLANAuth(t, s, "phone", lanPass)
	if ins, _ := lanRule(t, s); ins != nil {
		t.Errorf("with a LAN password: a source rule for %v", ins)
	}
	s.mu.Lock()
	if s.lanSourcesChanged() {
		t.Error("with a LAN password, a prefix change called for a reload")
	}
	s.mu.Unlock()
}
