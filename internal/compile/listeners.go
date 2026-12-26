package compile

import (
	"fmt"
	"maps"
	"net"
	"slices"

	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/profile"
)

// LayerSubRulePrefix starts the rule layer (Result.RuleLayer) of route
// rules that come from a sub-rule table: "sub_rules:<table>".
const LayerSubRulePrefix = "sub_rules:"

// ruleEntry is one rule the route section gets in rule mode: a main rule,
// or a rule of a sub-rule table joined to the conditions that lead to it
// (a listener's inbound, SUB-RULE conditions).
type ruleEntry struct {
	rule profile.Rule
	// origin is the main rule's index in Resolved.Rules (-1 for a
	// listener's rules).
	origin int
	// table is the sub-rule table the rule comes from ("" for main rules).
	table string
}

// joined is rule with the conditions in front of it: AND(conds..., rule),
// keeping rule's policy, line and no-resolve. A table's MATCH under
// conditions is the conditions alone.
func joined(conds []profile.Rule, rule profile.Rule) profile.Rule {
	if len(conds) == 0 {
		return rule
	}
	parts := append([]profile.Rule(nil), conds...)
	if rule.Type != profile.RuleMatch {
		cond := rule
		cond.Policy = ""
		parts = append(parts, cond)
	}
	return profile.Rule{Type: profile.RuleAnd, Conditions: parts, Policy: rule.Policy, NoResolve: rule.NoResolve, Line: rule.Line}
}

// expandTable appends table's rules under conds; a SUB-RULE in the table
// enters its own table with its condition added (profile.Resolve has
// ruled out loops).
func (c *compiler) expandTable(out []ruleEntry, conds []profile.Rule, table string, origin int) []ruleEntry {
	for _, t := range c.r.SubRules[table] {
		if t.Type == profile.RuleSubRule {
			next := append(append([]profile.Rule(nil), conds...), t.Conditions...)
			out = c.expandTable(out, next, t.Sub, origin)
			continue
		}
		out = append(out, ruleEntry{rule: joined(conds, t), origin: origin, table: table})
	}
	return out
}

// entries are the route rules of rule mode, in order: first each
// listener's own (its table's rules, or its policy), then the main rules
// with every SUB-RULE replaced by its table's rules. A table without a
// MATCH ends without a catch-all, so what none of its rules match goes on
// to the next rule (for a listener, the main rules).
func (c *compiler) entries() []ruleEntry {
	if c.ruleEntries != nil {
		return c.ruleEntries
	}
	out := []ruleEntry{}
	if !c.mobile() {
		for _, l := range c.r.Listeners {
			in := profile.Rule{Type: profile.RuleInboundName, Value: l.Name, Line: "IN-NAME," + l.Name}
			switch {
			case l.Rules != "":
				out = c.expandTable(out, []profile.Rule{in}, l.Rules, -1)
			case l.Policy != "":
				pol := l.Policy
				if use, ok := c.r.ListenerPolicy[l.Name]; ok {
					pol = use // its line is gone for now
				}
				in.Policy, in.Line = pol, in.Line+","+l.Policy
				out = append(out, ruleEntry{rule: in, origin: -1})
			}
		}
	}
	for i, rule := range c.r.Rules {
		if rule.Type == profile.RuleSubRule {
			out = c.expandTable(out, rule.Conditions, rule.Sub, i)
			continue
		}
		out = append(out, ruleEntry{rule: rule, origin: i})
	}
	c.ruleEntries = out
	return out
}

// allRules are the main rules and the rules of every sub-rule table, for
// scans that only need to know which kinds of rules exist.
func (c *compiler) allRules() []profile.Rule {
	out := append([]profile.Rule(nil), c.r.Rules...)
	for _, name := range slices.Sorted(maps.Keys(c.r.SubRules)) {
		out = append(out, c.r.SubRules[name]...)
	}
	return out
}

