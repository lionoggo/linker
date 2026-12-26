package profile

import (
	"fmt"
	"maps"
	"net/netip"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/chenhg5/linker/internal/node"
)

// Override is a set of the person's own changes kept apart from what a
// subscription or an imported configuration brings (docs/profile.md,
// "Overrides"): node fixes that survive subscription updates, and group
// and rule edits that survive a Clash or Surge import. Declarative only.
type Override struct {
	// Name is unique among overrides; errors and the app use it.
	Name string `yaml:"name" json:"name"`
	// Scope is "all" or "subscription:<name>".
	Scope string `yaml:"scope" json:"scope"`
	// Enabled: nil means on.
	Enabled *bool           `yaml:"enabled,omitempty" json:"enabled,omitempty"`
	Nodes   *OverrideNodes  `yaml:"nodes,omitempty" json:"nodes,omitempty"`
	Groups  *OverrideGroups `yaml:"groups,omitempty" json:"groups,omitempty"`
	Rules   *OverrideRules  `yaml:"rules,omitempty" json:"rules,omitempty"`
}

// OverrideNodes changes the nodes in scope: Remove (regular expressions on
// the final names), then Patch, then Add.
type OverrideNodes struct {
	Remove []string     `yaml:"remove,omitempty" json:"remove,omitempty"`
	Patch  []NodePatch  `yaml:"patch,omitempty" json:"patch,omitempty"`
	Add    []ProxyEntry `yaml:"add,omitempty" json:"add,omitempty"`
	// Via chains the nodes Add adds (by name) through another node or
	// group, as the profile's via does; patches never see added nodes.
	Via map[string]string `yaml:"via,omitempty" json:"via,omitempty"`
}

// NodePatch sets non-secret fields of the nodes whose names match Match,
// and optionally sends them via another node or group.
type NodePatch struct {
	Match string         `yaml:"match" json:"match"`
	Set   map[string]any `yaml:"set,omitempty" json:"set,omitempty"`
	Via   string         `yaml:"via,omitempty" json:"via,omitempty"`
	// Servers are the servers its transport.headers values (which may
	// carry a token) were saved for: other nodes the match reaches later,
	// from an import or a subscription update, do not get them. Linker
	// sets it when the patch is saved; nil sends them to every match.
	Servers ServerList `yaml:"servers,omitempty" json:"servers,omitzero"`
}

// ServerList is a list of servers where nil (all) and empty (none) differ:
// an empty list is written out.
type ServerList []string

// IsZero: only nil is left out when written.
func (l ServerList) IsZero() bool { return l == nil }

// HeaderKey names a patch in Resolved.HeaderReach.
func HeaderKey(override, match string) string { return override + "\x00" + match }

// OverrideGroups changes groups: Delete, then Members, then Prepend (before
// the profile's groups) and Append (after them).
type OverrideGroups struct {
	Prepend []Group              `yaml:"prepend,omitempty" json:"prepend,omitempty"`
	Append  []Group              `yaml:"append,omitempty" json:"append,omitempty"`
	Delete  []string             `yaml:"delete,omitempty" json:"delete,omitempty"`
	Members map[string]MemberOps `yaml:"members,omitempty" json:"members,omitempty"`
}

// MemberOps changes one group's members.
type MemberOps struct {
	Prepend []string `yaml:"prepend,omitempty" json:"prepend,omitempty"`
	Append  []string `yaml:"append,omitempty" json:"append,omitempty"`
	Delete  []string `yaml:"delete,omitempty" json:"delete,omitempty"`
}

// OverrideRules changes rules: Prepend goes after the device rules and
// before the profile's own, Delete removes profile rules (whole lines,
// normalised), Append goes before the final MATCH.
type OverrideRules struct {
	Prepend []string `yaml:"prepend,omitempty" json:"prepend,omitempty"`
	Append  []string `yaml:"append,omitempty" json:"append,omitempty"`
	Delete  []string `yaml:"delete,omitempty" json:"delete,omitempty"`
}

// Scopes.
const (
	OverrideScopeAll = "all"
	// OverrideScopeSubscription prefixes a subscription's name.
	OverrideScopeSubscription = "subscription:"
)

// Limits: overrides are matched against every node on every resolve.
const (
	MaxOverrides          = 50
	MaxOverrideOperations = 1000 // list items across one override
	MaxOverridePattern    = 512  // bytes in one regular expression
)

