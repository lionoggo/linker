package helper

import (
	"context"
	"encoding/json"
	"log"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"sync/atomic"

	"github.com/chenhg5/linker/internal/compile"
)

// The helper's own name lookups, when it runs a config with the built-in
// tailnet and a TUN interface.
//
// Tailscale's DERP and netcheck dials resolve a relay's host name through
// the operating system's resolver, inside this process. In enhanced mode
// that query comes back into the core, where it could be answered with a
// Fake IP (which nothing can connect to), sent to the tailnet's own split
// DNS, or sent to a proxied resolver. The endpoint's control-plane lookups
// already take the direct resolver (route.default_domain_resolver); these
// two make the relay's lookups behave the same.
//
//  1. A DNS rule in front of every other DNS rule sends queries from this
//     process to dns-direct. It matches the helper's own executable path,
//     never a process name, so the daemon and the CLI are not affected.
//  2. While such a config runs, this process's resolver is pinned: the Go
//     resolver is used (on macOS libSystem's getaddrinfo has mDNSResponder
//     send the query, and on Linux a stub resolver such as
//     systemd-resolved's 127.0.0.53 forwards it, so the core would see
//     another process asking) and every DNS packet of this process goes to
//     the core's DNS entry point. sing-box itself never uses
//     net.DefaultResolver, so nothing else changes.

// ownDNS is the helper process's resolver pin.
type ownDNS struct {
	target atomic.Pointer[string]
	// dial is the dialer used for the pinned lookups; tests replace it.
	dial func(ctx context.Context, network, address string) (net.Conn, error)
	// res is the pinned resolver (nil: none) and preferGo its own
	// setting, back in force while nothing is pinned: on macOS the
	// system's resolver knows split DNS (a company VPN's domains), which
	// the Go resolver does not.
	res      *net.Resolver
	preferGo bool
}

func newOwnDNS() *ownDNS {
	return &ownDNS{dial: (&net.Dialer{}).DialContext}
}

// pinResolver hands a resolver to own: while a target is pinned, it uses
// the Go resolver and sends this process's DNS packets there. A nil
// resolver is left alone (callers that do not want the pin, and tests).
func pinResolver(r *net.Resolver, own *ownDNS) {
	if r == nil {
		return
	}
	own.res, own.preferGo = r, r.PreferGo
	r.Dial = own.dialContext
}

// set pins the process's lookups to target and returns the previous target.
// Callers hold the helper's lock: the resolver's PreferGo is a plain field,
// changed only here, as a core starts or stops.
func (o *ownDNS) set(target string) string {
	prev := ""
	if old := o.target.Load(); old != nil {
		prev = *old
	}
	if target == "" {
		o.target.Store(nil)
	} else {
		o.target.Store(&target)
	}
	if o.res != nil {
		o.res.PreferGo = o.preferGo || target != ""
	}
	return prev
}

// restore puts back a previous target ("": none).
func (o *ownDNS) restore(target string) { o.set(target) }

func (o *ownDNS) current() string {
	if t := o.target.Load(); t != nil {
		return *t
	}
	return ""
}

// pinOwn pins this process's own lookups for a config that is about to
// start, and returns the previous target. A helper built without a pin
// (tests) leaves everything alone.
func (f *filtered) pinOwn(config []byte) string {
	if f.own == nil {
		return ""
	}
	target := ownDNSTarget(config)
	prev := f.own.set(target)
	if target != "" {
		log.Printf("linker helper: own lookups pinned to the core's DNS at %s", target)
	}
	return prev
}

// unpinOwn puts back a previous target ("" clears the pin).
func (f *filtered) unpinOwn(prev string) {
	if f.own != nil {
		f.own.restore(prev)
	}
}

// dialContext is net.Resolver.Dial: it dials target when one is pinned, and
// the address the resolver was given otherwise.
func (o *ownDNS) dialContext(ctx context.Context, network, address string) (net.Conn, error) {
	if target := o.current(); target != "" {
		address = target
	}
	return o.dial(ctx, network, address)
}