// listenerInbounds are the listeners' inbounds; taken are the ports
// Linker's own inbounds use (profile.Resolve has checked that listeners
// do not share them).
func (c *compiler) listenerInbounds() ([]any, error) {
	var ins []any
	for _, l := range c.r.Listeners {
		host, port, err := profile.ListenerPort(l.Listen)
		if err != nil {
			return nil, fmt.Errorf("listener %s: %w", l.Name, err)
		}
		if host == "" {
			host = "::"
		}
		in := obj{"type": l.Type, "tag": profile.ListenerTag(l.Name), "listen": host, "listen_port": port}
		if len(l.Users) > 0 {
			users := make([]any, 0, len(l.Users))
			for _, u := range l.Users {
				users = append(users, obj{"username": u.Username, "password": u.Password})
			}
			in["users"] = users
		}
		ins = append(ins, in)
	}
	for _, w := range c.r.ListenerWarnings() {
		c.warn("%s", w)
	}
	return ins, nil
}

// limits are the listeners' speed limits by inbound tag (core.KeyLimits),
// in bytes per second; none for a core that cannot read them (NoLimits),
// with a warning.
func (c *compiler) limits() map[string]core.Limit {
	out := map[string]core.Limit{}
	for _, l := range c.r.Listeners {
		if !l.Limit.Any() {
			continue
		}
		if c.opt.NoLimits {
			c.warn("listener %s: speed limit not applied: the Linker Helper is older than this Linker; update it (Update now on Home, or linker helper update)", l.Name)
			continue
		}
		down, up := l.Limit.Bytes()
		out[profile.ListenerTag(l.Name)] = core.Limit{Down: down, Up: up}
	}
	return out
}

// inboundsWith are the tags of the inbounds IN-PORT or IN-TYPE match:
// those listening on a port within lo..hi, or of a type.
func (c *compiler) inboundsWith(match func(typ string, port int) bool) []string {
	var tags []string
	add := func(tag, typ, addr string) {
		if addr == "" {
			return
		}
		_, ps, err := net.SplitHostPort(addr)
		if err != nil {
			return
		}
		var port int
		fmt.Sscan(ps, &port)
		if match(typ, port) {
			tags = append(tags, tag)
			tags = append(tags, c.lanTags[tag]...)
		}
	}
	add(TagMixedIn, profile.ListenerMixed, c.r.Listen)
	add(TagSOCKSIn, profile.ListenerSOCKS, c.r.SOCKSListen)
	add(TagHTTPIn, profile.ListenerHTTP, c.r.HTTPListen)
	if c.hasBrowserIn {
		add(TagBrowserIn, profile.ListenerMixed, c.r.BrowserListen)
	}
	for _, l := range c.r.Listeners {
		add(profile.ListenerTag(l.Name), l.Type, l.Listen)
	}
	if c.r.TUN && match(profile.InTypeTUN, -1) {
		tags = append(tags, TagTUNIn)
	}
	return tags
}

// inboundMatcher is the route condition of IN-NAME, IN-PORT and IN-TYPE.
func (c *compiler) inboundMatcher(rule profile.Rule) obj {
	var tags []string
	switch rule.Type {
	case profile.RuleInboundName:
		if !c.mobile() {
			tags = []string{profile.ListenerTag(rule.Value)}
		}
	case profile.RuleInboundPort:
		lo, hi, _ := profile.PortRange(rule.Value)
		if !c.mobile() {
			tags = c.inboundsWith(func(_ string, port int) bool { return port >= lo && port <= hi })
		}
	case profile.RuleInboundType:
		if !c.mobile() {
			tags = c.inboundsWith(func(typ string, _ int) bool { return typ == rule.Value })
		} else if rule.Value == profile.InTypeTUN {
			tags = []string{TagTUNIn}
		}
	}
	if len(tags) == 0 {
		if !c.mobile() {
			c.warnOnce("in-"+rule.Type+rule.Value, "%s,%s: no local port matches; the rule never matches", rule.Type, rule.Value)
		}
		return obj{"domain": neverDomain}
	}
	return obj{"inbound": tags}
}

// dnsRules are the rules the DNS section reads (names sent direct, IP
// rules under Fake IP): the main rules and, in place of each SUB-RULE,
// its table's rules. Listeners' tables are left out: their connections
// come from local programs, which never see Fake IP answers.
func (c *compiler) dnsRules() []profile.Rule {
	var out []profile.Rule
	var add func(rules []profile.Rule)
	add = func(rules []profile.Rule) {
		for _, rule := range rules {
			if rule.Type == profile.RuleSubRule {
				add(c.r.SubRules[rule.Sub])
				continue
			}
			out = append(out, rule)
		}
	}
	add(c.r.Rules)
	return out
}
