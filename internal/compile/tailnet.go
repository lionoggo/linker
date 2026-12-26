package compile

import (
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"

	"github.com/chenhg5/linker/internal/profile"
)

// The embedded tailnet (profile.Tailscale): a sing-box Tailscale endpoint
// tagged with the tailnet's policy name, its DNS server, the route rules
// that send tailnet addresses and names to it, and the rules that keep
// tailnet peers out of Linker's own listeners. Only official sing-box
// option fields are emitted: no Linker type is involved.

// TagDNSTailnet is the tailnet's MagicDNS server.
const TagDNSTailnet = "dns-tailnet"

// TailnetRanges are the address ranges Tailscale gives nodes.
var TailnetRanges = []string{"100.64.0.0/10", "fd7a:115c:a1e0::/48"}

// loopbackRanges are where sing-box sends connections a peer makes to this
// node's own tailnet address (it rewrites them before routing).
var loopbackRanges = []string{"127.0.0.0/8", "::1/128"}

// TailnetOptions is the runtime state of the embedded tailnet, which the
// profile never holds.
type TailnetOptions struct {
	// StateDir holds the node's identity (required with a tailscale block).
	StateDir string
	// TaildropDir is where received files go (required with a tailscale
	// block): the profile's taildrop_dir with ~ expanded, or its default.
	TaildropDir string
	// AuthKey logs the node in when it has no identity yet. A secret.
	AuthKey string
	// ExitNode, when set, replaces the profile's default exit node (the
	// live choice; an empty string means none).
	ExitNode *string
	// ReservedPorts are more of Linker's own ports peers must never reach
	// (the daemon's API).
	ReservedPorts []int
}

// errTailnetPhone: the phone apps are built without the Tailscale endpoint.
var errTailnetPhone = errors.New("tailscale: the built-in tailnet is not available on phones yet; remove the tailscale block from this profile")

func (c *compiler) tailnetTag() string { return c.r.TailnetPolicy() }

// tailnetEndpoint is the endpoint, or nil without a tailscale block.
func (c *compiler) tailnetEndpoint() (obj, error) {
	t := c.r.Tailscale
	if t == nil {
		return nil, nil
	}
	if c.mobile() {
		return nil, errTailnetPhone
	}
	o := c.opt.Tailnet
	if o.StateDir == "" || o.TaildropDir == "" {
		return nil, errors.New("tailscale: no state or Taildrop folder given (Linker sets them when it starts the core)")
	}
	e := obj{
		"type": "tailscale", "tag": c.tailnetTag(),
		"state_directory": o.StateDir, "taildrop_directory": o.TaildropDir,
	}
	set := func(k string, v any, ok bool) {
		if ok {
			e[k] = v
		}
	}
	set("auth_key", o.AuthKey, o.AuthKey != "")
	set("control_url", t.ControlURL, t.ControlURL != "")
	set("hostname", t.Hostname, t.Hostname != "")
	set("ephemeral", true, t.Ephemeral)
	set("accept_routes", true, t.AcceptRoutes)
	exit := t.ExitNode
	if o.ExitNode != nil {
		exit = *o.ExitNode
	}
	set("exit_node", exit, exit != "")
	set("exit_node_allow_lan_access", true, t.ExitNodeAllowLANAccess && exit != "")
	set("advertise_routes", slices.Clone(t.AdvertiseRoutes), len(t.AdvertiseRoutes) > 0)
	set("advertise_exit_node", true, t.AdvertiseExitNode)
	set("advertise_tags", slices.Clone(t.AdvertiseTags), len(t.AdvertiseTags) > 0)
	return e, nil
}

// tailnetDNSServer answers the tailnet's MagicDNS names.
func (c *compiler) tailnetDNSServer() obj {
	t := c.r.Tailscale
	s := obj{"type": "tailscale", "tag": TagDNSTailnet, "endpoint": c.tailnetTag(), "accept_default_resolvers": false}
	if t.AcceptSearchDomain {
		s["accept_search_domain"] = true
	}
	return s
}