// Override reason codes (errors and warnings).
const (
	OverrideTooLarge         = "override.too_large"
	OverrideInvalid          = "override.invalid"
	OverrideMainGroup        = "override.main_group"
	OverrideGroupExists      = "override.group_exists"
	OverrideScopeMissing     = "override.scope_missing"
	OverrideNoMatch          = "override.no_match"
	OverrideFieldUnsupported = "override.field_unsupported"
	OverrideInsecure         = "override.insecure"       // a patch turns off certificate checks
	OverrideNameTaken        = "override.name_taken"     // a node an override adds has a name a subscription node now has
	OverrideHeaderSkipped    = "override.header_skipped" // a node on a server a patch's headers were not saved for does not get them
	OverrideViaPlaintext     = "override.via_plaintext"  // a patch sends a node whose credentials travel unencrypted via another node
)

// OverrideError is an override problem that stops the profile from being
// saved or used.
type OverrideError struct {
	Override string
	Code     string
	Msg      string
}

func (e *OverrideError) Error() string { return fmt.Sprintf("override %q: %s", e.Override, e.Msg) }

// OverrideWarning is an override problem that does not stop the profile:
// an operation that matches nothing now, a scope whose subscription is
// gone, a field a node's protocol does not use, a security change.
type OverrideWarning struct {
	Override string `json:"override"`
	Code     string `json:"code"`
	Text     string `json:"text"`
	Node     string `json:"node,omitempty"`
}

// On says whether the override is switched on.
func (o Override) On() bool { return o.Enabled == nil || *o.Enabled }

// Subscription is the subscription a scope names, "" for all.
func (o Override) Subscription() string {
	return strings.TrimPrefix(o.Scope, OverrideScopeSubscription)
}

func (o Override) operations() int {
	n := 0
	if o.Nodes != nil {
		n += len(o.Nodes.Remove) + len(o.Nodes.Patch) + len(o.Nodes.Add) + len(o.Nodes.Via)
		for _, p := range o.Nodes.Patch {
			n += len(p.Set)
		}
	}
	if o.Groups != nil {
		n += len(o.Groups.Prepend) + len(o.Groups.Append) + len(o.Groups.Delete)
		for _, m := range o.Groups.Members {
			n += 1 + len(m.Prepend) + len(m.Append) + len(m.Delete)
		}
	}
	if o.Rules != nil {
		n += len(o.Rules.Prepend) + len(o.Rules.Append) + len(o.Rules.Delete)
	}
	return n
}

// patchFields are the node fields a patch may set: non-secret tuning,
// named as in proxies:. The value says which protocols use the field
// (nil: any node with TLS or a transport, checked when applied).
var patchFields = map[string][]string{
	"tls.sni":                     nil,
	"tls.insecure":                nil,
	"tls.alpn":                    nil,
	"tls.fingerprint":             nil,
	"transport.host":              nil,
	"transport.path":              nil,
	"transport.headers":           nil,
	"up_mbps":                     {node.TypeHysteria2, node.TypeHysteria},
	"down_mbps":                   {node.TypeHysteria2, node.TypeHysteria},
	"ports":                       {node.TypeHysteria2, node.TypeHysteria},
	"hop_interval":                {node.TypeHysteria2, node.TypeHysteria},
	"congestion":                  {node.TypeTUIC},
	"udp_relay_mode":              {node.TypeTUIC},
	"zero_rtt":                    {node.TypeTUIC},
	"heartbeat":                   {node.TypeTUIC},
	"security":                    {node.TypeVMess},
	"idle_session_check_interval": {node.TypeAnyTLS},
	"idle_session_timeout":        {node.TypeAnyTLS},
	"min_idle_session":            {node.TypeAnyTLS},
}

// vmessCiphers are the VMess ciphers the core knows, for a patch's
// security.
var vmessCiphers = []string{"auto", "aes-128-gcm", "chacha20-poly1305", "aes-128-cfb", "none", "zero"}

// secretFields are refused by name with a clearer message than "unknown".
var secretFields = []string{"password", "uuid", "private_key", "private_key_passphrase", "obfs_password",
	"pre_shared_key", "header_protection_key", "server", "port", "username", "method", "type", "name"}

