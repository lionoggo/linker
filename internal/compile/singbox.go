// Package compile turns a resolved Linker profile into proxy-core
// configuration. Only sing-box is implemented; the output is plain JSON so
// it can be inspected (`linker profile compile`) and tested without a core.
package compile

import (
	"regexp"
	"slices"
	"time"

	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"github.com/chenhg5/linker/internal/netinfo"
	"github.com/chenhg5/linker/internal/node"
	"github.com/chenhg5/linker/internal/profile"
)

// LocalRuleSet is a rule set file on disk.
type LocalRuleSet struct {
	Path   string
	Format string // binary or source
}

// emptyRuleSet matches nothing; it stands in for a "list" rule set Linker
// has not downloaded yet.
var emptyRuleSet = []obj{{"domain": []string{"linker.invalid"}}}

// Tags of built-in sing-box objects.
const (
	TagMixedIn   = "mixed-in"
	TagBrowserIn = "browser-in"
	TagSOCKSIn   = "socks-in"
	TagHTTPIn    = "http-in"
	TagTUNIn     = "tun-in"
	TagDNSIn     = "dns-in"
	TagDNSFake   = "dns-fake"
	// FakeIPv4 and FakeIPv6 are the ranges fake IPs come from.
	FakeIPv4 = "198.18.0.0/15"
	FakeIPv6 = "fc00::/18"
	// TUNIPv4Address and TUNIPv6Address identify Linker's own tunnel.
	TUNIPv4Address = "172.19.0.1"
	TUNIPv6Address = "fdfe:dcba:9876::1"
	// fakeIPTTL is how long apps may keep a fake answer (seconds): short,
	// so stale ones are gone soon after enhanced mode stops.
	fakeIPTTL     = 30
	TagDNSRemote  = "dns-remote"
	TagDNSDirect  = "dns-direct"
	geoIPURL      = "https://raw.githubusercontent.com/SagerNet/sing-geoip/rule-set/geoip-%s.srs"
	geoSiteURL    = "https://raw.githubusercontent.com/SagerNet/sing-geosite/rule-set/geosite-%s.srs"
	ruleSetUpdate = "72h"
)

// TypeLoadBalance is Linker's own sing-box outbound type for load-balance
// groups, registered by the embedded core (internal/core/singbox). Stock
// sing-box has no such type.
const TypeLoadBalance = "linker-load-balance"

// TypeFallback is Linker's own sing-box outbound type for fallback groups:
// the first member that is up, in order, switching back when an earlier
// one recovers. Like TypeLoadBalance, only Linker's core knows it.
const TypeFallback = "linker-fallback"

// TypeSmart is Linker's smart outbound: the member that scores best on
// recent real connections and health checks.
const TypeSmart = "linker-smart"

// TypeTailscaleDNS queries an external Tailscale client's Quad100 resolver
// through a verified interface. Only Linker's embedded core implements it.
const TypeTailscaleDNS = "linker-tailscale-dns"

const TypeTailscaleDirect = "linker-tailscale-direct"

// Deferred DIRECT resolves only after the route matcher has chosen DIRECT.
const (
	TailscaleResolveDirect = "direct"
	TailscaleResolvePolicy = "policy"
)

// TagTailscaleDirect is the allocation base; user objects may require a suffix.
// Consumers must identify this outbound by its type rather than by this tag.
const TagTailscaleDirect = "tailscale-direct"

// urlTestIdleTimeout is sing-box's default idle_timeout for url-test groups.
const urlTestIdleTimeout = 30 * time.Minute

// Load-balance strategies, as the outbound takes them.
const (
	StrategyRoundRobin        = profile.StrategyRoundRobin
	StrategyConsistentHashing = profile.StrategyConsistentHashing
)

// Platforms Options.Platform takes. The empty string is a generic desktop.
const (
	PlatformDarwin  = "darwin"
	PlatformWindows = "windows"
	PlatformLinux   = "linux"
	// PlatformIOS compiles for the iOS Packet Tunnel: the system hands the
	// core a TUN interface (through the platform interface the extension
	// registers), there are no local proxy listeners, and there is no
	// process information.
	PlatformIOS = "ios"
	// PlatformAndroid compiles for Android's VpnService, which works the
	// same way: the app hands the core the TUN interface. Unlike iOS,
	// Android names the app behind a connection, so PROCESS-NAME rules
	// with a package name match (package_name), and the profile's
	// per-app VPN limits which apps enter the tunnel.
	PlatformAndroid = "android"
)

// Mobile reports whether platform is a phone platform: the core runs in
// a system VPN (TUN only), not in a desktop process with proxy ports.
func Mobile(platform string) bool { return platform == PlatformIOS || platform == PlatformAndroid }

// Options tune compilation with runtime state the profile does not hold.
type Options struct {
	// Platform is empty for a generic desktop. Pass an explicit platform
	// to select OS-specific capabilities.
	// On a phone every config is enhanced-mode, whatever the tun setting says.
	Platform string
	// Network is the same physical-network snapshot used by network policies.
	Network *netinfo.Snapshot
	// Selected maps select-group name to the member the user picked.
	Selected map[string]string
	// CacheFile is where sing-box keeps rule sets and its own cache. Empty disables it.
	CacheFile string
	// RuleSetFiles are Linker's downloaded copies of the profile's rule
	// sets, by rule set name; the core loads those from disk (and reloads a
	// file when it changes) instead of downloading the list itself.
	RuleSetFiles map[string]LocalRuleSet
	// TUNIPv4Only leaves the enhanced-mode interface without an IPv6
	// address, for systems where IPv6 is switched off.
	TUNIPv4Only bool
	// TUNDNS, in enhanced mode, adds a DNS listener at this address (e.g.
	// 127.0.0.1:53) answered by the core. macOS's resolver sends queries
	// out of the real network interface, never into the TUN interface, so
	// the Linker Helper points the system's DNS at this listener instead.
	TUNDNS string
	// LogLevel is trace, debug, info, warn or error (default warn).
	LogLevel string
	// Controller, if set, enables the core's stats API on this loopback
	// address with Secret, for traffic and connection views.
	Controller string
	Secret     string
	// NoLinkerGroups compiles load-balance and fallback groups as
	// url-test, for a core that does not know Linker's own outbounds (an
	// older Linker Helper).
	NoLinkerGroups bool
	// Tailnet is the runtime state of the profile's tailscale block.
	Tailnet TailnetOptions
}

// Result is the compiled config plus notes about approximations.
type Result struct {
	Config   map[string]any `json:"config"`
	Warnings []string       `json:"warnings,omitempty"`
	// RuleOrigin is, for each of the config's route rules, the index in
	// the resolved profile's rules of the rule it routes for, -1 for the
	// rules Linker adds itself (sniffing, DNS, lookups before a rule).
	// The daemon uses it to tell which rule (and layer) a connection the
	// core reports matched.
	RuleOrigin []int `json:"-"`
	// GeoSets are the GeoIP and GeoSite rule sets the config uses, whether
	// it loads Linker's local copy or the core downloads them itself, so
	// the daemon can keep copies of them.
	GeoSets []GeoSet `json:"-"`
}

// GeoSet is a GeoIP or GeoSite rule set: its tag (geoip-cn) and where the
// core would download it.
type GeoSet struct {
	Tag string
	URL string
}

// JSON returns the config as indented JSON.
func (r *Result) JSON() []byte {
	b, _ := json.MarshalIndent(r.Config, "", "  ")
	return b
}

type obj = map[string]any

// SingBox compiles r for sing-box 1.14.
func SingBox(r *profile.Resolved, opt Options) (*Result, error) {
	res := &Result{}
	if err := r.CheckNetwork(); err != nil {
		return nil, err
	}
	if Mobile(opt.Platform) {
		// Copies (Resolved embeds *Profile): callers keep using r.
		pc := *r.Profile
		pc.TUN = true
		cp := *r
		cp.Profile = &pc
		r = &cp
		// Linker's own DNS listener and the core's stats API are desktop
		// features; the extension counts traffic in process.
		opt.TUNDNS, opt.Controller, opt.Secret = "", "", ""
	}
	c := &compiler{r: r, opt: opt, res: res}
	return c.run()
}

type compiler struct {
	r   *profile.Resolved
	opt Options
	res *Result
	// ruleOrigin maps route rule indexes to the profile rule they
	// route for (Result.RuleOrigin).
	ruleOrigin map[int]int
	// ruleSets are the route rule sets that route and DNS rules use.
	ruleSets []any
	haveSet  map[string]bool
	warned   map[string]bool
	// tailnetDirectTag is allocated from the actual outbound/endpoint tags.
	// Empty means this configuration has no bound tailnet outbound.
	tailnetDirectTag                     string
	deferredDirectTag, deferredPolicyTag string
	protectedDNSOutbounds                map[string]bool
}

func (c *compiler) addRemoteSet(tag, u, format string) {
	if c.haveSet[tag] {
		return
	}
	if c.haveSet == nil {
		c.haveSet = map[string]bool{}
	}
	c.haveSet[tag] = true
	if format == "" {
		format = "binary"
	}
	c.ruleSets = append(c.ruleSets, obj{
		"type": "remote", "tag": tag, "format": format, "url": u,
		"download_detour": profile.PolicyDirect, "update_interval": ruleSetUpdate,
	})
}

// geoSite returns the tag of a SagerNet geosite rule set, adding it.
func (c *compiler) geoSite(category string) string {
	tag := "geosite-" + category
	c.addGeoSet(tag, fmt.Sprintf(geoSiteURL, category))
	return tag
}

