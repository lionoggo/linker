package profile

import (
	"fmt"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// Settings of this computer an imported config can also set. A whole-config
// import (Clash, Surge, migration) keeps the current values unless the
// person asks for the config's, one key at a time.
const (
	LocalMode      = "mode"
	LocalTestURL   = "test_url"
	LocalDNSDirect = "dns.direct"
	LocalDNSHosts  = "dns.hosts"
	LocalDNSPolicy = "dns.policy"
	// LocalFakeIPFilter is fake_ip_filter (Clash's dns.fake-ip-filter).
	LocalFakeIPFilter = "fake_ip_filter"
)

// LocalKeys lists the settings ImportLocal can take from an imported config.
var LocalKeys = []string{LocalMode, LocalTestURL, LocalDNSDirect, LocalDNSHosts, LocalDNSPolicy, LocalFakeIPFilter}

// LocalSetting is a setting of this computer that an imported config sets
// to something else. For dns.hosts and dns.policy the values are entry
// counts; URLs are shown without user info or query.
type LocalSetting struct {
	Key        string `json:"key"`
	Current    string `json:"current"`
	Imported   string `json:"imported"`
	Overridden bool   `json:"overridden"`
}

// CheckLocalKeys rejects override keys ImportLocal does not know.
func CheckLocalKeys(keys []string) error {
	for _, k := range keys {
		if !slices.Contains(LocalKeys, k) {
			return fmt.Errorf("unknown setting %q (use %s)", k, strings.Join(LocalKeys, ", "))
		}
	}
	return nil
}

// ImportLocal returns imported with every setting of this computer taken
// from current: mode, global, listen, allow LAN, enhanced mode, test URL,
// browser listen, DNS, nicknames, network policies, the current
// subscription (lines_from) and the Android per-app VPN. Lines, groups, rules, rule sets and chains come from imported;
// subscriptions are the caller's.
//
// imported holds only what the config sets: an empty Mode or TestURL and
// empty DNS lists mean "not set". Settings it sets differently from current
// are listed; those named in override take the imported value.
func ImportLocal(current, imported *Profile, override []string) (*Profile, []LocalSetting) {
	p := imported.Clone()
	p.Mode, p.Global = current.Mode, current.Global
	p.Listen, p.AllowLAN, p.BrowserListen = current.Listen, current.AllowLAN, current.BrowserListen
	p.SOCKSListen, p.HTTPListen = current.SOCKSListen, current.HTTPListen
	p.IPv6, p.IPv6AllowULA, p.TUNStack, p.TUNMTU, p.TUNStrictRoute = current.IPv6, current.IPv6AllowULA, current.TUNStack, current.TUNMTU, current.TUNStrictRoute
	p.TUN, p.TUNPreserveTailscale, p.FakeIP = current.TUN, current.TUNPreserveTailscale, current.FakeIP
	p.FakeIPFilter = slices.Clone(current.FakeIPFilter)
	p.TestURL = current.TestURL
	p.Nicknames, p.NetworkPolicies = current.Nicknames, current.NetworkPolicies
	p.LinesFrom, p.LinesOff = current.LinesFrom, slices.Clone(current.LinesOff)
	cur := current.Clone()
	p.DNS, p.Android = cur.DNS, cur.Android
	// The person's overrides are applied to whatever routing comes in, and
	// keys a newer Linker wrote are not lost.
	p.Overrides, p.Extra = cur.Overrides, cur.Extra

	var out []LocalSetting
	add := func(key, cur, imp string, take func()) {
		s := LocalSetting{Key: key, Current: cur, Imported: imp, Overridden: slices.Contains(override, key)}
		if s.Overridden {
			take()
		}
		out = append(out, s)
	}
	if m := imported.Mode; m != "" && m != current.Mode {
		add(LocalMode, current.Mode, m, func() { p.Mode = m })
	}
	if u := imported.TestURL; u != "" && u != effectiveTestURL(current) {
		add(LocalTestURL, shownURL(effectiveTestURL(current)), shownURL(u), func() { p.TestURL = u })
	}
	if d := imported.DNS.Direct; len(d) > 0 && !slices.Equal(d, current.DNS.Direct) {
		add(LocalDNSDirect, shownServers(current.DNS.Direct), shownServers(d), func() { p.DNS.Direct = slices.Clone(d) })
	}
	// Compare hosts and policies normalized, as the profile stores them.
	norm := imported.Clone().DNS
	if h := norm.Hosts; len(imported.DNS.Hosts) > 0 && !reflect.DeepEqual(h, current.DNS.Hosts) {
		add(LocalDNSHosts, strconv.Itoa(len(current.DNS.Hosts)), strconv.Itoa(len(h)), func() { p.DNS.Hosts = h })
	}
	if pol := norm.Policy; len(imported.DNS.Policy) > 0 &&
		(!reflect.DeepEqual(pol, current.DNS.Policy) || !reflect.DeepEqual(norm.Servers, current.DNS.Servers)) {
		add(LocalDNSPolicy, strconv.Itoa(len(current.DNS.Policy)), strconv.Itoa(len(pol)), func() {
			p.DNS.Policy, p.DNS.Servers = pol, norm.Servers
		})
	}
	if f := imported.FakeIPFilter; len(f) > 0 && !slices.Equal(f, current.FakeIPFilter) {
		add(LocalFakeIPFilter, strconv.Itoa(len(current.FakeIPFilter)), strconv.Itoa(len(f)), func() { p.FakeIPFilter = slices.Clone(f) })
	}
	return p, out
}

func effectiveTestURL(p *Profile) string {
	if p.TestURL == "" {
		return DefaultTestURL
	}
	return p.TestURL
}

// shownURL drops user info, query and fragment: a URL from someone else's
// config may carry a token there.
func shownURL(s string) string {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return s
	}
	u.User, u.RawQuery, u.Fragment, u.ForceQuery = nil, "", "", false
	return u.String()
}

func shownServers(v []string) string {
	out := make([]string, len(v))
	for i, s := range v {
		out[i] = shownURL(s)
	}
	return strings.Join(out, ", ")
}
