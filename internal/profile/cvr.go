package profile

import (
	"bytes"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/chenhg5/linker/internal/node"
)

// CVR file kinds (docs/profile.md, "Importing Clash Verge Rev overrides").
const (
	CVRRules   = "rules"   // a rules sequence file
	CVRProxies = "proxies" // a proxies sequence file
	CVRGroups  = "groups"  // a proxy-groups sequence file
	CVRMerge   = "merge"   // a Merge file
)

// CVRKinds are the kinds CVRToOverride takes; "" guesses.
var CVRKinds = []string{CVRRules, CVRProxies, CVRGroups, CVRMerge}

// CVROptions say what a Clash Verge Rev file becomes.
type CVROptions struct {
	// Kind is one of CVRKinds, or "" to tell from the file.
	Kind string
	// Name and Scope of the override made.
	Name, Scope string
	// Main is the profile's main group: CVR puts the proxies a file adds
	// into the first select group, and so does the import.
	Main string
	// Known says whether rules and groups may name a policy (a node,
	// group, DIRECT or REJECT of the profile); nil takes every name.
	// Names the file adds itself are always known.
	Known func(string) bool
	// RuleSets are the rule sets the profile already has.
	RuleSets []string
}

// CVRImport is what a Clash Verge Rev file becomes: one override, the
// rule sets its added rules need, and every part that was not imported,
// with the reason.
type CVRImport struct {
	Override Override        `json:"override"`
	RuleSets []RuleSet       `json:"rule_sets,omitempty"`
	Skipped  []ImportWarning `json:"skipped,omitempty"`
	// UserAgent is a Merge file's global-ua: the User-Agent of the
	// subscriptions in its scope that have none of their own.
	UserAgent string `json:"user_agent,omitempty"`
}

// cvrMergeLists are the Merge keys older CVR files use to add to lists,
// with the sequence kind and key each one is.
var cvrMergeLists = map[string][2]string{
	"prepend-rules":        {CVRRules, "prepend"},
	"append-rules":         {CVRRules, "append"},
	"prepend-proxies":      {CVRProxies, "prepend"},
	"append-proxies":       {CVRProxies, "append"},
	"prepend-proxy-groups": {CVRGroups, "prepend"},
	"append-proxy-groups":  {CVRGroups, "append"},
}

// cvrSkipReason is why a Merge key is not imported.
func cvrSkipReason(key string) string {
	switch key {
	case "rules", "proxies", "proxy-groups":
		return "a Merge that replaces the whole list is a full configuration; import it with profile import-clash instead"
	case "dns", "hosts":
		return "DNS settings are this computer's; set them in Linker's DNS settings"
	case "port", "socks-port", "mixed-port", "redir-port", "tproxy-port", "allow-lan", "bind-address", "external-controller", "external-ui", "secret", "authentication":
		return "ports and listeners are this computer's settings"
	case "mode":
		return "the mode is chosen in the app"
	case "tun":
		return "enhanced mode is switched on in the app"
	case "proxy-providers":
		return "add proxy providers as subscriptions"
	}
	return "not used by Linker"
}

// CVRToOverride converts a Clash Verge Rev override file (a sequence file
// for rules, proxies or proxy groups, or a Merge file) into one Linker
// override. Parts Linker cannot use are listed in Skipped; an error means
// the file is not one of these.
func CVRToOverride(body []byte, opt CVROptions) (*CVRImport, error) {
	if looksLikeScript(body) {
		return nil, fmt.Errorf("this is a CVR Script; Linker does not run scripts")
	}
	var top map[string]any
	if err := yaml.Unmarshal(body, &top); err != nil {
		return nil, fmt.Errorf("not a CVR override file: %v", err)
	}
	if len(top) == 0 {
		return nil, fmt.Errorf("the file is empty")
	}
	kind := opt.Kind
	if kind == "proxy-groups" {
		kind = CVRGroups
	}
	if kind != "" && !slices.Contains(CVRKinds, kind) {
		return nil, fmt.Errorf("kind %q: want %s", opt.Kind, strings.Join(CVRKinds, ", "))
	}
	sequence := true
	for k := range top {
		if k != "prepend" && k != "append" && k != "delete" {
			sequence = false
		}
	}
	switch {
	case kind == "" && sequence:
		kind = guessSequence(top)
		if kind == "" {
			return nil, fmt.Errorf("cannot tell whether this sequence file is for rules, proxies or proxy groups; give the kind")
		}
	case kind == "":
		kind = CVRMerge
	case kind == CVRMerge && sequence:
		return nil, fmt.Errorf("this is a sequence file, not a Merge file; give its kind (rules, proxies or groups)")
	case kind != CVRMerge && !sequence:
		return nil, fmt.Errorf("a %s sequence file has only prepend, append and delete", kind)
	}
	c := &cvrConv{opt: opt, ov: Override{Name: opt.Name, Scope: opt.Scope}, added: map[string]bool{}, haveSets: map[string]bool{}}
	for _, n := range opt.RuleSets {
		c.haveSets[n] = true
	}
	if kind != CVRMerge {
		c.sequence(kind, top["prepend"], top["append"], top["delete"])
	} else {
		c.merge(top)
	}
	c.finish()
	return &CVRImport{Override: c.ov, RuleSets: c.sets, Skipped: c.skipped, UserAgent: c.ua}, nil
}

