package profile

import (
	"fmt"
	"maps"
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
	// LocalDNSProxyServer is dns.proxy_server (mihomo's
	// dns.proxy-server-nameserver): it resolves only lines' server names.
	LocalDNSProxyServer = "dns.proxy_server"
	// LocalFakeIPFilter is fake_ip_filter (Clash's dns.fake-ip-filter).
	LocalFakeIPFilter = "fake_ip_filter"
	// LocalListeners are the listeners (Clash Meta's listeners).
	LocalListeners = "listeners"
)

// LocalKeys lists the settings ImportLocal can take from an imported config.
var LocalKeys = []string{LocalMode, LocalTestURL, LocalDNSDirect, LocalDNSHosts, LocalDNSPolicy, LocalDNSProxyServer, LocalFakeIPFilter, LocalListeners}

// LocalSetting is a setting of this computer that an imported config sets
// to something else. For dns.hosts and dns.policy the values are entry
// counts, for listeners their names; URLs are shown without user info or
// query.
type LocalSetting struct {
	Key        string `json:"key"`
	Current    string `json:"current"`
	Imported   string `json:"imported"`
	Overridden bool   `json:"overridden"`
	// Notes say what the import changed to keep the setting working (for
	// listeners: sub-rule tables carried over, bindings or rules dropped).
	Notes []string `json:"notes,omitempty"`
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
// from current: mode, global, listen, allow LAN and its password, enhanced mode, test URL,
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
	if a := current.LANAuth; a != nil {
		p.LANAuth = &ListenerUser{Username: a.Username, Password: a.Password}
	} else {
		p.LANAuth = nil
	}
	p.SOCKSListen, p.HTTPListen = current.SOCKSListen, current.HTTPListen
	p.IPv6, p.IPv6AllowULA, p.TUNStack, p.TUNMTU, p.TUNStrictRoute = current.IPv6, current.IPv6AllowULA, current.TUNStack, current.TUNMTU, current.TUNStrictRoute
	p.TUN, p.TUNPreserveTailscale, p.FakeIP = current.TUN, current.TUNPreserveTailscale, current.FakeIP
	p.FakeIPFilter = slices.Clone(current.FakeIPFilter)
	p.TestURL = current.TestURL
	p.Nicknames, p.NetworkPolicies = current.Nicknames, current.NetworkPolicies
	p.DeviceNames = maps.Clone(current.DeviceNames)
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
	if d := imported.DNS.ProxyServer; len(d) > 0 && !slices.Equal(d, current.DNS.ProxyServer) {
		add(LocalDNSProxyServer, shownServers(current.DNS.ProxyServer), shownServers(d), func() { p.DNS.ProxyServer = slices.Clone(d) })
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
	// Listeners: this computer's, unless the config's are asked for. Either
	// way the routing they name must exist; notes say what was changed.
	p.Listeners = cur.Listeners
	var notes []string
	if len(imported.Listeners) > 0 && !sameListeners(imported.Listeners, current.Listeners) {
		add(LocalListeners, listenerNames(current.Listeners), listenerNames(imported.Listeners), func() {
			p.Listeners = nil
			taken := p.builtinPorts()
			for _, l := range imported.Clone().Listeners {
				_, port, _ := ListenerPort(l.Listen)
				if other, ok := taken[port]; ok {
					notes = append(notes, fmt.Sprintf("listener %s left out: port %d is this computer's %s", l.Name, port, other))
					continue
				}
				taken[port] = "listener " + l.Name
				p.Listeners = append(p.Listeners, l)
			}
		})
	}
	notes = append(notes, fitListeners(p, current)...)
	if len(notes) > 0 {
		if i := slices.IndexFunc(out, func(s LocalSetting) bool { return s.Key == LocalListeners }); i >= 0 {
			out[i].Notes = notes
		} else {
			out = append(out, LocalSetting{Key: LocalListeners, Current: listenerNames(current.Listeners), Imported: listenerNames(imported.Listeners), Notes: notes})
		}
	}
	return p, out
}

// sameListeners compares listeners by everything but passwords.
func sameListeners(a, b []Listener) bool {
	return slices.EqualFunc(a, b, func(x, y Listener) bool {
		return x.Name == y.Name && x.Type == y.Type && x.Listen == y.Listen && x.Rules == y.Rules && x.Policy == y.Policy &&
			slices.EqualFunc(x.Users, y.Users, func(u, v ListenerUser) bool { return u.Username == v.Username })
	})
}

// listenerNames lists listeners as name (port), "-" for none.
func listenerNames(ls []Listener) string {
	if len(ls) == 0 {
		return "-"
	}
	var out []string
	for _, l := range ls {
		out = append(out, l.Name+" ("+l.Listen+")")
	}
	return strings.Join(out, ", ")
}

// fitListeners makes p's listeners and its routing agree after an import:
// a sub-rule table a kept listener uses comes from current when the
// imported routing lacks it (with the tables its SUB-RULE rules enter); a
// policy that was one of current's proxies or groups and is gone falls
// back to the main rules; IN-NAME rules for a listener p does not have are
// dropped. It returns what it did.
func fitListeners(p, current *Profile) []string {
	var notes []string
	var copyTable func(name string)
	copyTable = func(name string) {
		if _, ok := p.SubRules[name]; ok {
			return
		}
		lines, ok := current.SubRules[name]
		if !ok {
			return
		}
		if p.SubRules == nil {
			p.SubRules = map[string][]string{}
		}
		p.SubRules[name] = slices.Clone(lines)
		notes = append(notes, fmt.Sprintf("sub-rule table %s kept from this computer", name))
		for _, line := range lines {
			if r, err := ParseRule(line); err == nil && r.Type == RuleSubRule {
				copyTable(r.Sub)
			}
		}
	}
	before := map[string]bool{}
	for _, e := range current.Proxies {
		if n, err := e.Resolve(); err == nil {
			before[n.Name] = true
		}
	}
	for _, g := range current.Groups {
		before[g.Name] = true
	}
	now := map[string]bool{PolicyDirect: true, PolicyReject: true}
	for _, e := range p.Proxies {
		if n, err := e.Resolve(); err == nil {
			now[n.Name] = true
		}
	}
	for _, g := range p.Groups {
		now[g.Name] = true
	}
	names := map[string]bool{}
	for i := range p.Listeners {
		l := &p.Listeners[i]
		names[l.Name] = true
		switch {
		case l.Rules != "":
			copyTable(l.Rules)
			if _, ok := p.SubRules[l.Rules]; !ok {
				notes = append(notes, fmt.Sprintf("listener %s: sub-rule table %s is gone; it uses the main rules", l.Name, l.Rules))
				l.Rules = ""
			}
		case l.Policy != "" && before[l.Policy] && !now[l.Policy]:
			notes = append(notes, fmt.Sprintf("listener %s: %s is not in the imported config; it uses the main rules", l.Name, l.Policy))
			l.Policy = ""
		}
	}
	keep := func(where string, lines []string) []string {
		out := lines[:0:0]
		for _, line := range lines {
			missing := ""
			if r, err := ParseRule(line); err == nil {
				r.Walk(func(c Rule) {
					if c.Type == RuleInboundName && !names[c.Value] {
						missing = c.Value
					}
				})
			}
			if missing != "" {
				notes = append(notes, fmt.Sprintf("%s rule %s dropped: no listener %s", where, line, missing))
				continue
			}
			out = append(out, line)
		}
		return out
	}
	p.Rules = keep("main", p.Rules)
	for _, name := range slices.Sorted(maps.Keys(p.SubRules)) {
		p.SubRules[name] = keep("sub-rule table "+name, p.SubRules[name])
	}
	return notes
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