// ownPaths is the helper's own executable path and its symlink-resolved
// form, without duplicates; nil when the path cannot be read.
func ownPaths() []string {
	exe, err := os.Executable()
	if err != nil {
		log.Printf("linker helper: own lookups not pinned: no executable path")
		return nil
	}
	out := []string{exe}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil && resolved != exe {
		out = append(out, resolved)
	}
	return out
}

// ownsLookupsMap reports whether cfg makes this process resolve names for
// the tailnet endpoint with a TUN interface and a direct resolver.
func ownsLookupsMap(cfg map[string]any) bool {
	tailscale, tun := false, false
	for _, raw := range []string{"endpoints", "inbounds"} {
		items, _ := cfg[raw].([]any)
		for _, item := range items {
			obj, _ := item.(map[string]any)
			if obj == nil {
				continue
			}
			switch obj["type"] {
			case "tailscale":
				if raw == "endpoints" {
					tailscale = true
				}
			case "tun":
				if raw == "inbounds" {
					tun = true
				}
			}
		}
	}
	if !tailscale || !tun {
		return false
	}
	dns, _ := cfg["dns"].(map[string]any)
	if dns == nil {
		return false
	}
	servers, _ := dns["servers"].([]any)
	for _, item := range servers {
		obj, _ := item.(map[string]any)
		if obj != nil && obj["tag"] == compile.TagDNSDirect {
			return true
		}
	}
	return false
}

// injectOwnDNSRule puts the helper's own lookups first among the DNS rules
// of cfg: they take the direct resolver, like the endpoint's control-plane
// lookups, never a fake IP, a proxy or the tailnet.
func injectOwnDNSRule(cfg map[string]any, paths []string) {
	if len(paths) == 0 || !ownsLookupsMap(cfg) {
		return
	}
	dns, _ := cfg["dns"].(map[string]any)
	if dns == nil {
		return
	}
	values := make([]any, len(paths))
	for i, p := range paths {
		values[i] = p
	}
	rule := map[string]any{"process_path": values, "server": compile.TagDNSDirect}
	rules, _ := dns["rules"].([]any)
	if len(rules) > 0 {
		if first, ok := rules[0].(map[string]any); ok && sameOwnRule(first, rule) {
			return
		}
	}
	dns["rules"] = append([]any{rule}, rules...)
}

func sameOwnRule(a, b map[string]any) bool {
	if len(a) != len(b) || a["server"] != b["server"] {
		return false
	}
	x, _ := a["process_path"].([]any)
	y, _ := b["process_path"].([]any)
	if len(x) != len(y) {
		return false
	}
	for i := range x {
		if x[i] != y[i] {
			return false
		}
	}
	return true
}

// ownDNSTarget is where this process's own DNS packets go while the
// prepared config runs: "" when the config has no tailnet, no TUN or no
// direct resolver.
func ownDNSTarget(config []byte) string {
	var cfg map[string]any
	if json.Unmarshal(config, &cfg) != nil || !ownsLookupsMap(cfg) {
		return ""
	}
	if addr := tunDNS(config); addr != "" {
		return net.JoinHostPort(addr, "53")
	}
	ins, _ := cfg["inbounds"].([]any)
	for _, item := range ins {
		obj, _ := item.(map[string]any)
		if obj == nil || obj["type"] != "tun" {
			continue
		}
		addresses, _ := obj["address"].([]any)
		for _, raw := range addresses {
			text, _ := raw.(string)
			prefix, err := netip.ParsePrefix(text)
			if err != nil || !prefix.Addr().Is4() {
				continue
			}
			// The interface owns the first address of its /30; its peer
			// is where packets go into the interface.
			return net.JoinHostPort(prefix.Addr().Next().String(), "53")
		}
	}
	return ""
}