// PatchFields lists the fields a node patch may set, sorted.
func PatchFields() []string {
	var out []string
	for k := range patchFields {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

func asString(v any) (string, bool) { s, ok := v.(string); return s, ok }

func asBool(v any) (bool, bool) { b, ok := v.(bool); return b, ok }

func asInt(v any) (int, bool) {
	switch x := v.(type) {
	case int:
		return x, true
	case int64:
		return int(x), true
	case uint64:
		return int(x), true
	case float64:
		if x == float64(int(x)) {
			return int(x), true
		}
	}
	return 0, false
}

func asStrings(v any) ([]string, bool) {
	switch x := v.(type) {
	case []string:
		return x, true
	case []any:
		out := make([]string, 0, len(x))
		for _, e := range x {
			s, ok := e.(string)
			if !ok {
				return nil, false
			}
			out = append(out, s)
		}
		return out, true
	}
	return nil, false
}

func asStringMap(v any) (map[string]string, bool) {
	out := map[string]string{}
	switch x := v.(type) {
	case map[string]string:
		return x, true
	case map[string]any:
		for k, e := range x {
			s, ok := e.(string)
			if !ok {
				return nil, false
			}
			out[k] = s
		}
		return out, true
	}
	return nil, false
}

// checkPatchValue checks a value's type for key.
func checkPatchValue(key string, v any) error {
	ok := false
	switch key {
	case "tls.insecure", "zero_rtt":
		_, ok = asBool(v)
	case "up_mbps", "down_mbps", "min_idle_session":
		var n int
		n, ok = asInt(v)
		ok = ok && n >= 0
	case "tls.alpn", "ports":
		_, ok = asStrings(v)
	case "transport.headers":
		_, ok = asStringMap(v)
	case "tls.fingerprint":
		var s string
		if s, ok = asString(v); ok && s != "" && !slices.Contains(node.Fingerprints, s) {
			return fmt.Errorf("tls.fingerprint %q: want one of %s", s, strings.Join(node.Fingerprints, ", "))
		}
	case "security":
		var s string
		if s, ok = asString(v); ok && !slices.Contains(vmessCiphers, s) {
			return fmt.Errorf("security %q: want one of %s", s, strings.Join(vmessCiphers, ", "))
		}
	default:
		_, ok = asString(v)
	}
	if !ok {
		return fmt.Errorf("%s: wrong type of value (%T)", key, v)
	}
	return nil
}

// applyPatch sets fields on n; it returns the fields n's protocol does
// not use (skipped).
func applyPatch(n *node.Node, set map[string]any) (skipped []string) {
	for _, key := range slices.Sorted(maps.Keys(set)) {
		v := set[key]
		if types := patchFields[key]; types != nil && !slices.Contains(types, n.Type) {
			skipped = append(skipped, key)
			continue
		}
		if strings.HasPrefix(key, "tls.") {
			if n.TLS == nil {
				skipped = append(skipped, key)
				continue
			}
			t := *n.TLS
			switch key {
			case "tls.sni":
				t.SNI, _ = asString(v)
			case "tls.insecure":
				t.Insecure, _ = asBool(v)
			case "tls.alpn":
				a, _ := asStrings(v)
				t.ALPN = slices.Clone(a)
			case "tls.fingerprint":
				t.Fingerprint, _ = asString(v)
			}
			n.TLS = &t
			continue
		}
		if strings.HasPrefix(key, "transport.") {
			if n.Transport == nil {
				skipped = append(skipped, key)
				continue
			}
			t := *n.Transport
			switch key {
			case "transport.host":
				t.Host, _ = asString(v)
			case "transport.path":
				t.Path, _ = asString(v)
			case "transport.headers":
				h, _ := asStringMap(v)
				t.Headers = maps.Clone(h)
			}
			n.Transport = &t
			continue
		}
		switch key {
		case "up_mbps":
			n.UpMbps, _ = asInt(v)
		case "down_mbps":
			n.DownMbps, _ = asInt(v)
		case "ports":
			ps, _ := asStrings(v)
			n.Ports = slices.Clone(ps)
		case "hop_interval":
			n.HopInterval, _ = asString(v)
		case "congestion":
			n.Congestion, _ = asString(v)
		case "udp_relay_mode":
			n.UDPRelayMode, _ = asString(v)
		case "zero_rtt":
			n.ZeroRTT, _ = asBool(v)
		case "heartbeat":
			n.Heartbeat, _ = asString(v)
		case "security":
			n.Security, _ = asString(v)
		case "idle_session_check_interval":
			n.IdleSessionCheckInterval, _ = asString(v)
		case "idle_session_timeout":
			n.IdleSessionTimeout, _ = asString(v)
		case "min_idle_session":
			n.MinIdleSession, _ = asInt(v)
		}
	}
	return skipped
}

// CheckOverrides is checkOverrides, for callers that apply the overrides'
// routes themselves (WithOverrideRoutes) before resolving.
func (p *Profile) CheckOverrides() []error { return p.checkOverrides() }

// checkOverrides checks what can be checked without the nodes: names,
// scopes, limits, patterns, patch fields and values, rule syntax, and
// that no prepended group is a select group (it would become the main
// group).
func (p *Profile) checkOverrides() []error {
	var errs []error
	bad := func(o, code, format string, a ...any) {
		errs = append(errs, &OverrideError{Override: o, Code: code, Msg: fmt.Sprintf(format, a...)})
	}
	if len(p.Overrides) > MaxOverrides {
		bad("", OverrideTooLarge, "%d overrides, at most %d", len(p.Overrides), MaxOverrides)
		return errs
	}
	seen := map[string]bool{}
	pattern := func(o, what, re string) {
		if len(re) > MaxOverridePattern {
			bad(o, OverrideTooLarge, "%s: pattern of %d bytes, at most %d", what, len(re), MaxOverridePattern)
			return
		}
		if _, err := regexp.Compile(re); err != nil {
			bad(o, OverrideInvalid, "%s %q: %v", what, re, err)
		}
	}
	rule := func(o, what, line string) {
		r, err := ParseRule(line)
		switch {
		case err != nil:
			bad(o, OverrideInvalid, "%s %q: %v", what, line, err)
		case r.Type == RuleMatch:
			bad(o, OverrideInvalid, "%s %q: the final MATCH rule cannot be changed by an override", what, line)
		}
	}
	for _, o := range p.Overrides {
		switch {
		case o.Name == "":
			bad("", OverrideInvalid, "an override needs a name")
			continue
		case len(o.Name) > 64:
			bad(o.Name, OverrideInvalid, "name longer than 64 bytes")
		case seen[o.Name]:
			bad(o.Name, OverrideInvalid, "name used twice")
		}
		seen[o.Name] = true
		if o.Scope != OverrideScopeAll && (!strings.HasPrefix(o.Scope, OverrideScopeSubscription) || o.Subscription() == "") {
			bad(o.Name, OverrideInvalid, "scope %q: want all or subscription:<name>", o.Scope)
		}
		if n := o.operations(); n > MaxOverrideOperations {
			bad(o.Name, OverrideTooLarge, "%d operations, at most %d", n, MaxOverrideOperations)
			continue
		}
		if ns := o.Nodes; ns != nil {
			for _, re := range ns.Remove {
				pattern(o.Name, "nodes.remove", re)
			}
			for i, pt := range ns.Patch {
				pattern(o.Name, fmt.Sprintf("nodes.patch[%d].match", i), pt.Match)
				if len(pt.Set) == 0 && pt.Via == "" {
					bad(o.Name, OverrideInvalid, "nodes.patch[%d]: nothing to set", i)
				}
				for _, k := range slices.Sorted(maps.Keys(pt.Set)) {
					if _, ok := patchFields[k]; !ok {
						if slices.Contains(secretFields, strings.ToLower(k)) {
							bad(o.Name, OverrideInvalid, "nodes.patch[%d]: %s cannot be changed by an override (secrets, the server and the protocol come from the subscription)", i, k)
						} else {
							bad(o.Name, OverrideInvalid, "nodes.patch[%d]: unknown field %q (fields: %s)", i, k, strings.Join(PatchFields(), ", "))
						}
						continue
					}
					if err := checkPatchValue(k, pt.Set[k]); err != nil {
						bad(o.Name, OverrideInvalid, "nodes.patch[%d]: %v", i, err)
					}
				}
				if pt.Via == PolicyDirect || pt.Via == PolicyReject {
					bad(o.Name, OverrideInvalid, "nodes.patch[%d].via: %s is not a proxy", i, pt.Via)
				}
			}
			added := map[string]bool{}
			for _, e := range ns.Add {
				if n, err := e.Resolve(); err == nil {
					added[n.Name] = true
				}
			}
			for _, name := range slices.Sorted(maps.Keys(ns.Via)) {
				switch v := ns.Via[name]; {
				case !added[name]:
					bad(o.Name, OverrideInvalid, "nodes.via %q: not a node this override adds", name)
				case v == "" || v == PolicyDirect || v == PolicyReject:
					bad(o.Name, OverrideInvalid, "nodes.via %q: %q is not a proxy", name, v)
				}
			}
		}
		if gs := o.Groups; gs != nil {
			if main := p.MainGroup(); main != "" && slices.Contains(gs.Delete, main) {
				bad(o.Name, OverrideMainGroup, "groups.delete %q: the main group cannot be deleted or replaced by an override; change its members instead", main)
			}
			for _, g := range gs.Prepend {
				if g.Type == GroupSelect {
					bad(o.Name, OverrideMainGroup, "groups.prepend %q: a select group put first would become the main group; append it instead", g.Name)
				}
			}
		}
		if rs := o.Rules; rs != nil {
			for _, l := range rs.Prepend {
				rule(o.Name, "rules.prepend", l)
			}
			for _, l := range rs.Append {
				rule(o.Name, "rules.append", l)
			}
			for _, l := range rs.Delete {
				rule(o.Name, "rules.delete", l)
			}
		}
	}
	return errs
}

// activeOverrides are the overrides that apply: switched on, with a scope
// that exists. Overrides for a missing subscription are reported.
func (p *Profile) activeOverrides(warn func(OverrideWarning)) []Override {
	subs := map[string]bool{}
	for _, s := range p.Subscriptions {
		subs[s.Name] = true
	}
	var out []Override
	for _, o := range p.Overrides {
		if !o.On() {
			continue
		}
		if o.Scope != OverrideScopeAll && !subs[o.Subscription()] {
			warn(OverrideWarning{Override: o.Name, Code: OverrideScopeMissing,
				Text: fmt.Sprintf("no subscription %q: the override waits until there is one", o.Subscription())})
			continue
		}
		out = append(out, o)
	}
	return out
}

// RuleKey is a rule line normalised for comparison: type in upper case
// (aliases resolved), parts trimmed, the policy and no-resolve as parsed.
// Lines that do not parse compare as trimmed text.
func RuleKey(line string) string {
	r, err := ParseRule(line)
	if err != nil || r.Value == "" && r.Type != RuleMatch {
		parts := strings.Split(line, ",")
		for i := range parts {
			parts[i] = strings.TrimSpace(parts[i])
		}
		return strings.Join(parts, ",")
	}
	if r.Type == RuleMatch {
		return RuleMatch + "," + r.Policy
	}
	k := r.Type + "," + r.Value + "," + r.Policy
	if r.NoResolve {
		k += ",no-resolve"
	}
	return k
}

// IsDeviceRule is a rule for one device: SRC-IP-CIDR of a single address.
// Device rules always come first.
func IsDeviceRule(r Rule) bool {
	if r.Type == RuleSrcMAC {
		return true
	}
	if r.Type != RuleSrcIPCIDR {
		return false
	}
	pf, err := netip.ParsePrefix(r.Value)
	return err == nil && pf.Bits() == pf.Addr().BitLen()
}

// deviceRun is the number of device rules at the start of rules.
func deviceRun(rules []string) int {
	for i, line := range rules {
		r, err := ParseRule(line)
		if err != nil || !IsDeviceRule(r) {
			return i
		}
	}
	return len(rules)
}

// OverrideOwner says which override a rule line or group came from.
type OverrideOwner struct {
	Rules  map[int]string    // index in the resulting rules -> override name
	Groups map[string]string // group name -> override name
	// Clashes are groups an override would add under a name a group
	// already has: left out, and an error when resolving.
	Clashes []OverrideWarning
	// Origin maps each resulting rule to its index in the profile's own
	// rules, -1 for a rule an override added.
	Origin []int
	// Removed maps the index of each of the profile's own rules an
	// override deleted to that override (the first that deleted it).
	Removed map[int]string
}

// WithOverrideRoutes returns a copy of p with the active overrides' group
// and rule operations applied, those operations removed from its
// overrides (so resolving it does not apply them again) and the node
// operations kept. Callers that lay other rules over the profile (device,
// temporary and module rules) call it first, so those come before the
// overrides' rules. It does not change p.
func (p *Profile) WithOverrideRoutes() (*Profile, OverrideOwner, []OverrideWarning) {
	owner := OverrideOwner{Rules: map[int]string{}, Groups: map[string]string{}, Removed: map[int]string{}}
	var warns []OverrideWarning
	if !p.hasRouteOverrides() {
		return p, owner, nil
	}
	cp := p.Clone()
	warn := func(w OverrideWarning) { warns = append(warns, w) }
	active := cp.activeOverrides(warn)

	// Groups: delete, members, then prepend and append.
	var pre, post []Group
	for _, o := range active {
		gs := o.Groups
		if gs == nil {
			continue
		}
		for _, name := range gs.Delete {
			i := slices.IndexFunc(cp.Groups, func(g Group) bool { return g.Name == name })
			if i < 0 {
				warn(OverrideWarning{Override: o.Name, Code: OverrideNoMatch, Text: fmt.Sprintf("groups.delete: no group %q", name)})
				continue
			}
			cp.Groups = slices.Delete(cp.Groups, i, i+1)
		}
		for _, name := range slices.Sorted(maps.Keys(gs.Members)) {
			ops := gs.Members[name]
			i := slices.IndexFunc(cp.Groups, func(g Group) bool { return g.Name == name })
			if i < 0 {
				warn(OverrideWarning{Override: o.Name, Code: OverrideNoMatch, Text: fmt.Sprintf("groups.members: no group %q", name)})
				continue
			}
			g := &cp.Groups[i]
			for _, m := range ops.Delete {
				j := slices.Index(g.Proxies, m)
				if j < 0 {
					warn(OverrideWarning{Override: o.Name, Code: OverrideNoMatch, Text: fmt.Sprintf("groups.members %q: no member %q", name, m)})
					continue
				}
				g.Proxies = slices.Delete(g.Proxies, j, j+1)
			}
			g.Proxies = append(slices.Clone(ops.Prepend), g.Proxies...)
			g.Proxies = append(g.Proxies, ops.Append...)
		}
		have := func(name string) bool {
			return slices.ContainsFunc(cp.Groups, func(g Group) bool { return g.Name == name }) ||
				slices.ContainsFunc(pre, func(g Group) bool { return g.Name == name }) ||
				slices.ContainsFunc(post, func(g Group) bool { return g.Name == name })
		}
		add := func(dst *[]Group, list []Group) {
			for _, g := range list {
				if have(g.Name) {
					owner.Clashes = append(owner.Clashes, OverrideWarning{Override: o.Name, Code: OverrideGroupExists,
						Text: fmt.Sprintf("group %q: a group by that name already exists; delete it in the same override first", g.Name)})
					continue
				}
				*dst = append(*dst, g)
				owner.Groups[g.Name] = o.Name
			}
		}
		add(&pre, gs.Prepend)
		add(&post, gs.Append)
	}
	cp.Groups = append(append(pre, cp.Groups...), post...)

	// Rules: delete from the profile's own, then prepend after the device
	// rules and append before the final MATCH.
	origin := make([]int, len(cp.Rules))
	for i := range origin {
		origin[i] = i
	}
	var add, tail []string
	var addOwner, tailOwner []string
	for _, o := range active {
		rs := o.Rules
		if rs == nil {
			continue
		}
		for _, d := range rs.Delete {
			k := RuleKey(d)
			before := len(cp.Rules)
			var keptRules []string
			var keptOrigin []int
			for i, l := range cp.Rules {
				if RuleKey(l) != k {
					keptRules = append(keptRules, l)
					keptOrigin = append(keptOrigin, origin[i])
				} else {
					owner.Removed[origin[i]] = o.Name
				}
			}
			cp.Rules, origin = keptRules, keptOrigin
			if len(cp.Rules) == before {
				warn(OverrideWarning{Override: o.Name, Code: OverrideNoMatch, Text: fmt.Sprintf("rules.delete: no rule %q", d)})
			}
		}
		for _, l := range rs.Prepend {
			add = append(add, l)
			addOwner = append(addOwner, o.Name)
		}
		for _, l := range rs.Append {
			tail = append(tail, l)
			tailOwner = append(tailOwner, o.Name)
		}
	}
	minus := func(n int) []int {
		out := make([]int, n)
		for i := range out {
			out[i] = -1
		}
		return out
	}
	at := deviceRun(cp.Rules)
	cp.Rules = slices.Insert(cp.Rules, at, add...)
	origin = slices.Insert(origin, at, minus(len(add))...)
	end := len(cp.Rules)
	if end > 0 {
		if r, err := ParseRule(cp.Rules[end-1]); err == nil && r.Type == RuleMatch {
			end--
		}
	}
	cp.Rules = slices.Insert(cp.Rules, end, tail...)
	origin = slices.Insert(origin, end, minus(len(tail))...)
	owner.Origin = origin
	for i, o := range addOwner {
		owner.Rules[at+i] = o
	}
	for i, o := range tailOwner {
		owner.Rules[end+i] = o
	}

	// What is applied is not applied again.
	for i := range cp.Overrides {
		cp.Overrides[i].Groups, cp.Overrides[i].Rules = nil, nil
	}
	return cp, owner, warns
}

func (p *Profile) hasRouteOverrides() bool {
	for _, o := range p.Overrides {
		if o.Groups != nil || o.Rules != nil {
			return true
		}
	}
	return false
}

// nodeOverrides applies the active overrides' node operations while the
// profile is resolved.
type nodeOverrides struct {
	active  []Override
	removes map[string][]*regexp.Regexp // override -> compiled remove patterns
	patches map[string][]*regexp.Regexp // override -> compiled patch patterns
	matched map[string]bool             // "override\x00what" -> matched a node
	reach   map[string]map[string]bool  // HeaderKey -> servers of the nodes a header patch matches
	warn    func(OverrideWarning)
}

func newNodeOverrides(active []Override, warn func(OverrideWarning)) *nodeOverrides {
	no := &nodeOverrides{active: active, removes: map[string][]*regexp.Regexp{}, patches: map[string][]*regexp.Regexp{},
		matched: map[string]bool{}, reach: map[string]map[string]bool{}, warn: warn}
	for _, o := range active {
		if o.Nodes == nil {
			continue
		}
		for _, re := range o.Nodes.Remove {
			no.removes[o.Name] = append(no.removes[o.Name], regexp.MustCompile(re)) // checked by checkOverrides
		}
		for _, pt := range o.Nodes.Patch {
			no.patches[o.Name] = append(no.patches[o.Name], regexp.MustCompile(pt.Match))
		}
	}
	return no
}

// NodeChange is an override that changed a node: the fields its patches
// changed (names only, never values), "via" when one sent it via another
// node or group.
type NodeChange struct {
	Override string   `json:"override"`
	Fields   []string `json:"fields"`
}

// NodeMark says which overrides added or changed a node.
type NodeMark struct {
	// Added is the override that added the node, "" for none.
	Added string
	// Changed are the overrides whose patches changed it, in order.
	Changed []NodeChange
}

// apply runs the remove and patch operations of the overrides in scope
// for a node of source ("" for the profile's own nodes, else the
// subscription's name). It reports whether the node stays, the via a
// patch gives it and the overrides that changed it (the caller records
// both under the node's final name).
func (no *nodeOverrides) apply(n *node.Node, source string) (keep bool, via string, changed []NodeChange) {
	for _, o := range no.active {
		if o.Nodes == nil || (o.Scope != OverrideScopeAll && o.Subscription() != source) {
			continue
		}
		for i, re := range no.removes[o.Name] {
			if re.MatchString(n.Name) {
				no.matched[o.Name+"\x00r"+o.Nodes.Remove[i]] = true
				return false, "", nil
			}
		}
		for i, re := range no.patches[o.Name] {
			if !re.MatchString(n.Name) {
				continue
			}
			pt := o.Nodes.Patch[i]
			no.matched[o.Name+"\x00p"+pt.Match] = true
			set := pt.Set
			if _, ok := set[headersField]; ok {
				key, srv := HeaderKey(o.Name, pt.Match), ServerKey(n.Server)
				if no.reach[key] == nil {
					no.reach[key] = map[string]bool{}
				}
				no.reach[key][srv] = true
				if pt.Servers != nil && !slices.Contains(pt.Servers, srv) {
					set = maps.Clone(set)
					delete(set, headersField)
					no.warn(OverrideWarning{Override: o.Name, Code: OverrideHeaderSkipped, Node: n.Name,
						Text: "transport.headers: saved for other servers, so not sent to this node; give the values again to include it"})
				}
			}
			// Field by field, to tell what a patch changed from what it
			// set to the value the node already had.
			var fields []string
			for _, k := range slices.Sorted(maps.Keys(set)) {
				before := *n
				if skipped := applyPatch(n, map[string]any{k: set[k]}); len(skipped) > 0 {
					no.warn(OverrideWarning{Override: o.Name, Code: OverrideFieldUnsupported, Node: n.Name,
						Text: fmt.Sprintf("%s: not used by %s nodes; skipped", k, n.Type)})
					continue
				}
				if !reflect.DeepEqual(before, *n) {
					fields = append(fields, k)
				}
			}
			if b, ok := asBool(pt.Set["tls.insecure"]); ok && b && n.TLS != nil {
				no.warn(OverrideWarning{Override: o.Name, Code: OverrideInsecure, Node: n.Name,
					Text: "skips certificate checks: anyone on the path can pose as the server"})
			}
			if pt.Via != "" {
				via = pt.Via
				fields = append(fields, "via")
				if plaintextCredentials(*n) {
					no.warn(OverrideWarning{Override: o.Name, Code: OverrideViaPlaintext, Node: n.Name,
						Text: fmt.Sprintf("its credentials go through %s unencrypted: whoever runs %s can read them", pt.Via, pt.Via)})
				}
			}
			if len(fields) > 0 {
				changed = addChange(changed, o.Name, fields)
			}
		}
	}
	return true, via, changed
}

// addChange adds fields to override's entry in changed (one entry per
// override, fields sorted and once each).
func addChange(changed []NodeChange, override string, fields []string) []NodeChange {
	i := slices.IndexFunc(changed, func(c NodeChange) bool { return c.Override == override })
	if i < 0 {
		changed = append(changed, NodeChange{Override: override})
		i = len(changed) - 1
	}
	for _, f := range fields {
		if !slices.Contains(changed[i].Fields, f) {
			changed[i].Fields = append(changed[i].Fields, f)
		}
	}
	slices.Sort(changed[i].Fields)
	return changed
}

// headerReach is, for each header patch that matched, the servers of the
// nodes it matched (sorted).
func (no *nodeOverrides) headerReach() map[string][]string {
	out := map[string][]string{}
	for k, m := range no.reach {
		out[k] = slices.Sorted(maps.Keys(m))
	}
	return out
}

// plaintextCredentials says whether n sends its username or password
// unencrypted: SOCKS always, HTTP without TLS.
func plaintextCredentials(n node.Node) bool {
	if n.Username == "" && n.Password == "" {
		return false
	}
	switch n.Type {
	case node.TypeSOCKS:
		return true
	case node.TypeHTTP:
		return n.TLS == nil || !n.TLS.Enabled
	}
	return false
}

// headersField is the patch field whose values may carry credentials.
const headersField = "transport.headers"

// ServerKey is how a server is compared for Servers.
func ServerKey(server string) string { return strings.ToLower(strings.TrimSuffix(server, ".")) }

// unmatched reports remove and patch patterns that matched no node.
func (no *nodeOverrides) unmatched() {
	for _, o := range no.active {
		if o.Nodes == nil {
			continue
		}
		for _, re := range o.Nodes.Remove {
			if !no.matched[o.Name+"\x00r"+re] {
				no.warn(OverrideWarning{Override: o.Name, Code: OverrideNoMatch, Text: fmt.Sprintf("nodes.remove %q: matches no node", re)})
			}
		}
		for _, pt := range o.Nodes.Patch {
			if !no.matched[o.Name+"\x00p"+pt.Match] {
				no.warn(OverrideWarning{Override: o.Name, Code: OverrideNoMatch, Text: fmt.Sprintf("nodes.patch %q: matches no node", pt.Match)})
			}
		}
	}
}

// adds are the nodes the overrides add for source ("" for scope all).
func (no *nodeOverrides) adds(source string) []struct {
	override string
	entry    ProxyEntry
	via      map[string]string
} {
	var out []struct {
		override string
		entry    ProxyEntry
		via      map[string]string
	}
	for _, o := range no.active {
		if o.Nodes == nil {
			continue
		}
		if (source == "" && o.Scope != OverrideScopeAll) || (source != "" && o.Subscription() != source) {
			continue
		}
		for _, e := range o.Nodes.Add {
			out = append(out, struct {
				override string
				entry    ProxyEntry
				via      map[string]string
			}{o.Name, e, o.Nodes.Via})
		}
	}
	return out
}