// geoIP returns the tag of a SagerNet geoip rule set, adding it.
func (c *compiler) geoIP(country string) string {
	tag := "geoip-" + country
	c.addGeoSet(tag, fmt.Sprintf(geoIPURL, country))
	return tag
}

// addGeoSet adds a geo rule set: Linker's downloaded copy when there is one
// (the core reloads it in place when it changes), else the core downloads
// it. A copy is used for as long as it exists, whatever its last update.
func (c *compiler) addGeoSet(tag, u string) {
	if c.haveSet[tag] {
		return
	}
	c.res.GeoSets = append(c.res.GeoSets, GeoSet{Tag: tag, URL: u})
	f, ok := c.opt.RuleSetFiles[profile.GeoRuleSetName(tag)]
	if !ok || f.Path == "" {
		c.addRemoteSet(tag, u, "")
		return
	}
	if c.haveSet == nil {
		c.haveSet = map[string]bool{}
	}
	c.haveSet[tag] = true
	format := f.Format
	if format == "" {
		format = "binary"
	}
	c.ruleSets = append(c.ruleSets, obj{"type": "local", "tag": tag, "format": format, "path": f.Path})
}

// userRuleSet returns the tag of a profile rule set, adding it: Linker's
// downloaded copy when there is one, else the list itself (sing-box
// formats) or an empty stand-in (lists Linker has not fetched yet).
func (c *compiler) userRuleSet(name string) string {
	tag := "set-" + name
	if c.haveSet[tag] {
		return tag
	}
	for _, rs := range c.r.RuleSets {
		if rs.Name != name {
			continue
		}
		if c.haveSet == nil {
			c.haveSet = map[string]bool{}
		}
		if f, ok := c.opt.RuleSetFiles[rs.Name]; ok {
			c.haveSet[tag] = true
			c.ruleSets = append(c.ruleSets, obj{"type": "local", "tag": tag, "format": f.Format, "path": f.Path})
		} else if rs.Format == profile.RuleSetList {
			c.haveSet[tag] = true
			c.ruleSets = append(c.ruleSets, obj{"type": "inline", "tag": tag, "rules": emptyRuleSet})
		} else {
			c.addRemoteSet(tag, rs.URL, rs.Format)
		}
		break
	}
	return tag
}

// neverDomain is a domain no request has: a condition that is never true.
const neverDomain = "linker.invalid"

// warnOnce adds a warning the first time key comes up.
func (c *compiler) warnOnce(key, format string, a ...any) {
	if c.warned[key] {
		return
	}
	if c.warned == nil {
		c.warned = map[string]bool{}
	}
	c.warned[key] = true
	c.warn(format, a...)
}

func (c *compiler) warn(format string, a ...any) {
	c.res.Warnings = append(c.res.Warnings, fmt.Sprintf(format, a...))
}

func (c *compiler) run() (*Result, error) {
	r := c.r
	if r.IPv6AllowULA && c.ipv6Off() && !c.allowULA() {
		c.warn("ipv6_allow_ula has no effect: this system has no IPv6, so enhanced mode runs with IPv6 off")
	}
	c.protectedDNSOutbounds = r.DNSDetourPolicies()
	var outbounds, endpoints []any
	for _, n := range r.Nodes {
		nc, err := NodeConfig(n)
		if err != nil {
			return nil, err
		}
		for _, w := range nc.Warnings {
			c.warn("node %q: %s", n.Name, w)
		}
		if v := r.Chains[n.Name]; v != "" && !n.MissingCredentials {
			// (A node without credentials is a block outbound, which has
			// no detour: it goes nowhere, through nothing.)
			// Proxy chain: the node's own connection goes out via v. For a
			// node behind ShadowTLS that is the ShadowTLS layer, which dials
			// the server; for WireGuard, the endpoint.
			switch {
			case nc.Endpoint != nil:
				nc.Endpoint["detour"] = v
			default:
				nc.Outbounds[len(nc.Outbounds)-1]["detour"] = v
			}
		}
		for _, ob := range nc.Outbounds {
			outbounds = append(outbounds, ob)
		}
		if nc.Endpoint != nil {
			endpoints = append(endpoints, nc.Endpoint)
		}
	}
	tailnet, err := c.tailnetEndpoint()
	if err != nil {
		return nil, err
	}
	if tailnet != nil {
		endpoints = append(endpoints, tailnet)
		c.tailnetWarnings()
	}
	usesReject := c.protectedDNSOutbounds[profile.PolicyReject]
	for _, g := range r.Groups {
		if g.Type == profile.GroupSelect && c.protectedDNSOutbounds[g.Name] {
			usesReject = true // a saved or cached choice that disappeared blocks
		}
		if c.opt.NoLinkerGroups && c.protectedDNSOutbounds[g.Name] && g.Type == profile.GroupFallback {
			return nil, fmt.Errorf("DNS detour group %q needs an updated Linker Helper; its policy cannot be approximated", g.Name)
		}
		for _, m := range g.Members {
			if m == profile.PolicyReject {
				usesReject = true
			}
		}
		outbounds = append(outbounds, c.group(g))
	}
	outbounds = append(outbounds, obj{"type": "direct", "tag": profile.PolicyDirect})
	if c.bindExternalTailscale() {
		used := map[string]bool{}
		for _, objects := range [][]any{outbounds, endpoints} {
			for _, object := range objects {
				used[object.(obj)["tag"].(string)] = true
			}
		}
		allocate := func(base string) string {
			tag := base
			for suffix := 1; used[tag]; suffix++ {
				tag = fmt.Sprintf("%s-%d", base, suffix)
			}
			used[tag] = true
			return tag
		}
		c.tailnetDirectTag = allocate(TagTailscaleDirect)
		outbounds = append(outbounds, obj{"type": TypeTailscaleDirect, "tag": c.tailnetDirectTag})
		if r.Mode == profile.ModeRule && hasAddressSensitiveDirect(r.Rules) {
			c.deferredDirectTag = allocate(TagTailscaleDirect + "-resolve")
			outbounds = append(outbounds, obj{"type": TypeTailscaleDirect, "tag": c.deferredDirectTag, "resolve": TailscaleResolveDirect})
			for _, policy := range r.DNS.Policy {
				if policy.Server == profile.DNSServerDirect || policy.Resolver != "" {
					continue
				}
				c.deferredPolicyTag = allocate(TagTailscaleDirect + "-policy")
				outbounds = append(outbounds, obj{"type": TypeTailscaleDirect, "tag": c.deferredPolicyTag, "resolve": TailscaleResolvePolicy})
				break
			}
		}
	}
	if usesReject {
		outbounds = append(outbounds, obj{"type": "block", "tag": profile.PolicyReject})
	}

	inbounds, err := c.inbounds()
	if err != nil {
		return nil, err
	}
	route, err := c.route()
	if err != nil {
		return nil, err
	}
	if rules, _ := route["rules"].([]any); len(rules) > 0 {
		origin := make([]int, len(rules))
		for i := range origin {
			origin[i] = -1
		}
		for i, o := range c.ruleOrigin {
			if i < len(origin) {
				origin[i] = o
			}
		}
		c.res.RuleOrigin = origin
	}
	dns, err := c.dns()
	if err != nil {
		return nil, err
	}
	configureQuad100Caching(dns, route)
	if len(c.ruleSets) > 0 {
		route["rule_set"] = c.ruleSets
	}
	level := c.opt.LogLevel
	if level == "" {
		level = "warn"
	}
	cfg := obj{
		"log":       obj{"level": level, "timestamp": true},
		"dns":       dns,
		"inbounds":  inbounds,
		"outbounds": outbounds,
		"route":     route,
	}
	if len(endpoints) > 0 {
		cfg["endpoints"] = endpoints
	}
	exp := obj{}
	if c.opt.CacheFile != "" {
		cf := obj{"enabled": true, "path": c.opt.CacheFile}
		if r.UsesFakeIP() {
			// Keep the fake-IP mappings across reloads: apps still hold
			// fake answers from before (for fakeIPTTL seconds).
			cf["store_fakeip"] = true
		}
		exp["cache_file"] = cf
	}
	if c.opt.Controller != "" {
		exp["clash_api"] = obj{"external_controller": c.opt.Controller, "secret": c.opt.Secret}
		// Connection views show which app made each request.
		route["find_process"] = true
	}
	if len(exp) > 0 {
		cfg["experimental"] = exp
	}
	c.res.Config = cfg
	return c.res, nil
}

func splitListen(addr string) (string, int, error) {
	host, portStr, err := net.SplitHostPort(addr)
	if err != nil {
		return "", 0, fmt.Errorf("listen address %q: %w", addr, err)
	}
	port, err := strconv.Atoi(portStr)
	if err != nil || port <= 0 || port > 65535 {
		return "", 0, fmt.Errorf("listen address %q: bad port", addr)
	}
	return host, port, nil
}

// mobile: compiling for a phone's system VPN (Mobile).
func (c *compiler) mobile() bool { return Mobile(c.opt.Platform) }

func (c *compiler) bindExternalTailscale() bool {
	return c.opt.Platform == PlatformDarwin && c.r.TUNPreserveTailscale
}

// android: compiling for Android's VpnService.
func (c *compiler) android() bool { return c.opt.Platform == PlatformAndroid }

