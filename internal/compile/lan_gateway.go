package compile

import (
	"encoding/json"
	"net/netip"
	"strconv"
	"strings"

	"github.com/chenhg5/linker/internal/lanforward"
)

// TagLANDNSPrefix starts the tags of the DNS listeners for LAN devices of
// the desktop gateway ("lan-dns-0", ...).
const TagLANDNSPrefix = "lan-dns-"

// LANGateway is the desktop gateway: LAN devices whose gateway (and DNS)
// is this computer, captured by enhanced mode's TUN interface once the
// system forwards their packets. The compiler adds a DNS listener on port
// 53 of each address, and refuses, ahead of every rule, connections that
// come in from outside the private ranges (lanforward.PrivateNets): IP
// forwarding is system wide, so a public interface must not become a
// gateway for the internet.
type LANGateway struct {
	// DNS are the LAN addresses to answer DNS on (port 53); none: no
	// listener (port 53 taken), the devices' DNS still works when it goes
	// through this computer to any server, hijacked like this computer's.
	DNS []netip.Addr
	// TUNName names the TUN interface (Windows turns forwarding on per
	// interface, found by name); empty: the core's default.
	TUNName string
}

// lanGateway is the gateway when this config serves one: enhanced mode on
// a computer.
func (c *compiler) lanGateway() *LANGateway {
	if c.opt.LANGateway == nil || !c.r.TUN || c.mobile() || c.r.GatewayOn() {
		return nil
	}
	return c.opt.LANGateway
}

func (c *compiler) lanGatewayInbounds() []any {
	g := c.lanGateway()
	if g == nil {
		return nil
	}
	var ins []any
	for i, a := range g.DNS {
		ins = append(ins, obj{"type": "direct", "tag": TagLANDNSPrefix + strconv.Itoa(i), "listen": a.String(), "listen_port": 53})
	}
	return ins
}

func (c *compiler) lanDNSTags() []string {
	var tags []string
	if g := c.lanGateway(); g != nil {
		for i := range g.DNS {
			tags = append(tags, TagLANDNSPrefix+strconv.Itoa(i))
		}
	}
	return tags
}

// lanGatewayRules come first: only private sources on the TUN and the LAN
// DNS listeners, then the devices' DNS answered by the core.
//
// The gate is a logical rule: on the TUN or a LAN DNS listener, and from
// outside the private ranges. In a plain rule, invert negates all its
// conditions together, which refused every connection on any other
// inbound, the proxy port that Linker's own system proxy uses included
// (#367).
func (c *compiler) lanGatewayRules() []any {
	if c.lanGateway() == nil {
		return nil
	}
	var nets []string
	for _, p := range lanforward.PrivateNets() {
		nets = append(nets, p.String())
	}
	in := append([]string{TagTUNIn}, c.lanDNSTags()...)
	rules := []any{obj{"type": "logical", "mode": "and", "rules": []any{
		obj{"inbound": in},
		obj{"source_ip_cidr": nets, "invert": true},
	}, "action": "reject"}}
	if tags := c.lanDNSTags(); len(tags) > 0 {
		rules = append(rules, obj{"inbound": tags, "action": "hijack-dns"})
	}
	return rules
}

// HasLANGateway reports whether config serves the desktop gateway (its
// LAN DNS listeners, or its private-source rule).
func HasLANGateway(config []byte) bool {
	var cfg struct {
		Inbounds []struct {
			Tag string `json:"tag"`
		} `json:"inbounds"`
	}
	if json.Unmarshal(config, &cfg) != nil {
		return false
	}
	for _, in := range cfg.Inbounds {
		if strings.HasPrefix(in.Tag, TagLANDNSPrefix) {
			return true
		}
	}
	return false
}

// WithoutLANDNS is config without its LAN DNS listeners (port 53 taken by
// another program): the inbounds go, and so do their tags in route rules,
// with rules left without an inbound. The gateway itself stays.
func WithoutLANDNS(config []byte) ([]byte, error) {
	var cfg map[string]any
	if err := json.Unmarshal(config, &cfg); err != nil {
		return nil, err
	}
	lan := func(v any) bool {
		s, _ := v.(string)
		return strings.HasPrefix(s, TagLANDNSPrefix)
	}
	if ins, ok := cfg["inbounds"].([]any); ok {
		var keep []any
		for _, in := range ins {
			if m, ok := in.(map[string]any); ok && lan(m["tag"]) {
				continue
			}
			keep = append(keep, in)
		}
		cfg["inbounds"] = keep
	}
	if route, ok := cfg["route"].(map[string]any); ok {
		rules, _ := route["rules"].([]any)
		var keep []any
		for _, r := range rules {
			if m, ok := r.(map[string]any); ok && !withoutInbounds(m, lan) {
				continue
			}
			keep = append(keep, r)
		}
		route["rules"] = keep
	}
	return json.Marshal(cfg)
}

// withoutInbounds takes the inbound tags that drop says go out of rule,
// and out of the rules of a logical rule. It reports false when the rule
// matched only those inbounds, so it goes too.
func withoutInbounds(rule map[string]any, drop func(any) bool) bool {
	if list, ok := rule["inbound"].([]any); ok {
		var left []any
		for _, t := range list {
			if !drop(t) {
				left = append(left, t)
			}
		}
		if len(left) == 0 {
			return false
		}
		rule["inbound"] = left
	}
	if subs, ok := rule["rules"].([]any); ok {
		mode, _ := rule["mode"].(string)
		var left []any
		for _, sub := range subs {
			m, ok := sub.(map[string]any)
			if ok && !withoutInbounds(m, drop) {
				if mode != "or" {
					return false // and: it can no longer match
				}
				continue
			}
			left = append(left, sub)
		}
		if len(left) == 0 {
			return false
		}
		rule["rules"] = left
	}
	return true
}