// tailnetGuardRules come before every other route rule: what tailnet peers
// may reach through this node. Connections to this node's own tailnet
// address arrive as loopback. An empty allow_local_ports uses the native
// endpoint's local service access; a nonempty list keeps an explicit legacy
// restriction. Linker's own ports never pass. Beyond this machine, peers reach what it
// advertises (routes, or everything as an exit node).
func (c *compiler) tailnetGuardRules() []any {
	t := c.r.Tailscale
	in := []string{c.tailnetTag()}
	var rules []any
	own := c.ownPorts()
	if len(own) > 0 {
		rules = append(rules, obj{"inbound": in, "port": own, "action": "reject"})
	}
	// The profile check knows only the listeners: the controller and the
	// daemon's ports are left out here, so peers never reach them.
	var allow []int
	for _, p := range t.AllowLocalPorts {
		if slices.Contains(own, p) {
			c.warnOnce("tailnet-own-port-"+strconv.Itoa(p), "tailscale.allow_local_ports: %d is one of Linker's own ports; tailnet peers cannot reach it", p)
			continue
		}
		allow = append(allow, p)
	}
	if len(t.AllowLocalPorts) == 0 {
		rules = append(rules, obj{"inbound": in, "ip_cidr": loopbackRanges,
			"action": "route", "outbound": profile.PolicyDirect})
	} else {
		if len(allow) > 0 {
			rules = append(rules, obj{"inbound": in, "ip_cidr": loopbackRanges, "port": allow,
				"action": "route", "outbound": profile.PolicyDirect})
		}
		rules = append(rules, obj{"inbound": in, "ip_cidr": loopbackRanges, "action": "reject"})
	}
	switch {
	case t.AdvertiseExitNode:
	case len(t.AdvertiseRoutes) > 0:
		rules = append(rules, obj{"inbound": in, "ip_cidr": slices.Clone(t.AdvertiseRoutes), "invert": true, "action": "reject"})
	default:
		rules = append(rules, obj{"inbound": in, "action": "reject"})
	}
	return rules
}

// ownPorts are every port of Linker's own on this machine: the profile's
// listeners, the core's controller and the daemon's reserved ports.
func (c *compiler) ownPorts() []int {
	seen := map[int]bool{}
	var out []int
	add := func(p int) {
		if p > 0 && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	for p := range c.r.OwnPorts() {
		add(p)
	}
	if _, port, err := net.SplitHostPort(c.opt.Controller); err == nil {
		p, _ := strconv.Atoi(port)
		add(p)
	}
	if c.r.TUN && c.opt.TUNDNS != "" {
		if _, port, err := net.SplitHostPort(c.opt.TUNDNS); err == nil {
			p, _ := strconv.Atoi(port)
			if p != 53 { // peers' DNS to an exit node is answered by the endpoint itself
				add(p)
			}
		}
	}
	if c.opt.Fetch != nil {
		if _, port, err := net.SplitHostPort(c.opt.Fetch.Listen); err == nil {
			p, _ := strconv.Atoi(port)
			add(p)
		}
	}
	for _, p := range c.opt.Tailnet.ReservedPorts {
		add(p)
	}
	slices.Sort(out)
	return out
}

// tailnetRouteRules send the tailnet's names and addresses to it, in every
// mode, ahead of the profile's own rules.
func (c *compiler) tailnetRouteRules() []any {
	tag := c.tailnetTag()
	return []any{
		obj{"preferred_by": []string{tag}, "action": "route", "outbound": tag},
		obj{"ip_cidr": TailnetRanges, "action": "route", "outbound": tag},
	}
}

// tailnetWarnings point out settings that do not do what they seem to with
// the embedded tailnet.
func (c *compiler) tailnetWarnings() {
	r := c.r
	t := r.Tailscale
	tag := c.tailnetTag()
	exit := t.ExitNode
	if c.opt.Tailnet.ExitNode != nil {
		exit = *c.opt.Tailnet.ExitNode
	}
	if exit == "" {
		switch {
		case r.Mode == profile.ModeGlobal && r.GlobalPolicy() == tag:
			c.warn("global mode sends everything to %s, which has no exit node: only tailnet addresses will work", tag)
		case r.Mode == profile.ModeRule && c.finalPolicy() == tag:
			c.warn("the final rule sends traffic to %s, which has no exit node: only tailnet addresses will work", tag)
		}
	}
	for _, p := range r.DNS.Policy {
		if p.Server == "100.100.100.100" || strings.Contains(p.Server, "//100.100.100.100") {
			c.warnOnce("tailnet-quad100", "dns.policy %q uses 100.100.100.100 (the Tailscale app's resolver); with the built-in tailnet, its names are resolved by %s on their own; remove the entry", p.Match, tag)
		}
	}
	for _, rule := range r.Rules {
		if rule.Type == profile.RuleDomainSuffix && strings.HasSuffix(strings.ToLower(rule.Value), "ts.net") && rule.Policy != tag {
			c.warnOnce("tailnet-tsnet", "rule %q: names of this tailnet go to %s before the rules; other tailnets' ts.net names still follow this rule", rule.Line, tag)
		}
	}
}