func (c *compiler) inbounds() ([]any, error) {
	if c.mobile() {
		return c.mobileInbounds(), nil
	}
	host, port, err := splitListen(c.r.Listen)
	if err != nil {
		return nil, err
	}
	if c.r.AllowLAN {
		host = "::"
	}
	ins := []any{obj{"type": "mixed", "tag": TagMixedIn, "listen": host, "listen_port": port}}
	// Extra SOCKS-only and HTTP-only ports, open to the LAN like the main
	// one when AllowLAN is on. No two of Linker's ports share a number,
	// whatever their hosts (0.0.0.0 and 127.0.0.1 would collide).
	taken := map[int]string{port: "listen"}
	for _, x := range []struct{ setting, addr, typ, tag string }{
		{"socks_listen", c.r.SOCKSListen, "socks", TagSOCKSIn},
		{"http_listen", c.r.HTTPListen, "http", TagHTTPIn},
	} {
		if x.addr == "" {
			continue
		}
		h, p, err := splitListen(x.addr)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", x.setting, err)
		}
		if other, ok := taken[p]; ok {
			return nil, fmt.Errorf("%s %s collides with %s", x.setting, x.addr, other)
		}
		taken[p] = x.setting
		if h == "" {
			h = "127.0.0.1"
		}
		if c.r.AllowLAN {
			h = "::"
		} else if ip := net.ParseIP(h); ip == nil || !ip.IsLoopback() {
			// LAN access off: an extra port stays on this computer.
			return nil, fmt.Errorf("%s %s: with allow_lan off it must be a loopback address such as 127.0.0.1", x.setting, x.addr)
		}
		ins = append(ins, obj{"type": x.typ, "tag": x.tag, "listen": h, "listen_port": p})
	}
	var users []any
	seen := map[string]bool{}
	for _, rule := range c.r.Rules {
		if rule.Type == profile.RuleInboundUser && !seen[rule.Value] {
			seen[rule.Value] = true
			// Local-only inbound: the username is the routing key, not a secret.
			users = append(users, obj{"username": rule.Value, "password": rule.Value})
		}
	}
	if c.r.TUN {
		// Enhanced mode. The addresses are private ranges sing-box suggests;
		// auto_route sends all traffic in, strict_route keeps it from
		// leaking around the interface, and the route section's
		// auto_detect_interface binds outgoing traffic to the real network
		// so it does not loop back in.
		addrs := []string{TUNIPv4Address + "/30", TUNIPv6Address + "/126"}
		if c.opt.TUNIPv4Only {
			addrs = addrs[:1]
		}
		stack := c.r.TUNStack
		if stack == "" {
			stack = profile.TUNStackMixed
		}
		tun := obj{
			"type": "tun", "tag": TagTUNIn,
			"address":      addrs,
			"auto_route":   true,
			"strict_route": c.r.TUNStrictRoute == nil || *c.r.TUNStrictRoute,
			"stack":        stack,
		}
		if c.r.TUNMTU != 0 {
			tun["mtu"] = c.r.TUNMTU
		}
		if c.r.TUNStrictRoute != nil && !*c.r.TUNStrictRoute {
			c.warn("strict routing is off: some traffic, DNS included, can go around enhanced mode")
		}
		if c.r.TUNPreserveTailscale {
			tun["route_exclude_address"] = []string{"100.64.0.0/10", "fd7a:115c:a1e0::/48"}
		}
		ins = append(ins, tun)
	}
	if c.r.GatewayOn() {
		gw, err := c.gatewayInbounds()
		if err != nil {
			return nil, err
		}
		ins = append(ins, gw...)
	}
	if c.r.TUN && c.opt.TUNDNS != "" {
		dh, dp, err := splitListen(c.opt.TUNDNS)
		if err != nil {
			return nil, err
		}
		ins = append(ins, obj{"type": "direct", "tag": TagDNSIn, "listen": dh, "listen_port": dp, "network": "udp"})
	}
	if len(users) > 0 {
		bh, bp, err := splitListen(c.r.BrowserListen)
		if err != nil {
			return nil, err
		}
		if bp == port && bh == host {
			return nil, fmt.Errorf("browser_listen %s collides with listen", c.r.BrowserListen)
		}
		if other, ok := taken[bp]; ok && other != "listen" {
			return nil, fmt.Errorf("browser_listen %s collides with %s", c.r.BrowserListen, other)
		}
		ins = append(ins, obj{"type": "mixed", "tag": TagBrowserIn, "listen": bh, "listen_port": bp, "users": users})
	}
	return ins, nil
}