// looksLikeScript says whether body is a CVR Script (JavaScript) rather
// than YAML.
func looksLikeScript(body []byte) bool {
	for _, l := range bytes.Split(body, []byte("\n")) {
		l = bytes.TrimSpace(l)
		if len(l) == 0 || bytes.HasPrefix(l, []byte("//")) || bytes.HasPrefix(l, []byte("#")) {
			continue
		}
		for _, p := range []string{"function ", "async ", "const ", "let ", "var ", "module.exports", "export ", "/*", "'use strict'", "\"use strict\""} {
			if bytes.HasPrefix(l, []byte(p)) {
				return true
			}
		}
		return false
	}
	return false
}

// guessSequence tells a sequence file's kind from what it adds: rule
// lines, proxies (with a server) or groups (with members).
func guessSequence(top map[string]any) string {
	for _, k := range []string{"prepend", "append"} {
		for _, it := range anyList(top[k]) {
			switch v := it.(type) {
			case string:
				return CVRRules
			case map[string]any:
				if _, ok := v["server"]; ok {
					return CVRProxies
				}
				if _, ok := v["proxies"]; ok {
					return CVRGroups
				}
				if _, ok := v["use"]; ok {
					return CVRGroups
				}
			}
		}
	}
	for _, it := range anyList(top["delete"]) {
		if s, ok := it.(string); ok && strings.Contains(s, ",") {
			return CVRRules
		}
	}
	return ""
}

func anyList(v any) []any {
	l, _ := v.([]any)
	return l
}

type cvrConv struct {
	opt      CVROptions
	ov       Override
	added    map[string]bool // nodes and groups the file adds
	haveSets map[string]bool
	sets     []RuleSet
	pending  map[string]map[string]any // rule-providers of a Merge file, by name
	skipped  []ImportWarning
	ua       string      // a Merge file's global-ua
	rules    [3][]any    // prepend, append, delete: checked once every name is known
	dialers  [][2]string // added node, dialer-proxy: checked once every name is known
}

func (c *cvrConv) skip(item, format string, a ...any) {
	c.skipped = append(c.skipped, ImportWarning{Item: item, Reason: fmt.Sprintf(format, a...)})
}

func (c *cvrConv) known(name string) bool {
	return name == PolicyDirect || name == PolicyReject || c.added[name] || c.opt.Known == nil || c.opt.Known(name)
}

func (c *cvrConv) sequence(kind string, prepend, appnd, del any) {
	for i, v := range []any{prepend, appnd, del} {
		if v != nil && anyList(v) == nil {
			c.skip(kind+" "+[]string{"prepend", "append", "delete"}[i], "not a list")
		}
	}
	switch kind {
	case CVRRules:
		c.rules[0] = append(c.rules[0], anyList(prepend)...)
		c.rules[1] = append(c.rules[1], anyList(appnd)...)
		c.rules[2] = append(c.rules[2], anyList(del)...)
	case CVRProxies:
		c.proxies(anyList(prepend), true)
		c.proxies(anyList(appnd), false)
		for _, it := range anyList(del) {
			name := deleteName(it)
			if name == "" {
				c.skip("proxies delete", "want a proxy name")
				continue
			}
			c.nodes().Remove = append(c.nodes().Remove, "^"+regexp.QuoteMeta(name)+"$")
		}
	case CVRGroups:
		c.groups(anyList(prepend), true)
		c.groups(anyList(appnd), false)
		for _, it := range anyList(del) {
			name := deleteName(it)
			switch {
			case name == "":
				c.skip("proxy-groups delete", "want a group name")
			case name == c.opt.Main:
				c.skip("group "+name, "the main group cannot be deleted by an override; change its members instead")
			default:
				c.grps().Delete = append(c.grps().Delete, name)
			}
		}
	}
}