func (c *compiler) group(g profile.ResolvedGroup) obj {
	if len(g.Use) > 0 && len(g.Proxies) == 0 && len(g.Members) == 1 && g.Members[0] == profile.PolicyReject {
		c.warn("group %q has no downloaded subscription nodes; rejects traffic until subscriptions are updated", g.Name)
	}
	switch g.Type {
	case profile.GroupSelect:
		o := obj{"type": "selector", "tag": g.Name, "outbounds": g.Members, "interrupt_exist_connections": true}
		sel := c.opt.Selected[g.Name]
		valid := sel != "" && contains(g.Members, sel)
		switch {
		case valid:
			o["default"] = sel
		case !c.protectedDNSOutbounds[g.Name]:
			// No saved choice: sing-box uses the first member.
		default:
			// A group carrying named DNS: without a saved choice it uses its
			// first member, like any select group (the daemon shows the same).
			// A saved choice that disappeared blocks instead of moving DNS to
			// another line. REJECT is added so the runtime can also block a
			// stale choice found in the core cache.
			if !contains(g.Members, profile.PolicyReject) {
				o["outbounds"] = append(append([]string(nil), g.Members...), profile.PolicyReject)
			}
			if sel != "" {
				o["default"] = profile.PolicyReject
			}
		}
		return o
	case profile.GroupLoadBalance:
		if !c.opt.NoLinkerGroups {
			o := obj{"type": TypeLoadBalance, "tag": g.Name, "outbounds": g.Members, "strategy": firstNonEmpty(g.Strategy, StrategyRoundRobin)}
			o["url"] = firstNonEmpty(g.URL, c.r.TestURL)
			if g.Interval != "" {
				o["interval"] = g.Interval
			}
			c.warn("group %q: %s is a Linker extension to sing-box; only Linker's embedded core runs this config", g.Name, TypeLoadBalance)
			return o
		}
		c.warn("group %q: the Linker Helper is too old for load balancing; using url-test until it is updated", g.Name)
		fallthrough
	case profile.GroupFallback:
		if !c.opt.NoLinkerGroups {
			o := obj{"type": TypeFallback, "tag": g.Name, "outbounds": g.Members, "url": firstNonEmpty(g.URL, c.r.TestURL)}
			if c.protectedDNSOutbounds[g.Name] {
				o["interrupt_dns_connections"] = true
			}
			if g.Interval != "" {
				o["interval"] = g.Interval
			}
			if g.Timeout > 0 {
				o["timeout"] = fmt.Sprintf("%dms", g.Timeout)
			}
			c.warn("group %q: %s is a Linker extension to sing-box; only Linker's embedded core runs this config", g.Name, TypeFallback)
			return o
		}
		if g.Type == profile.GroupFallback {
			c.warn("group %q: the Linker Helper is too old for fallback groups; using url-test until it is updated", g.Name)
		}
		fallthrough
	case profile.GroupSmart:
		if g.Type == profile.GroupSmart && !c.opt.NoLinkerGroups {
			o := obj{"type": TypeSmart, "tag": g.Name, "outbounds": g.Members, "url": firstNonEmpty(g.URL, c.r.TestURL)}
			if g.Interval != "" {
				o["interval"] = g.Interval
			}
			if g.Timeout > 0 {
				o["timeout"] = fmt.Sprintf("%dms", g.Timeout)
			}
			c.warn("group %q: %s is a Linker extension to sing-box; only Linker's embedded core runs this config", g.Name, TypeSmart)
			return o
		}
		if g.Type == profile.GroupSmart {
			c.warn("group %q: the Linker Helper is too old for smart groups; using url-test until it is updated", g.Name)
		}
		fallthrough
	default: // url-test
		u := g.URL
		if u == "" {
			u = c.r.TestURL
		}
		o := obj{"type": "urltest", "tag": g.Name, "outbounds": g.Members, "url": u, "interrupt_exist_connections": true}
		if g.Interval != "" {
			o["interval"] = g.Interval
			// sing-box refuses an interval longer than idle_timeout (30
			// minutes by default): stretch the timeout to match.
			if d, err := time.ParseDuration(g.Interval); err == nil && d > urlTestIdleTimeout {
				o["idle_timeout"] = g.Interval
			}
		}
		if g.Tolerance > 0 {
			o["tolerance"] = g.Tolerance
		}
		return o
	}
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// policyAction maps a policy to route rule action fields.
func policyAction(policy string) obj {
	if policy == profile.PolicyReject {
		return obj{"action": "reject"}
	}
	return obj{"action": "route", "outbound": policy}
}

// mobileInbounds is the system VPN's only inbound. The platform
// interface (mobile/linkerkit) opens the interface: auto_route becomes the
// VPN's included routes and the excluded addresses its excluded routes.
// There is no strict_route (the system does the routing) and no local
// proxy port.
func (c *compiler) mobileInbounds() []any {
	addrs := []string{TUNIPv4Address + "/30", TUNIPv6Address + "/126"}
	if c.opt.TUNIPv4Only {
		addrs = addrs[:1]
	}
	tun := obj{
		"type": "tun", "tag": TagTUNIn,
		"address":    addrs,
		"auto_route": true,
		"stack":      "mixed",
	}
	if c.r.TUNPreserveTailscale {
		tun["route_exclude_address"] = []string{"100.64.0.0/10", "fd7a:115c:a1e0::/48"}
	}
	if a := c.r.Android; c.android() && a != nil && len(a.Apps) > 0 {
		// Per-app VPN: the app passes these to VpnService.Builder
		// (addAllowedApplication / addDisallowedApplication).
		switch a.PerApp {
		case profile.PerAppInclude:
			tun["include_package"] = append([]string(nil), a.Apps...)
		case profile.PerAppExclude:
			tun["exclude_package"] = append([]string(nil), a.Apps...)
		}
	}
	for _, rule := range c.r.Rules {
		if rule.Type == profile.RuleInboundUser {
			c.warn("IN-USER rules never match on phones: there is no browser proxy port")
			break
		}
	}
	return []any{tun}
}

func (c *compiler) route() (obj, error) {
	r := c.r
	named := c.namedPolicyResolves()
	var rules []any
	if r.Tailscale != nil {
		// Before anything else, sniffing and DNS hijacking included: what
		// tailnet peers may reach through this node.
		rules = append(rules, c.tailnetGuardRules()...)
	}
	rules = append(rules, named...)
	rules = append(rules, obj{"action": "sniff"}, obj{"protocol": "dns", "action": "hijack-dns"})
	if (r.TUN && c.opt.TUNDNS != "") || r.GatewayOn() {
		rules = append(rules, obj{"inbound": TagDNSIn, "action": "hijack-dns"})
	}
	if r.GatewayOn() && len(r.Gateway.ExcludeMAC) > 0 {
		// Devices left alone connect directly, whatever the rules say.
		// (The TUN's own exclude_mac_address only skips the TCP redirect;
		// the routing rules still send those devices' packets in.)
		rules = append(rules, obj{"source_mac_address": r.Gateway.ExcludeMAC, "action": "route", "outbound": profile.PolicyDirect})
	}
	if c.ipv6Off() {
		// IPv6 off: connections to public IPv6 addresses are refused,
		// ahead of every rule but DNS and the gateway's devices left alone,
		// so they are dropped, never sent direct. (The TUN keeps its IPv6
		// address: without it IPv6 would leave through the real interface,
		// around the proxy.) Private and ULA IPv6 (the LAN, a tailnet) go
		// by the rules as before.
		rules = append(rules, obj{"type": "logical", "mode": "and", "rules": []any{
			obj{"ip_version": 6},
			obj{"ip_is_private": true, "invert": true},
		}, "action": "reject"})
	}
	if r.Tailscale != nil {
		// The tailnet's own names and addresses, in every mode.
		rules = append(rules, c.tailnetRouteRules()...)
	}
	route := obj{"auto_detect_interface": true, "default_domain_resolver": obj{"server": TagDNSDirect}}
	if r.GatewayOn() {
		// Know LAN devices by MAC address (the neighbour table).
		route["find_neighbor"] = true
	}
	if r.TUN && r.TUNPreserveTailscale && !c.mobile() {
		// This explicit bypass wins over app/domain rules, including global mode.
		// Matching a name is not identity verification; document the exact scope.
		rules = append(rules, obj{"inbound": TagTUNIn, "process_name": []string{"tailscaled", "Tailscale", "io.tailscale.ipn.macsys.network-extension", "IPNExtension"}, "action": "route", "outbound": profile.PolicyDirect})
		c.warn("Tailscale bypass: tailnet ranges and known Tailscale process names bypass enhanced-mode proxy rules; exit-node coexistence is not supported")
	}
	if r.TUN && (!c.mobile() || c.android()) {
		// Every app's traffic arrives on the TUN interface: name the app.
		// On Android the VpnService asks the system (connection owner).
		route["find_process"] = true
	}
	// dns.hosts names with addresses: look them up (the DNS rules answer
	// from the hosts list) so the connection goes to those addresses. The
	// name stays the destination, so the rules below still match it.
	hosts := ipHosts(r.Hosts)
	if len(hosts) > 0 {
		m := hostMatcher(hosts...)
		m["action"] = "resolve"
		rules = append(rules, m)
		if c.allowULA() {
			rules = append(rules, dropMixedULA(nil, obj{}))
		}
	}
	// dns.policy names going DIRECT are looked up through their servers
	// (policyResolve); add appends that lookup when there is one.
	names := c.policyNames()
	add := func(r obj) {
		if r != nil {
			rules = append(rules, r)
		}
	}
	aliases := aliasGroups(r.Hosts)
	if len(aliases) > maxAliasTargets {
		c.warn("dns.hosts: %d alias targets; every routing rule gets one copy per target, so the core has %d times as many rules (map names to addresses, or fewer targets, to keep it small)", len(aliases), len(aliases)+1)
	}
	// Alias routing is terminal and must keep its original target before
	// resolving or narrowing the original name. Only static DIRECT policies
	// enter this path; preceding proxy/reject rules remain terminal.
	addDirect := func(cond obj, deferResolve bool, origin int) {
		addTerminal := func(action any) {
			if origin >= 0 {
				c.ruleOrigin[len(rules)] = origin
			}
			rules = append(rules, action)
		}
		addAliases := func() {
			for _, action := range withAliases(aliases, cond, policyAction(profile.PolicyDirect)) {
				addTerminal(action)
			}
		}
		if c.tailnetDirectTag != "" {
			addAliases()
			if deferResolve {
				for _, action := range c.deferredDirectRules(names, cond) {
					addTerminal(action)
				}
			} else {
				for _, lookup := range c.tailnetDirectResolves(names, cond) {
					add(lookup)
				}
			}
			if bound := c.tailnetDirectRule(cond); bound != nil {
				addTerminal(bound)
			}
		} else {
			lookup := cond
			if len(named) > 0 {
				unresolved := noDestinationIP()
				lookup = unresolved
				if cond != nil {
					lookup = obj{"type": "logical", "mode": "and", "rules": []any{clone(cond), unresolved}}
				}
			}
			add(policyResolve(names, lookup))
			addAliases()
		}
		if cond == nil {
			return // the route's final handles the catch-all DIRECT policy
		}
		action := clone(cond).(obj)
		for k, v := range policyAction(profile.PolicyDirect) {
			action[k] = v
		}
		addTerminal(action)
	}
	switch r.Mode {
	case profile.ModeDirect:
		addDirect(nil, false, -1)
		route["final"] = profile.PolicyDirect
		route["rules"] = rules
		return route, nil
	case profile.ModeGlobal:
		// Only refine the existing private-address bypass. In particular,
		// IPv4 CGNAT is not private under sing-box's ip_is_private matcher.
		if c.tailnetDirectTag != "" {
			rules = append(rules, withAliases(aliases, obj{"ip_is_private": true}, policyAction(profile.PolicyDirect))...)
		}
		private := obj{"ip_is_private": true}
		if len(named) > 0 {
			private = obj{"type": "logical", "mode": "and", "rules": []any{private, routingIPVisible(hosts)}}
		}
		add(c.tailnetDirectRule(private))
		private["action"], private["outbound"] = "route", profile.PolicyDirect
		rules = append(rules, private)
		if r.GlobalPolicy() == profile.PolicyDirect {
			addDirect(nil, false, -1)
		} else {
			rules = append(rules, withAliases(aliases, nil, policyAction(r.GlobalPolicy()))...)
		}
		route["final"] = r.GlobalPolicy()
		route["rules"] = rules
		return route, nil
	}
	resolved := false
	findProcess := false
	final := profile.PolicyDirect
	var matcher func(rule profile.Rule) (obj, error)
	matcher = func(rule profile.Rule) (obj, error) {
		m := obj{}
		switch rule.Type {
		case profile.RuleAnd, profile.RuleOr, profile.RuleNot:
			var subs []any
			for _, c := range rule.Conditions {
				sm, err := matcher(c)
				if err != nil {
					return nil, err
				}
				subs = append(subs, sm)
			}
			if rule.Type == profile.RuleNot {
				// NOT of one condition: the condition, inverted.
				sm := subs[0].(obj)
				sm["invert"] = !(sm["invert"] == true)
				return sm, nil
			}
			m["type"], m["rules"] = "logical", subs
			m["mode"] = map[string]string{profile.RuleAnd: "and", profile.RuleOr: "or"}[rule.Type]
		case profile.RuleDomain:
			m["domain"] = rule.Value
		case profile.RuleDomainSuffix:
			m["domain_suffix"] = rule.Value
		case profile.RuleDomainKeyword:
			m["domain_keyword"] = rule.Value
		case profile.RuleDomainRegex:
			m["domain_regex"] = rule.Value
		case profile.RuleIPCIDR:
			m["ip_cidr"] = rule.Value
		case profile.RuleSrcIPCIDR:
			m["source_ip_cidr"] = rule.Value
		case profile.RuleGeoIP:
			if rule.Value == "private" || rule.Value == "lan" {
				m["ip_is_private"] = true
			} else {
				m["rule_set"] = c.geoIP(rule.Value)
			}
		case profile.RuleSubnet:
			result, note := profile.EvalSubnet(rule.Value, c.opt.Network)
			if result == netinfo.Unknown {
				c.warn("SUBNET %s: current network is unknown; temporarily treated as no-match (%s)", rule.Value, note)
				result = netinfo.NoMatch
			}
			// Cover every transport with a nonempty matcher. invert yields
			// a constant false, and nested NOT can invert it safely again.
			m["network"] = []string{"tcp", "udp", "icmp"}
			if result == netinfo.NoMatch {
				m["invert"] = true
			}
		case profile.RuleIPASN:
			name := profile.ASNRuleSetName(rule.Value)
			tag := "asn-" + rule.Value
			f := c.opt.RuleSetFiles[name]
			if !c.haveSet[tag] {
				if c.haveSet == nil {
					c.haveSet = map[string]bool{}
				}
				c.haveSet[tag] = true
				c.ruleSets = append(c.ruleSets, obj{"type": "local", "tag": tag, "format": f.Format, "path": f.Path})
			}
			m["rule_set"] = tag
		case profile.RuleGeoSite:
			m["rule_set"] = c.geoSite(rule.Value)
		case profile.RuleRuleSet:
			m["rule_set"] = c.userRuleSet(rule.Value)
		case profile.RuleProcessName, profile.RuleProcessPath:
			if c.android() {
				// Android knows the app (its package), not a program
				// name or path.
				if rule.Type == profile.RuleProcessName && profile.IsPackageName(rule.Value) {
					m["package_name"] = rule.Value
					findProcess = true
					break
				}
				c.warnOnce("process-android", "On Android, PROCESS-NAME rules match an app's package name (like org.telegram.messenger); other PROCESS-NAME and PROCESS-PATH rules never match")
				m["domain"] = neverDomain
				break
			}
			if c.mobile() {
				// A phone's VPN learns no process name or path for a
				// connection: the condition is false, like an unknown one.
				c.warnOnce("process", "PROCESS-NAME and PROCESS-PATH rules never match on phones: the system does not say which program a connection belongs to")
				m["domain"] = neverDomain
				break
			}
			if rule.Type == profile.RuleProcessName {
				m["process_name"] = rule.Value
			} else {
				m["process_path"] = rule.Value
			}
			findProcess = true
		case profile.RuleDstPort, profile.RuleSrcPort:
			key := "port"
			if rule.Type == profile.RuleSrcPort {
				key = "source_port"
			}
			lo, hi, _ := profile.PortRange(rule.Value)
			if lo == hi {
				m[key] = lo
			} else {
				m[key+"_range"] = fmt.Sprintf("%d:%d", lo, hi)
			}
		case profile.RuleProtocol:
			switch rule.Value {
			case "tcp", "udp":
				m["network"] = rule.Value
			case "https":
				m["protocol"] = "tls"
			default:
				m["protocol"] = rule.Value
			}
		case profile.RuleNetwork:
			m["network"] = rule.Value
		case profile.RuleInboundUser:
			m["auth_user"] = rule.Value
		default:
			return nil, fmt.Errorf("rule %q: no sing-box mapping", rule.Line)
		}
		if len(named) > 0 && !resolved && !needsResolve(rule) && isIPRule(rule) {
			// Before the first resolving IP rule, no-resolve must not
			// turn into a lookup-driven route merely because a bound DNS
			// answer was collected for the eventual outbound dial.
			m = obj{"type": "logical", "mode": "and", "rules": []any{m, routingIPVisible(hosts)}}
		}
		return m, nil
	}
	c.ruleOrigin = map[int]int{}
	for ri, rule := range r.Rules {
		if rule.Type == profile.RuleMatch {
			final = rule.Policy
			continue
		}
		if !c.hasASNData(rule) {
			continue
		}
		m, err := matcher(rule)
		if err != nil {
			return nil, err
		}
		// Surge semantics: an IP rule resolves domains first unless no-resolve.
		if needsResolve(rule) && !resolved && !r.UsesFakeIP() {
			lookup := obj{"action": "resolve"}
			if len(named) > 0 {
				// A named answer (or a hosts answer) may already be
				// present. Do not ask twice on the way to an IP rule.
				lookup["ip_cidr"] = []string{"0.0.0.0/0", "::/0"}
				lookup["invert"] = true
			}
			rules = append(rules, lookup)
			if c.allowULA() {
				rules = append(rules, dropMixedULA(nil, obj{}))
			}
			resolved = true
		}
		if rule.Policy == profile.PolicyDirect {
			addDirect(m, addressSensitiveDirect(rule), ri)
			continue
		}
		if len(aliases) > 0 {
			cond, _ := matcher(rule) // a fresh copy for the alias rules
			for _, a := range withAliases(aliases, cond, policyAction(rule.Policy)) {
				c.ruleOrigin[len(rules)] = ri
				rules = append(rules, a)
			}
		}
		for k, v := range policyAction(rule.Policy) {
			m[k] = v
		}
		c.ruleOrigin[len(rules)] = ri
		rules = append(rules, m)
	}
	if final == profile.PolicyDirect {
		addDirect(nil, false, -1)
	} else {
		rules = append(rules, withAliases(aliases, nil, policyAction(final))...)
	}
	if final == profile.PolicyReject {
		rules = append(rules, obj{"action": "reject"})
		final = profile.PolicyDirect
	}
	route["rules"] = rules
	route["final"] = final
	if findProcess {
		route["find_process"] = true
	}
	return route, nil
}

func isIPRule(rule profile.Rule) bool {
	return rule.Type == profile.RuleIPCIDR || rule.Type == profile.RuleGeoIP || rule.Type == profile.RuleIPASN
}

func hasAddressSensitiveDirect(rules []profile.Rule) bool {
	for _, rule := range rules {
		if addressSensitiveDirect(rule) {
			return true
		}
	}
	return false
}

func addressSensitiveDirect(rule profile.Rule) bool {
	if rule.Policy != profile.PolicyDirect {
		return false
	}
	var sensitive bool
	rule.Walk(func(part profile.Rule) {
		// A rule set may contain IP conditions even if its name does not
		// reveal them. A later DNS result must not reopen this decision.
		sensitive = sensitive || isIPRule(part) || part.Type == profile.RuleRuleSet
	})
	return sensitive
}

// needsResolve: the rule, or a condition within it, is an IP rule that
// resolves domains first.
func needsResolve(rule profile.Rule) bool {
	need := false
	rule.Walk(func(c profile.Rule) {
		if isIPRule(c) && !c.NoResolve {
			need = true
		}
	})
	return need
}

// dnsServer converts "https://1.1.1.1/dns-query", "tls://8.8.8.8",
// "quic://dns.adguard.com", "h3://...", "udp://1.1.1.1", "1.1.1.1" or
// "system" into a sing-box DNS server.
func dnsServer(tag, addr string) (obj, error) {
	if addr == "system" || addr == "local" {
		return obj{"type": "local", "tag": tag}, nil
	}
	if !strings.Contains(addr, "://") {
		addr = "udp://" + addr
	}
	u, err := url.Parse(addr)
	if err != nil {
		return nil, fmt.Errorf("dns server %q: %w", addr, err)
	}
	typ := u.Scheme
	switch typ {
	case "udp", "tcp", "tls", "https", "quic", "h3":
	default:
		return nil, fmt.Errorf("dns server %q: scheme %q, want udp, tcp, tls, https, quic or h3", addr, typ)
	}
	s := obj{"type": typ, "tag": tag, "server": u.Hostname()}
	if p := u.Port(); p != "" {
		port, _ := strconv.Atoi(p)
		s["server_port"] = port
	}
	if (typ == "https" || typ == "h3") && u.Path != "" && u.Path != "/dns-query" {
		s["path"] = u.Path
	}
	if _, err := netip.ParseAddr(u.Hostname()); err != nil {
		s["domain_resolver"] = TagDNSDirect
	}
	return s, nil
}

func (c *compiler) dnsServer(tag, addr string) (obj, error) {
	s, err := dnsServer(tag, addr)
	if err != nil {
		return nil, err
	}
	return c.bindQuad100(s), nil
}

func (c *compiler) bindQuad100(s obj) obj {
	if c.bindExternalTailscale() && s["server"] == "100.100.100.100" &&
		(s["type"] == "udp" || s["type"] == "tcp") {
		s["network"] = s["type"]
		s["type"] = TypeTailscaleDNS
	}
	return s
}

func (c *compiler) dns() (obj, error) {
	r := c.r
	direct := "system"
	if len(r.DNS.Direct) > 0 {
		direct = r.DNS.Direct[0]
	}
	if len(r.DNS.Direct) > 1 {
		c.warn("dns.direct: only the first server is used for now")
	}
	ds, err := c.dnsServer(TagDNSDirect, direct)
	if err != nil {
		return nil, err
	}
	delete(ds, "domain_resolver") // the direct resolver cannot resolve itself
	if (r.TUN || r.GatewayOn()) && ds["type"] == "local" && !c.mobile() {
		// In enhanced mode the system's resolver points into the TUN
		// interface, that is, back at this core: asking it would loop.
		// Ask the DNS server the network hands out (DHCP) instead, over
		// the real interface. On phones the VPN's own lookups never
		// enter its tunnel (iOS keeps them out, Android protects the
		// sockets), so the system resolver is safe there.
		ds = obj{"type": "dhcp", "tag": TagDNSDirect}
	}
	servers := []any{ds}
	final := TagDNSDirect
	if len(r.DNS.Remote) > 0 && r.Mode != profile.ModeDirect {
		if len(r.DNS.Remote) > 1 {
			c.warn("dns.remote: only the first server is used for now")
		}
		rs, err := c.dnsServer(TagDNSRemote, r.DNS.Remote[0])
		if err != nil {
			return nil, err
		}
		if (r.TUN || r.GatewayOn()) && rs["type"] == "local" && !c.mobile() {
			rs = obj{"type": "dhcp", "tag": TagDNSRemote} // see the direct server
		}
		if rs["type"] != "local" && rs["type"] != TypeTailscaleDNS {
			// Remote DNS goes through the same policy as unmatched traffic.
			detour := r.GlobalPolicy()
			if r.Mode == profile.ModeRule {
				detour = c.finalPolicy()
			}
			if detour != profile.PolicyDirect && detour != profile.PolicyReject {
				rs["detour"] = detour
			}
		}
		servers = append(servers, rs)
		final = TagDNSRemote
	}
	fake := r.UsesFakeIP()
	fakeIPv6 := !c.opt.TUNIPv4Only && !c.ipv6Off()
	// With ipv6_allow_ula, Fake IPv6 is off and AAAA queries stay real:
	// a fake IPv6 address would hide a direct (or ULA) destination from IP
	// rules, and fc00::/18 overlaps the real ULA range.
	fakeTypes := []string{"A", "AAAA"}
	if c.allowULA() {
		fakeTypes = []string{"A"}
	}
	if fake {
		fs := obj{"type": "fakeip", "tag": TagDNSFake, "inet4_range": FakeIPv4}
		if fakeIPv6 {
			fs["inet6_range"] = FakeIPv6
		}
		servers = append(servers, fs)
	}
	named, err := c.namedDNSServers()
	if err != nil {
		return nil, err
	}
	servers = append(servers, named...)
	if r.Tailscale != nil {
		servers = append(servers, c.tailnetDNSServer())
	}
	policy, err := c.policyDNSRules(&servers, final)
	if err != nil {
		return nil, err
	}
	// The order matters (see TestDNSRuleOrder):
	//  1. dns.hosts: fixed answers, never fake;
	//  2. dns.policy: the chosen server's real answer;
	//  3. local names, then names rules send direct: the direct resolver;
	//  4. IP rules: the direct resolver's answer when it falls under one;
	//  5. fake IPs (enhanced mode), else the final resolver.
	rules := c.hostsDNSRules()
	c.warnHostsPublicIPv6()
	if r.Tailscale != nil {
		// The tailnet's MagicDNS names: real tailnet addresses, never fake.
		rules = append(rules, obj{"preferred_by": []string{TagDNSTailnet}, "server": TagDNSTailnet})
	}
	if fake {
		// An alias name gets a fake IP like any proxied name: the
		// connection then carries the name, and the route sends it to the
		// alias target.
		for _, g := range aliasGroups(r.Hosts) {
			m := hostMatcher(g.entries...)
			m["query_type"], m["server"], m["rewrite_ttl"] = fakeTypes, TagDNSFake, fakeIPTTL
			rules = append(rules, m)
			if c.allowULA() {
				// No fake IPv6 here: answer AAAA empty, so the alias name
				// does not reach an upstream server, whose real address
				// would bypass the alias.
				m := hostMatcher(g.entries...)
				m["query_type"], m["action"] = []string{"AAAA"}, "predefined"
				rules = append(rules, m)
			}
		}
	}
	rules = append(rules, policy...)
	if fake {
		// Local names keep real answers: the LAN, mDNS, Tailscale's
		// MagicDNS (its own resolver answers it anyway).
		rules = append(rules, obj{"domain_suffix": []string{"lan", "local", "localdomain", "home.arpa", "ts.net"}, "server": TagDNSDirect})
		// And the person's own fake_ip_filter.
		rules = append(rules, c.fakeIPFilterRules()...)
	}
	// Domains that rules send direct are resolved by the direct resolver.
	if (final == TagDNSRemote || fake) && r.Mode == profile.ModeRule {
		for _, rule := range r.Rules {
			if rule.Policy != profile.PolicyDirect {
				continue
			}
			switch rule.Type {
			case profile.RuleDomain:
				rules = append(rules, obj{"domain": rule.Value, "server": TagDNSDirect})
			case profile.RuleDomainSuffix:
				rules = append(rules, obj{"domain_suffix": rule.Value, "server": TagDNSDirect})
			case profile.RuleGeoSite:
				rules = append(rules, obj{"rule_set": c.geoSite(rule.Value), "server": TagDNSDirect})
			}
		}
	}
	if fake {
		// IP rules (GEOIP,CN, private ranges, ...) decide by the real
		// address: ask the direct resolver, and keep its answer only when an
		// address falls under one of them; anything else gets a fake IP, so
		// proxied names are resolved on the far side. (The route has no
		// resolve step in this mode: it would send the proxy the local,
		// possibly poisoned, answer.)
		evaluated := false
		if r.Mode == profile.ModeRule {
			var byIP []any
			for _, rule := range r.Rules {
				if m := c.dnsIPMatch(rule); m != nil {
					matchDNSResponse(m)
					m["action"] = "respond"
					byIP = append(byIP, m)
				}
			}
			if len(byIP) > 0 {
				rules = append(rules, obj{"query_type": []string{"A", "AAAA"}, "action": "evaluate", "server": TagDNSDirect})
				if c.allowULA() {
					// "::" and "::1" are how a DNS server blocks a name, not
					// an address of it: GEOIP,private must not hand them to
					// the app, which would connect to this computer.
					rules = append(rules, obj{"query_type": []string{"AAAA"}, "match_response": true, "ip_cidr": []string{"::/127"}, "action": "predefined"})
				}
				rules = append(rules, byIP...)
				evaluated = true
			}
		}
		if r.Tailscale != nil {
			// Tailnet peers using this node as exit node get real answers:
			// a fake address means nothing on their side.
			rules = append(rules, obj{"inbound": []string{c.tailnetTag()}, "query_type": []string{"A", "AAAA"}, "server": final})
		}
		if c.allowULA() {
			// AAAA has no fake answer here. Ask the direct resolver only (the
			// evaluated answer above, when IP rules asked it already), keep a
			// ULA whether or not an IP rule covers it, and answer anything
			// else empty (public addresses, and the loopback or unspecified
			// ones that blocking DNS servers give): a proxied name is not looked up
			// again at the final resolver. In global mode nothing asks: every
			// name goes to the line, and must not reach the local network's
			// DNS server; dns.policy, fake_ip_filter and local names, matched
			// above, still get real answers.
			aaaa := []string{"AAAA"}
			if r.Mode != profile.ModeGlobal {
				if !evaluated {
					rules = append(rules, obj{"query_type": aaaa, "action": "evaluate", "server": TagDNSDirect})
				}
				rules = append(rules, obj{"query_type": aaaa, "match_response": true, "ip_cidr": []string{"fc00::/7"}, "action": "respond"})
			}
			rules = append(rules, obj{"query_type": aaaa, "action": "predefined"})
		}
		rules = append(rules, obj{"query_type": fakeTypes, "server": TagDNSFake, "rewrite_ttl": fakeIPTTL})
	}
	strategy := "prefer_ipv4"
	if c.ipv6Off() && !c.allowULA() {
		strategy = "ipv4_only"
	}
	dns := obj{"servers": servers, "final": final, "strategy": strategy}
	if fake && c.allowULA() {
		// Apps connect to a real ULA, not to a fake IP that carries the
		// name. Remember which name each answer was for, so domain rules
		// apply to protocols that name no host (SSH, databases) too. The
		// core keeps one name per address, the last one looked up, and
		// cannot be told to do so for ULA only (docs/profile.md).
		dns["reverse_mapping"] = true
	}
	if len(rules) > 0 {
		dns["rules"] = rules
	}
	return dns, nil
}

// dnsIPMatch is a DNS rule matching the answer's addresses for an IP rule
// that resolves domains (nil for any other rule).
func (c *compiler) dnsIPMatch(rule profile.Rule) obj {
	if rule.NoResolve {
		return nil
	}
	switch rule.Type {
	case profile.RuleAnd, profile.RuleOr, profile.RuleNot:
		// DNS cannot inspect process/port/protocol conditions. Keep a real
		// answer whenever any resolving IP leaf could be true, regardless of
		// logical polarity; outside all ranges every IP leaf is false on a
		// fake address too. This preserves nested ASN matches without asking
		// DNS to evaluate connection metadata.
		available := true
		rule.Walk(func(part profile.Rule) {
			if part.Type == profile.RuleIPASN && c.opt.RuleSetFiles[profile.ASNRuleSetName(part.Value)].Path == "" {
				available = false
			}
		})
		if !available {
			return nil
		}
		var subs []any
		for _, part := range rule.Conditions {
			if m := c.dnsIPMatch(part); m != nil {
				subs = append(subs, m)
			}
		}
		if len(subs) == 0 {
			return nil
		}
		return obj{"type": "logical", "mode": "or", "rules": subs}
	case profile.RuleIPASN:
		if f := c.opt.RuleSetFiles[profile.ASNRuleSetName(rule.Value)]; f.Path != "" {
			return obj{"rule_set": "asn-" + rule.Value}
		}
		return nil
	case profile.RuleIPCIDR:
		return obj{"ip_cidr": rule.Value}
	case profile.RuleGeoIP:
		if v := strings.ToLower(rule.Value); v == "private" || v == "lan" {
			return obj{"ip_is_private": true}
		}
		return obj{"rule_set": "geoip-" + rule.Value}
	}
	return nil
}

func (c *compiler) finalPolicy() string {
	for _, rule := range c.r.Rules {
		if rule.Type == profile.RuleMatch {
			return rule.Policy
		}
	}
	return profile.PolicyDirect
}

// NodeObjects is what one node compiles to: its outbounds (the node's
// own, tagged with its name, first; then helpers such as a ShadowTLS
// layer) or, for WireGuard, an endpoint tagged with its name.
type NodeObjects struct {
	Outbounds []obj
	Endpoint  obj
	Warnings  []string
}

// ShadowTLSTag is the tag of the ShadowTLS layer of a shadowsocks node.
func ShadowTLSTag(node string) string { return node + "/shadow-tls" }

// NodeConfig converts one node into sing-box outbounds or an endpoint.
func NodeConfig(n node.Node) (*NodeObjects, error) {
	res := &NodeObjects{}
	if n.MissingCredentials {
		// Restored without its credentials: an outbound that refuses
		// every connection, so nothing (no placeholder) reaches the server.
		res.Outbounds = append(res.Outbounds, obj{"type": "block", "tag": n.Name})
		res.Warnings = append(res.Warnings, "has no password, UUID or key (restored from a backup without them); it refuses connections until they are given")
		return res, nil
	}
	if n.TLS != nil && n.TLS.Fingerprint != "" && !contains(node.Fingerprints, n.TLS.Fingerprint) {
		res.Warnings = append(res.Warnings, fmt.Sprintf("uTLS fingerprint %q is unknown; using chrome", n.TLS.Fingerprint))
		t := *n.TLS
		t.Fingerprint = "chrome"
		n.TLS = &t
	}
	if n.Type == node.TypeWireGuard {
		res.Endpoint = wireGuardEndpoint(n)
		return res, nil
	}
	o, err := Outbound(n)
	if err != nil {
		return nil, err
	}
	res.Outbounds = append(res.Outbounds, o)
	if st := n.ShadowTLS; st != nil {
		// ShadowTLS carries the shadowsocks stream: the ss outbound dials
		// through it, and it connects to the server.
		o["detour"] = ShadowTLSTag(n.Name)
		t := obj{"enabled": true, "server_name": st.SNI}
		if st.Fingerprint != "" {
			fp := st.Fingerprint
			if !contains(node.Fingerprints, fp) {
				fp = "chrome"
			}
			t["utls"] = obj{"enabled": true, "fingerprint": fp}
		}
		res.Outbounds = append(res.Outbounds, obj{
			"type": "shadowtls", "tag": ShadowTLSTag(n.Name), "server": n.Server, "server_port": n.Port,
			"version": st.Version, "password": st.Password, "tls": t,
		})
	}
	if n.Type == node.TypeSnell && n.Version == 5 {
		res.Warnings = append(res.Warnings, "snell v5 connects with the v4 protocol, which v5 servers accept")
	}
	return res, nil
}

// serverPorts turns "20000-30000" into sing-box's "20000:30000".
func serverPorts(ports []string) []string {
	var out []string
	for _, p := range ports {
		lo, hi, err := node.PortRange(p)
		if err == nil {
			out = append(out, fmt.Sprintf("%d:%d", lo, hi))
		}
	}
	return out
}

func wireGuardEndpoint(n node.Node) obj {
	w := n.WireGuard
	var addrs []string
	for _, a := range w.LocalAddress {
		if !strings.Contains(a, "/") {
			if strings.Contains(a, ":") {
				a += "/128"
			} else {
				a += "/32"
			}
		}
		addrs = append(addrs, a)
	}
	e := obj{"type": "wireguard", "tag": n.Name, "address": addrs, "private_key": w.PrivateKey}
	if w.MTU > 0 {
		e["mtu"] = w.MTU
	}
	var peers []any
	for _, p := range w.Peers {
		server, port := p.Server, p.Port
		if server == "" {
			server, port = n.Server, n.Port
		}
		allowed := p.AllowedIPs
		if len(allowed) == 0 {
			allowed = []string{"0.0.0.0/0", "::/0"}
		}
		po := obj{"address": server, "port": port, "public_key": p.PublicKey, "allowed_ips": allowed}
		if p.PreSharedKey != "" {
			po["pre_shared_key"] = p.PreSharedKey
		}
		if len(p.Reserved) == 3 {
			po["reserved"] = p.Reserved
		}
		peers = append(peers, po)
	}
	e["peers"] = peers
	return e
}

// Outbound converts one node into its main sing-box outbound (see
// NodeConfig for WireGuard and ShadowTLS).
func Outbound(n node.Node) (obj, error) {
	o := obj{"tag": n.Name, "server": n.Server, "server_port": n.Port}
	switch n.Type {
	case node.TypeShadowsocks:
		o["type"] = "shadowsocks"
		o["method"] = n.Method
		o["password"] = n.Password
		if n.Plugin != "" {
			o["plugin"] = n.Plugin
			o["plugin_opts"] = n.PluginOp
		}
		if n.UDPOverTCP {
			o["udp_over_tcp"] = true
		}
	case node.TypeVMess:
		o["type"] = "vmess"
		o["uuid"] = n.UUID
		o["security"] = firstNonEmpty(n.Security, "auto")
		if n.AlterID > 0 {
			o["alter_id"] = n.AlterID
		}
		o["packet_encoding"] = "xudp"
		if n.GlobalPadding {
			o["global_padding"] = true
		}
		if n.AuthenticatedLength {
			o["authenticated_length"] = true
		}
	case node.TypeVLESS:
		o["type"] = "vless"
		o["uuid"] = n.UUID
		if n.Flow != "" {
			o["flow"] = n.Flow
		}
		o["packet_encoding"] = "xudp"
	case node.TypeTrojan:
		o["type"] = "trojan"
		o["password"] = n.Password
	case node.TypeHysteria2:
		o["type"] = "hysteria2"
		o["password"] = n.Password
		if n.UpMbps > 0 {
			o["up_mbps"] = n.UpMbps
		}
		if n.DownMbps > 0 {
			o["down_mbps"] = n.DownMbps
		}
		if n.Obfs != "" {
			o["obfs"] = obj{"type": n.Obfs, "password": n.ObfsPassword}
		}
		if len(n.Ports) > 0 {
			o["server_ports"] = serverPorts(n.Ports)
			if n.HopInterval != "" {
				o["hop_interval"] = n.HopInterval
			}
		}
	case node.TypeHysteria:
		o["type"] = "hysteria"
		o["auth_str"] = n.Password
		o["up_mbps"], o["down_mbps"] = n.UpMbps, n.DownMbps
		if n.ObfsPassword != "" {
			o["obfs"] = n.ObfsPassword
		}
		if len(n.Ports) > 0 {
			o["server_ports"] = serverPorts(n.Ports)
			if n.HopInterval != "" {
				o["hop_interval"] = n.HopInterval
			}
		}
	case node.TypeAnyTLS:
		o["type"] = "anytls"
		o["password"] = n.Password
		if n.IdleSessionCheckInterval != "" {
			o["idle_session_check_interval"] = n.IdleSessionCheckInterval
		}
		if n.IdleSessionTimeout != "" {
			o["idle_session_timeout"] = n.IdleSessionTimeout
		}
		if n.MinIdleSession > 0 {
			o["min_idle_session"] = n.MinIdleSession
		}
	case node.TypeSnell:
		o["type"] = "snell"
		o["psk"] = n.Password
		v := n.Version
		if v == 0 || v == 5 {
			v = 4 // v5 servers accept v4 clients
		}
		o["version"] = v
		if v == 4 && n.Obfs != "" && n.Obfs != "none" {
			o["obfs_mode"] = n.Obfs
			if n.ObfsHost != "" {
				o["obfs_host"] = n.ObfsHost
			}
		}
	case node.TypeSSH:
		o["type"] = "ssh"
		o["user"] = n.Username
		if n.Password != "" {
			o["password"] = n.Password
		}
		if n.PrivateKey != "" {
			o["private_key"] = n.PrivateKey
			if n.PrivateKeyPassphrase != "" {
				o["private_key_passphrase"] = n.PrivateKeyPassphrase
			}
		}
		if len(n.HostKey) > 0 {
			o["host_key"] = n.HostKey
		}
		if len(n.HostKeyAlgorithms) > 0 {
			o["host_key_algorithms"] = n.HostKeyAlgorithms
		}
	case node.TypeTUIC:
		o["type"] = "tuic"
		o["uuid"] = n.UUID
		o["password"] = n.Password
		if n.Congestion != "" {
			o["congestion_control"] = n.Congestion
		}
		if n.UDPRelayMode != "" {
			o["udp_relay_mode"] = n.UDPRelayMode
		}
		if n.ZeroRTT {
			o["zero_rtt_handshake"] = true
		}
		if n.Heartbeat != "" {
			o["heartbeat"] = n.Heartbeat
		}
	case node.TypeSOCKS:
		o["type"] = "socks"
		o["version"] = "5"
		if n.Username != "" {
			o["username"], o["password"] = n.Username, n.Password
		}
	case node.TypeHTTP:
		o["type"] = "http"
		if n.Username != "" {
			o["username"], o["password"] = n.Username, n.Password
		}
	default:
		return nil, fmt.Errorf("node %q: unsupported type %q", n.Name, n.Type)
	}
	if n.TLS != nil && n.TLS.Enabled {
		o["tls"] = tlsOptions(n)
	}
	if n.Transport != nil {
		t, err := transportOptions(n)
		if err != nil {
			return nil, err
		}
		o["transport"] = t
	}
	return o, nil
}

func tlsOptions(n node.Node) obj {
	t := obj{"enabled": true}
	sni := n.TLS.SNI
	if sni == "" {
		if _, err := netip.ParseAddr(n.Server); err != nil {
			sni = n.Server
		}
	}
	if sni != "" {
		t["server_name"] = sni
	}
	if n.TLS.Insecure {
		t["insecure"] = true
	}
	if len(n.TLS.ALPN) > 0 {
		t["alpn"] = n.TLS.ALPN
	}
	if n.TLS.Fingerprint != "" {
		t["utls"] = obj{"enabled": true, "fingerprint": n.TLS.Fingerprint}
	}
	if n.TLS.Reality != nil {
		t["reality"] = obj{"enabled": true, "public_key": n.TLS.Reality.PublicKey, "short_id": n.TLS.Reality.ShortID}
	}
	if n.Type == node.TypeHysteria && len(n.TLS.ALPN) == 0 {
		t["alpn"] = []string{"hysteria"} // what Hysteria servers expect by default
	}
	if e := n.TLS.ECH; e != nil && e.Enabled {
		ech := obj{"enabled": true}
		if e.Config != "" {
			ech["config"] = echPEM(e.Config)
		}
		if e.QueryServerName != "" {
			ech["query_server_name"] = e.QueryServerName
		}
		t["ech"] = ech
	}
	return t
}

// echPEM returns an ECHConfigList as the PEM lines sing-box reads; Clash
// and share links carry it as bare base64.
func echPEM(cfg string) []string {
	cfg = strings.TrimSpace(cfg)
	if strings.Contains(cfg, "BEGIN") {
		return strings.Split(cfg, "\n")
	}
	return []string{"-----BEGIN ECH CONFIGS-----", cfg, "-----END ECH CONFIGS-----"}
}

func transportOptions(n node.Node) (obj, error) {
	tr := n.Transport
	switch tr.Type {
	case "ws":
		t := obj{"type": "ws"}
		path := tr.Path
		// Xray-style early data: /path?ed=2048
		if p, q, ok := strings.Cut(path, "?"); ok {
			if v, err := url.ParseQuery(q); err == nil && v.Get("ed") != "" {
				if ed, err := strconv.Atoi(v.Get("ed")); err == nil {
					t["max_early_data"] = ed
					t["early_data_header_name"] = "Sec-WebSocket-Protocol"
					path = p
				}
			}
		}
		if path != "" {
			t["path"] = path
		}
		if tr.MaxEarlyData > 0 {
			t["max_early_data"] = tr.MaxEarlyData
			if tr.EarlyDataHeader != "" {
				t["early_data_header_name"] = tr.EarlyDataHeader
			} else {
				delete(t, "early_data_header_name")
			}
		}
		headers := obj{}
		for k, v := range tr.Headers {
			headers[k] = v
		}
		if tr.Host != "" {
			headers["Host"] = tr.Host
		}
		if len(headers) > 0 {
			t["headers"] = headers
		}
		return t, nil
	case "grpc":
		return obj{"type": "grpc", "service_name": tr.ServiceName}, nil
	case "http":
		t := obj{"type": "http"}
		if tr.Host != "" {
			t["host"] = []string{tr.Host}
		}
		if tr.Path != "" {
			t["path"] = tr.Path
		}
		return t, nil
	case "httpupgrade":
		t := obj{"type": "httpupgrade"}
		if tr.Host != "" {
			t["host"] = tr.Host
		}
		if tr.Path != "" {
			t["path"] = tr.Path
		}
		return t, nil
	}
	return nil, fmt.Errorf("node %q: unsupported transport %q", n.Name, tr.Type)
}

func firstNonEmpty(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

// Missing ASN data disables the entire containing rule, including NOT. An empty
// set inside NOT would otherwise turn an unavailable database into a catch-all.
func (c *compiler) hasASNData(rule profile.Rule) bool {
	ok := true
	rule.Walk(func(part profile.Rule) {
		if part.Type == profile.RuleIPASN && c.opt.RuleSetFiles[profile.ASNRuleSetName(part.Value)].Path == "" {
			c.warn("IP-ASN %s: rule skipped until rule-list data is downloaded; run linker rulelist update", part.Value)
			ok = false
		}
	})
	return ok
}

// match_response is a default DNS-rule field, not a logical-rule field.
func matchDNSResponse(m obj) {
	if m["type"] == "logical" {
		for _, sub := range m["rules"].([]any) {
			matchDNSResponse(sub.(obj))
		}
	} else {
		m["match_response"] = true
	}
}

// gatewayInbounds capture a router's LAN (profile gateway): a TUN interface
// with auto_route and auto_redirect, which writes its own nftables table
// beside the router's firewall (fw4 on OpenWrt), limited to the LAN
// interfaces so the router's own traffic, the core's included, is never
// captured; and a DNS listener the router's DNS server forwards to.
func (c *compiler) gatewayInbounds() ([]any, error) {
	r := c.r
	addrs := []string{TUNIPv4Address + "/30", TUNIPv6Address + "/126"}
	if c.opt.TUNIPv4Only {
		addrs = addrs[:1]
	}
	tun := obj{
		"type": "tun", "tag": TagTUNIn,
		"address":           addrs,
		"auto_route":        true,
		"auto_redirect":     true,
		"include_interface": r.GatewayInterfaces(),
		// The system stack: routers build without gVisor.
		"stack": "system",
	}
	host, port, err := splitListen(r.GatewayDNS())
	if err != nil {
		return nil, fmt.Errorf("gateway dns_listen: %w", err)
	}
	dns := obj{"type": "direct", "tag": TagDNSIn, "listen": host, "listen_port": port}
	return []any{tun, dns}, nil
}

// fakeIPFilterRules sends the fake_ip_filter names to the direct resolver
// (real answers): one rule for the names, one for the rule sets.
func (c *compiler) fakeIPFilterRules() []any {
	names := obj{}
	var sets, ruleSets []string
	add := func(key, v string) {
		l, _ := names[key].([]string)
		names[key] = append(l, v)
	}
	for _, e := range c.r.FakeIPFilter {
		f, ok := profile.ParseFakeIPFilter(e)
		if !ok {
			continue // CheckNetwork refused it already
		}
		switch f.Kind {
		case profile.FakeIPFilterExact:
			add("domain", f.Value)
		case profile.FakeIPFilterSuffix:
			add("domain_suffix", f.Value) // without a dot: the name too
		case profile.FakeIPFilterSub:
			add("domain_suffix", "."+f.Value) // with the dot: subdomains only
		case profile.FakeIPFilterOne:
			add("domain_regex", `^[^.]+\.`+regexp.QuoteMeta(f.Value)+`$`)
		case profile.FakeIPFilterGeoSite:
			sets = append(sets, c.geoSite(f.Value))
		case profile.FakeIPFilterRuleSet:
			sets = append(sets, c.userRuleSet(f.Value))
			ruleSets = append(ruleSets, f.Value)
		}
	}
	if len(ruleSets) > 0 {
		// A DNS query has no IP address yet: IP-CIDR entries of these
		// lists never match here, only their domain entries do.
		c.warn("fake_ip_filter: only the domain entries of rule set %s apply; IP-CIDR entries can't match a DNS query", strings.Join(slices.Compact(ruleSets), ", "))
	}
	var out []any
	if len(names) > 0 {
		names["server"] = TagDNSDirect
		out = append(out, names)
	}
	if len(sets) > 0 {
		out = append(out, obj{"rule_set": slices.Compact(sets), "server": TagDNSDirect})
	}
	return out
}

// ipv6Off: IPv6 is turned off here. The phone apps have no IPv6 switch,
// so ipv6: false (from a restored backup, say) does not apply there.
func (c *compiler) ipv6Off() bool { return c.r.IPv6Off() && !c.mobile() }

// allowULA: IPv6 is off but non-public IPv6 (ULA) stays allowed; not in
// enhanced mode or for a gateway on a system without IPv6, where there is
// none to allow and plain IPv6 off applies. The
// embedded core reads the compiled shape (prefer_ipv4 plus the public IPv6
// reject rule) to filter public AAAA answers; keep the two in step.
func (c *compiler) allowULA() bool {
	return c.r.IPv6AllowULA && c.ipv6Off() && !(c.opt.TUNIPv4Only && (c.r.TUN || c.r.GatewayOn()))
}

// publicIPv4 is every public IPv4 range: the complement of the private,
// shared (100.64.0.0/10, tailnets), loopback, link-local, multicast and
// reserved ones.
var publicIPv4 = []string{
	"1.0.0.0/8", "2.0.0.0/7", "4.0.0.0/6", "8.0.0.0/7", "11.0.0.0/8", "12.0.0.0/6", "16.0.0.0/4", "32.0.0.0/3",
	"64.0.0.0/3", "96.0.0.0/6", "100.0.0.0/10", "100.128.0.0/9", "101.0.0.0/8", "102.0.0.0/7", "104.0.0.0/5", "112.0.0.0/5", "120.0.0.0/6", "124.0.0.0/7", "126.0.0.0/8",
	"128.0.0.0/3", "160.0.0.0/5", "168.0.0.0/8", "169.0.0.0/9", "169.128.0.0/10", "169.192.0.0/11", "169.224.0.0/12",
	"169.240.0.0/13", "169.248.0.0/14", "169.252.0.0/15", "169.255.0.0/16", "170.0.0.0/7",
	"172.0.0.0/12", "172.32.0.0/11", "172.64.0.0/10", "172.128.0.0/9", "173.0.0.0/8", "174.0.0.0/7", "176.0.0.0/4",
	"192.0.0.0/9", "192.128.0.0/11", "192.160.0.0/13", "192.169.0.0/16", "192.170.0.0/15", "192.172.0.0/14",
	"192.176.0.0/12", "192.192.0.0/10", "193.0.0.0/8", "194.0.0.0/7", "196.0.0.0/6", "200.0.0.0/5", "208.0.0.0/4",
}

// nonPublicIPv6 is what ip_is_private matches, and the core's DNS filter
// keeps, among IPv6 addresses.
var nonPublicIPv6 = []string{"fc00::/7", "fe80::/10", "ff00::/8", "::/127"}

// dropMixedULA follows a resolve step (lookup is a fresh copy of its action
// and server) with ipv6_allow_ula on. An IP rule matches when any address
// does, so for a name with both a public IPv4 address and a non-public IPv6
// one, a rule meant for the internal network would send the public address
// direct, past the proxy. Such a name keeps its IPv4 addresses only and goes
// by the rules as it does without ipv6_allow_ula. cond limits it (nil: every
// connection).
func dropMixedULA(cond any, lookup obj) obj {
	var parts []any
	if cond != nil {
		parts = append(parts, clone(cond))
	}
	lookup["type"], lookup["mode"] = "logical", "and"
	lookup["rules"] = append(parts, obj{"ip_cidr": nonPublicIPv6}, obj{"ip_cidr": publicIPv4})
	lookup["action"], lookup["strategy"] = "resolve", "ipv4_only"
	return lookup
}