// deleteName is the name a delete entry names: a string, or a mapping
// with a name.
func deleteName(it any) string {
	switch v := it.(type) {
	case string:
		return strings.TrimSpace(v)
	case map[string]any:
		s, _ := v["name"].(string)
		return s
	}
	return ""
}

func (c *cvrConv) nodes() *OverrideNodes {
	if c.ov.Nodes == nil {
		c.ov.Nodes = &OverrideNodes{}
	}
	return c.ov.Nodes
}

func (c *cvrConv) grps() *OverrideGroups {
	if c.ov.Groups == nil {
		c.ov.Groups = &OverrideGroups{}
	}
	return c.ov.Groups
}

func (c *cvrConv) proxies(items []any, first bool) {
	var names []string
	for _, it := range items {
		m, ok := it.(map[string]any)
		if !ok {
			c.skip("proxy", "not a proxy")
			continue
		}
		n, err := node.FromClash(node.ClashProxy(m))
		if err != nil {
			c.skip("proxy "+fmt.Sprint(m["name"]), "%v", err)
			continue
		}
		if c.added[n.Name] {
			c.skip("proxy "+n.Name, "duplicate name")
			continue
		}
		if c.opt.Known != nil && c.opt.Known(n.Name) {
			c.skip("proxy "+n.Name, "a node or group by this name is already in the profile")
			continue
		}
		c.added[n.Name] = true
		c.nodes().Add = append(c.nodes().Add, ProxyEntry{Node: *n})
		names = append(names, n.Name)
		if d, _ := m["dialer-proxy"].(string); d != "" {
			c.dialers = append(c.dialers, [2]string{n.Name, normalizePolicy(d)})
		}
	}
	if len(names) == 0 {
		return
	}
	if c.opt.Main == "" {
		c.skip("proxies", "the profile has no select group to add them to (CVR adds them to the first one)")
		return
	}
	g := c.grps()
	if g.Members == nil {
		g.Members = map[string]MemberOps{}
	}
	ops := g.Members[c.opt.Main]
	if first {
		ops.Prepend = append(ops.Prepend, names...)
	} else {
		ops.Append = append(ops.Append, names...)
	}
	g.Members[c.opt.Main] = ops
}

func (c *cvrConv) groups(items []any, first bool) {
	type pending struct {
		g       Group
		members []string
	}
	var list []pending
	for _, it := range items {
		m, ok := it.(map[string]any)
		if !ok {
			c.skip("proxy group", "not a group")
			continue
		}
		g, warns := clashGroup(m)
		c.skipped = append(c.skipped, warns...)
		if g.Name == "" || g.Name == "<nil>" {
			c.skip("proxy group", "a group needs a name")
			continue
		}
		if c.added[g.Name] {
			c.skip("group "+g.Name, "duplicate name")
			continue
		}
		if c.opt.Known != nil && c.opt.Known(g.Name) {
			c.skip("group "+g.Name, "a group or node by this name is already in the profile; change that one's members instead")
			continue
		}
		c.added[g.Name] = true
		list = append(list, pending{g, stringList(m["proxies"])})
	}
	for _, p := range list {
		for _, mb := range p.members {
			mb = normalizePolicy(mb)
			if !c.known(mb) {
				c.skip("group "+p.g.Name, "member %q dropped (not in this profile)", mb)
				continue
			}
			p.g.Proxies = append(p.g.Proxies, mb)
		}
		gs := c.grps()
		// A select group put first would become the main group, which
		// an override cannot do: it goes after the profile's groups.
		if first && p.g.Type != GroupSelect {
			gs.Prepend = append(gs.Prepend, p.g)
			continue
		}
		if first {
			c.skip("group "+p.g.Name, "added after the profile's groups rather than before them, so the main group stays as it is")
		}
		gs.Append = append(gs.Append, p.g)
	}
}

func (c *cvrConv) merge(top map[string]any) {
	var other []string
	for k := range top {
		if _, ok := cvrMergeLists[k]; !ok && k != "rule-providers" && k != "global-ua" {
			other = append(other, k)
		}
	}
	if v, ok := top["global-ua"]; ok {
		ua, _ := v.(string)
		ua = strings.TrimSpace(ua)
		if err := CheckUserAgent(ua); err != nil || ua == "" {
			c.skip("global-ua", "not a User-Agent (one line of text)")
		} else {
			c.ua = ua
		}
	}
	slices.Sort(other)
	for _, k := range other {
		c.skip(k, "%s", cvrSkipReason(k))
	}
	if rp, ok := top["rule-providers"].(map[string]any); ok {
		c.pending = map[string]map[string]any{}
		for name, v := range rp {
			m, _ := v.(map[string]any)
			c.pending[name] = m
		}
	}
	// Proxies and groups first, so rules and groups may name them.
	seq := func(kind, key string) []any {
		k := key + "-" + map[string]string{CVRRules: "rules", CVRProxies: "proxies", CVRGroups: "proxy-groups"}[kind]
		if v, ok := top[k]; ok && v != nil && anyList(v) == nil {
			c.skip(k, "not a list")
		}
		return anyList(top[k])
	}
	c.proxies(seq(CVRProxies, "prepend"), true)
	c.proxies(seq(CVRProxies, "append"), false)
	c.groups(seq(CVRGroups, "prepend"), true)
	c.groups(seq(CVRGroups, "append"), false)
	c.rules[0] = append(c.rules[0], seq(CVRRules, "prepend")...)
	c.rules[1] = append(c.rules[1], seq(CVRRules, "append")...)
	if len(c.pending) > 0 {
		used := map[string]bool{}
		for _, l := range append(slices.Clone(c.rules[0]), c.rules[1]...) {
			if s, ok := l.(string); ok {
				if r, err := ParseRule(s); err == nil {
					r.Walk(func(x Rule) {
						if x.Type == RuleRuleSet {
							used[x.Value] = true
						}
					})
				}
			}
		}
		for _, name := range slices.Sorted(maps.Keys(c.pending)) {
			if !used[name] {
				c.skip("rule-provider "+name, "no rule the file adds uses it")
			}
		}
	}
}

// ruleSet makes sure a RULE-SET a rule names exists: in the profile, or
// one of the file's rule-providers, which is then added.
func (c *cvrConv) ruleSet(name string) error {
	if c.haveSets[name] {
		return nil
	}
	rp, ok := c.pending[name]
	if !ok {
		return fmt.Errorf("rule set %q is not in this profile", name)
	}
	rs, w := clashRuleSet(name, rp)
	if w != nil {
		return fmt.Errorf("rule-provider %q: %s", name, w.Reason)
	}
	c.haveSets[name] = true
	c.sets = append(c.sets, rs)
	return nil
}

// finish converts the rules and chains once every name the file adds is
// known.
func (c *cvrConv) finish() {
	for _, d := range c.dialers {
		switch name, via := d[0], d[1]; {
		case via == PolicyDirect || via == PolicyReject:
			c.skip("proxy "+name, "dialer-proxy %s is not a proxy; dropped", via)
		case via == name || !c.known(via):
			c.skip("proxy "+name, "dialer-proxy %q is not in this profile; dropped", via)
		default:
			if c.nodes().Via == nil {
				c.nodes().Via = map[string]string{}
			}
			c.nodes().Via[name] = via
		}
	}
	for i, items := range c.rules {
		for _, it := range items {
			line, ok := it.(string)
			if !ok {
				c.skip("rule", "not a rule line")
				continue
			}
			r, err := ParseRule(line)
			if err != nil {
				c.skip("rule "+line, "%v", err)
				continue
			}
			if r.Type == RuleMatch {
				c.skip("rule "+line, "the final MATCH rule stays the profile's own")
				continue
			}
			if i == 2 { // delete: matched against the profile's rules
				c.addRule(i, r.Line)
				continue
			}
			if !c.known(r.Policy) {
				c.skip("rule "+line, "policy %q is not in this profile", r.Policy)
				continue
			}
			var setErr error
			r.Walk(func(x Rule) {
				if x.Type == RuleRuleSet && setErr == nil {
					setErr = c.ruleSet(x.Value)
				}
			})
			if setErr != nil {
				c.skip("rule "+line, "%v", setErr)
				continue
			}
			c.addRule(i, r.Line)
		}
	}
}

func (c *cvrConv) addRule(i int, line string) {
	if c.ov.Rules == nil {
		c.ov.Rules = &OverrideRules{}
	}
	switch i {
	case 0:
		c.ov.Rules.Prepend = append(c.ov.Rules.Prepend, line)
	case 1:
		c.ov.Rules.Append = append(c.ov.Rules.Append, line)
	default:
		c.ov.Rules.Delete = append(c.ov.Rules.Delete, line)
	}
}
