// Package backup provides the versioned, portable configuration format.
// It deliberately knows nothing about runtime state, caches or the OS proxy.
package backup

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/chenhg5/linker/internal/node"
	"github.com/chenhg5/linker/internal/profile"
)

const MaxSize = 8 << 20
const Format = "linker-backup"
const Version = 1

// Document contains configuration only. Omitted identifies intentionally
// excluded secrets without substituting fake values into a usable profile.
type Document struct {
	Format          string            `json:"format"`
	Version         int               `json:"version"`
	CreatedAt       time.Time         `json:"created_at"`
	IncludesSecrets bool              `json:"includes_secrets"`
	Salt            string            `json:"salt"`
	Profile         *profile.Profile  `json:"profile"`
	Selected        map[string]string `json:"selected"`
	Omitted         []Omission        `json:"omitted,omitempty"`
	// Modules are the modules in list order. Absent (a backup made before
	// modules were kept): a restore leaves the current modules alone.
	Modules []Module `json:"modules,omitempty"`
}
type Omission struct {
	Kind     string   `json:"kind"`
	Name     string   `json:"name"`
	Identity string   `json:"identity"`
	Required []string `json:"required,omitempty"`
}

func ID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("random source unavailable")
	}
	return hex.EncodeToString(b[:])
}
func digest(salt string, v any) string {
	b, _ := json.Marshal(v)
	h := sha256.Sum256(append([]byte(salt+":"), b...))
	return hex.EncodeToString(h[:])
}

func normalize(p *profile.Profile) (*profile.Profile, error) {
	b, _ := json.Marshal(p)
	var clone profile.Profile
	json.Unmarshal(b, &clone)
	p = &clone
	for i, e := range p.Proxies {
		n := e.Node
		if e.URI != "" {
			var err error
			n, err = e.Resolve()
			if err != nil {
				return nil, fmt.Errorf("cannot normalize node at index %d", i)
			}
		}
		p.Proxies[i] = profile.ProxyEntry{Node: n}
	}
	for i := range p.Overrides {
		o := &p.Overrides[i]
		if o.Nodes == nil {
			continue
		}
		for j, e := range o.Nodes.Add {
			if e.URI == "" {
				continue
			}
			n, err := e.Resolve()
			if err != nil {
				return nil, fmt.Errorf("cannot normalize node %d of override %q", j, o.Name)
			}
			o.Nodes.Add[j] = profile.ProxyEntry{Node: n}
		}
	}
	return p, nil
}
func publicNode(n node.Node) node.Node {
	// Deep-copy nested fields before removing credential-bearing transport data.
	b, _ := json.Marshal(n)
	var clone node.Node
	json.Unmarshal(b, &clone)
	n = clone
	n.Password = ""
	n.UUID = ""
	n.Username = ""
	n.ObfsPassword = ""
	n.PluginOp = ""
	n.PrivateKey = ""
	n.PrivateKeyPassphrase = ""
	if n.WireGuard != nil {
		n.WireGuard.PrivateKey = ""
		for i := range n.WireGuard.Peers {
			n.WireGuard.Peers[i].PreSharedKey = ""
		}
		if n.WireGuard.Amnezia != nil {
			n.WireGuard.Amnezia.HeaderProtectionKey = ""
		}
	}
	if n.ShadowTLS != nil {
		n.ShadowTLS.Password = ""
	}
	if n.TLS != nil && n.TLS.Reality != nil {
		n.TLS.Reality.PublicKey = ""
		n.TLS.Reality.ShortID = ""
	}
	if n.Transport != nil {
		n.Transport.Headers = nil
		n.Transport.Path = ""
		n.Transport.ServiceName = ""
	}
	return n
}

// legacyPublicNode is publicNode as it was before SSH and WireGuard
// private keys and the ShadowTLS password were left out: public backups
// made then carry those in the clear and digest the node with them.
func legacyPublicNode(n node.Node) node.Node {
	p := publicNode(n)
	p.PrivateKey, p.PrivateKeyPassphrase = n.PrivateKey, n.PrivateKeyPassphrase
	if n.WireGuard != nil {
		p.WireGuard.PrivateKey = n.WireGuard.PrivateKey
		for i := range p.WireGuard.Peers {
			p.WireGuard.Peers[i].PreSharedKey = n.WireGuard.Peers[i].PreSharedKey
		}
	}
	if n.ShadowTLS != nil {
		p.ShadowTLS.Password = n.ShadowTLS.Password
	}
	return p
}

// publicFor is the redaction the backup used for n (publicNode, or for an
// older file legacyPublicNode), or nil when n does not match its omission.
func publicFor(d *Document, n node.Node, o Omission) func(node.Node) node.Node {
	for _, pub := range []func(node.Node) node.Node{publicNode, legacyPublicNode} {
		if reflect.DeepEqual(n, pub(n)) && o.Identity == digest(d.Salt, pub(n)) {
			return pub
		}
	}
	return nil
}

// required names n's credential fields (node.CredentialFields): what a
// backup without credentials leaves out.
func required(n node.Node) []string { return n.CredentialFields() }

func nodeSecrets(dst *node.Node, src node.Node) {
	dst.Password = src.Password
	dst.UUID = src.UUID
	dst.Username = src.Username
	dst.ObfsPassword = src.ObfsPassword
	dst.PluginOp = src.PluginOp
	dst.PrivateKey = src.PrivateKey
	dst.PrivateKeyPassphrase = src.PrivateKeyPassphrase
	if dst.WireGuard != nil && src.WireGuard != nil {
		dst.WireGuard.PrivateKey = src.WireGuard.PrivateKey
		for i := range dst.WireGuard.Peers {
			if i < len(src.WireGuard.Peers) {
				dst.WireGuard.Peers[i].PreSharedKey = src.WireGuard.Peers[i].PreSharedKey
			}
		}
	}
	if dst.ShadowTLS != nil && src.ShadowTLS != nil {
		dst.ShadowTLS.Password = src.ShadowTLS.Password
	}
	if dst.TLS != nil && dst.TLS.Reality != nil && src.TLS != nil && src.TLS.Reality != nil {
		dst.TLS.Reality.PublicKey = src.TLS.Reality.PublicKey
		dst.TLS.Reality.ShortID = src.TLS.Reality.ShortID
	}
	if dst.Transport != nil && src.Transport != nil {
		dst.Transport.Headers = maps.Clone(src.Transport.Headers)
		dst.Transport.Path = src.Transport.Path
		dst.Transport.ServiceName = src.Transport.ServiceName
	}
}

// Every configured URL is omitted from a public export. URLs can carry
// credentials in paths as well as userinfo/query strings, including DoH IDs.
func urlFields(p *profile.Profile) map[string]*string {
	m := map[string]*string{"test_url": &p.TestURL}
	for i := range p.DNS.Remote {
		m[fmt.Sprintf("dns.remote.%d", i)] = &p.DNS.Remote[i]
	}
	for i := range p.DNS.Direct {
		m[fmt.Sprintf("dns.direct.%d", i)] = &p.DNS.Direct[i]
	}
	for i := range p.DNS.ProxyServer {
		m[fmt.Sprintf("dns.proxy_server.%d", i)] = &p.DNS.ProxyServer[i]
	}
	for i := range p.DNS.Policy {
		m[fmt.Sprintf("dns.policy.%d", i)] = &p.DNS.Policy[i].Server
	}
	for i := range p.DNS.Servers {
		s := &p.DNS.Servers[i]
		m["dns.servers:"+s.Name] = &s.URL
	}
	for i := range p.Groups {
		m["group_url:"+p.Groups[i].Name] = &p.Groups[i].URL
	}
	return m
}
func isURL(v string) bool { u, err := url.Parse(v); return err == nil && u.Scheme != "" }

func uniqueDNSResolverNames(p *profile.Profile) bool {
	seen := make(map[string]bool, len(p.DNS.Servers))
	for _, s := range p.DNS.Servers {
		if seen[s.Name] {
			return false
		}
		seen[s.Name] = true
	}
	return true
}

// Export makes a document of p, the group choices and the modules (nil:
// none kept, as in a backup from before modules were).
func Export(p *profile.Profile, selected map[string]string, mods []Module, secrets bool) (*Document, error) {
	cp, err := normalize(p)
	if err != nil {
		return nil, err
	}
	if !uniqueDNSResolverNames(cp) {
		return nil, errors.New("backup contains duplicate DNS resolver names")
	}
	d := &Document{Format: Format, Version: Version, CreatedAt: time.Now().UTC(), IncludesSecrets: secrets, Salt: ID(), Profile: cp, Selected: maps.Clone(selected), Modules: cloneModules(mods)}
	if secrets {
		return d, nil
	}
	redactModules(d)
	for i := range cp.Proxies {
		n := cp.Proxies[i].Node
		d.Omitted = append(d.Omitted, Omission{Kind: "node", Name: n.Name, Identity: digest(d.Salt, publicNode(n)), Required: required(n)})
		cp.Proxies[i].Node = publicNode(n)
	}
	redactOverrides(d, cp)
	if a := cp.LANAuth; a != nil && a.Password != "" {
		d.Omitted = append(d.Omitted, Omission{Kind: "lan_auth", Name: a.Username, Identity: digest(d.Salt, a.Password)})
		a.Password = ""
	}
	for i := range cp.Subscriptions {
		s := &cp.Subscriptions[i]
		d.Omitted = append(d.Omitted, Omission{Kind: "subscription", Name: s.Name, Identity: digest(d.Salt, s.URL)})
		s.URL = ""
	}
	for i := range cp.RuleSets {
		s := &cp.RuleSets[i]
		d.Omitted = append(d.Omitted, Omission{Kind: "rule_set", Name: s.Name, Identity: digest(d.Salt, s.URL)})
		s.URL = ""
	}
	fields := urlFields(cp)
	keys := slices.Sorted(maps.Keys(fields))
	for _, k := range keys {
		v := fields[k]
		if isURL(*v) || strings.HasPrefix(k, "dns.servers:") && *v != "" {
			d.Omitted = append(d.Omitted, Omission{Kind: "url", Name: k, Identity: digest(d.Salt, *v)})
			*v = ""
		}
	}
	return d, nil
}

// cloneModules deep-copies mods, keeping nil apart from empty.
func cloneModules(mods []Module) []Module {
	if mods == nil {
		return nil
	}
	b, _ := json.Marshal(mods)
	out := []Module{}
	json.Unmarshal(b, &out)
	return out
}

func Encode(d *Document) ([]byte, error) { return json.MarshalIndent(d, "", "  ") }
func Decode(b []byte) (*Document, error) {
	if len(b) > MaxSize {
		return nil, errors.New("backup exceeds 8 MiB")
	}
	var d Document
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&d); err != nil {
		return nil, errors.New("invalid backup JSON")
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return nil, errors.New("backup must contain one JSON document")
	}
	if d.Format != Format || d.Version != Version {
		return nil, errors.New("unsupported backup format or version")
	}
	if d.Profile == nil || d.CreatedAt.IsZero() || len(d.Salt) != 32 {
		return nil, errors.New("incomplete backup")
	}
	return &d, nil
}

// Prepared is a document ready to restore: the profile with credentials
// filled in, the modules (nil: leave the current ones), the credentials
// that could not be (Issues: they block a restore) and the modules whose
// address could not be (restored without one).
type Prepared struct {
	Profile       *profile.Profile
	Modules       []Module
	Issues        []string
	ModulesNoAddr []string
	// MissingCredentials are the nodes restored without their credentials
	// (none in the file, none here for the same name and destination):
	// marked node.MissingCredentials, they connect nowhere until given.
	MissingCredentials []string
}

// Prepare fills only omitted credentials from identical current identities.
// A public file cannot smuggle supplied credentials past its omission manifest.
func Prepare(d *Document, current *profile.Profile, currentMods []Module) (*Prepared, error) {
	p, issues, missing, err := prepareProfile(d, current)
	if err != nil {
		return nil, err
	}
	omissions := map[string]Omission{}
	for _, o := range d.Omitted {
		omissions[o.Kind+":"+o.Name] = o
	}
	mods, lost, err := prepareModules(d, currentMods, omissions)
	if err != nil {
		return nil, err
	}
	return &Prepared{Profile: p, Modules: mods, Issues: issues, ModulesNoAddr: lost, MissingCredentials: missing}, nil
}

func prepareProfile(d *Document, current *profile.Profile) (*profile.Profile, []string, []string, error) {
	// Clone without applying profile defaults to intentionally blank URLs.
	b, _ := json.Marshal(d.Profile)
	var p profile.Profile
	if err := json.Unmarshal(b, &p); err != nil {
		return nil, nil, nil, errors.New("invalid profile in backup")
	}
	if !uniqueDNSResolverNames(&p) {
		return nil, nil, nil, errors.New("backup contains duplicate DNS resolver names")
	}
	if d.IncludesSecrets {
		if len(d.Omitted) != 0 {
			return nil, nil, nil, errors.New("full backup cannot contain omissions")
		}
		return &p, nil, nil, nil
	}
	cur, err := normalize(current)
	if err != nil {
		return nil, nil, nil, err
	}
	omissions := map[string]Omission{}
	for _, o := range d.Omitted {
		key := o.Kind + ":" + o.Name
		if _, ok := omissions[key]; ok {
			return nil, nil, nil, errors.New("duplicate omission")
		}
		omissions[key] = o
	}
	issues := []string{}
	var missing []string
	for i := range p.Proxies {
		e := &p.Proxies[i]
		n := e.Node
		o, ok := omissions["node:"+n.Name]
		if !ok || e.URI != "" {
			return nil, nil, nil, errors.New("invalid public node or omission metadata")
		}
		if publicFor(d, n, o) == nil {
			return nil, nil, nil, errors.New("invalid public node or omission metadata")
		}
		// This computer's secret is kept for a node of the same name that
		// goes to the same destination (protocol, server, port, SNI, host),
		// the rule saved secrets follow everywhere: other public fields may
		// differ, a secret never goes to another server.
		idx := slices.IndexFunc(cur.Proxies, func(c profile.ProxyEntry) bool {
			return c.Name == n.Name && node.SameDestination(c.Node, n)
		})
		if idx < 0 || !slices.Equal(intersection(o.Required, required(cur.Proxies[idx].Node)), o.Required) {
			if len(o.Required) > 0 {
				// Kept, groups and rules with it, but connecting nowhere.
				e.Node.MissingCredentials = true
				e.Node.MissingFields = slices.Clone(o.Required)
				missing = append(missing, n.Name)
			}
			continue
		}
		original := cur.Proxies[idx].Node
		nodeSecrets(&e.Node, original)
	}
	for i := range p.Subscriptions {
		s := &p.Subscriptions[i]
		o, ok := omissions["subscription:"+s.Name]
		if !ok || s.URL != "" {
			return nil, nil, nil, errors.New("invalid public subscription metadata")
		}
		idx := slices.IndexFunc(cur.Subscriptions, func(c profile.Subscription) bool { return c.Name == s.Name && digest(d.Salt, c.URL) == o.Identity })
		if idx < 0 {
			issues = append(issues, "subscription: "+s.Name)
		} else {
			s.URL = cur.Subscriptions[idx].URL
		}
	}
	for i := range p.RuleSets {
		s := &p.RuleSets[i]
		o, ok := omissions["rule_set:"+s.Name]
		if !ok || s.URL != "" {
			return nil, nil, nil, errors.New("invalid public rule set metadata")
		}
		idx := slices.IndexFunc(cur.RuleSets, func(c profile.RuleSet) bool { return c.Name == s.Name && digest(d.Salt, c.URL) == o.Identity })
		if idx < 0 {
			issues = append(issues, "rule set: "+s.Name)
		} else {
			s.URL = cur.RuleSets[idx].URL
		}
	}
	if a := p.LANAuth; a != nil {
		// The LAN password comes only from this computer, for the same
		// username (as a node's secret, for the same node); else it stays
		// missing and devices on the network cannot connect until it is
		// set again.
		o, ok := omissions["lan_auth:"+a.Username]
		if a.Password != "" {
			return nil, nil, nil, errors.New("public backup contains a LAN password")
		}
		if ok && o.Identity != "" {
			if c := cur.LANAuth; c != nil && c.Username == a.Username && c.Password != "" {
				a.Password = c.Password
			} else {
				issues = append(issues, "setting: lan_auth")
			}
		}
	}
	ovIssues, err := prepareOverrides(d, &p, cur, omissions)
	if err != nil {
		return nil, nil, nil, err
	}
	issues = append(issues, ovIssues...)
	fields, old := urlFields(&p), urlFields(cur)
	for key, v := range fields {
		if isURL(*v) || strings.HasPrefix(key, "dns.servers:") && *v != "" {
			return nil, nil, nil, errors.New("public backup contains an unredacted URL")
		}
	}
	for k, o := range omissions {
		if o.Kind != "url" {
			continue
		}
		v, ok := fields[o.Name]
		if !ok || *v != "" {
			return nil, nil, nil, errors.New("invalid URL omission metadata")
		}
		orig, found := old[o.Name]
		if name, named := strings.CutPrefix(o.Name, "dns.servers:"); named {
			from, _ := cur.DNS.Resolver(name)
			to, _ := p.DNS.Resolver(name)
			found = found && from.Via == to.Via
		}
		if !found || digest(d.Salt, *orig) != o.Identity {
			issues = append(issues, "setting: "+o.Name)
		} else {
			*v = *orig
		}
		delete(omissions, k)
	}
	sort.Strings(issues)
	sort.Strings(missing)
	return &p, issues, missing, nil
}
func intersection(a, b []string) []string {
	out := []string{}
	for _, v := range a {
		if slices.Contains(b, v) {
			out = append(out, v)
		}
	}
	return out
}

// Difference contains only already-redacted before/after values.
type Difference struct {
	Line    int      `json:"line,omitempty"`
	Fields  []string `json:"fields,omitempty"`
	Section string   `json:"section"`
	Kind    string   `json:"kind"`
	Name    string   `json:"name"`
	Before  string   `json:"before,omitempty"`
	After   string   `json:"after,omitempty"`
}

func text(v any) string {
	if v == nil {
		return ""
	}
	b, _ := json.Marshal(v)
	if len(b) > 2000 {
		return string(b[:2000]) + "…"
	}
	return string(b)
}
func Diff(before, after *profile.Profile, oldSelected, newSelected map[string]string) []Difference {
	a, _ := Export(before, oldSelected, nil, false)
	b, _ := Export(after, newSelected, nil, false)
	// Export cannot fail for validated profiles. Invalid imports are reported
	// separately and must never be copied into a diagnostic response.
	if a == nil || b == nil {
		return []Difference{}
	}
	rawA, _ := normalize(before)
	rawB, _ := normalize(after)
	sections := func(p *profile.Profile, sel map[string]string) map[string]map[string]any {
		m := map[string]map[string]any{}
		put := func(s, k string, v any) {
			if m[s] == nil {
				m[s] = map[string]any{}
			}
			m[s][k] = v
		}
		for _, n := range p.Proxies {
			put("nodes", n.Name, n)
		}
		for _, s := range p.Subscriptions {
			put("subscriptions", s.Name, s)
		}
		for _, s := range p.RuleSets {
			put("rule_sets", s.Name, s)
		}
		for _, g := range p.Groups {
			put("groups", g.Name, g)
		}
		for _, n := range p.NetworkPolicies {
			put("network_policies", n.Name, n)
		}
		for k, v := range sel {
			put("selected", k, v)
		}
		blob, _ := json.Marshal(p)
		var copy profile.Profile
		json.Unmarshal(blob, &copy)
		cp := &copy
		cp.Proxies = nil
		cp.Subscriptions = nil
		cp.RuleSets = nil
		cp.Groups = nil
		cp.NetworkPolicies = nil
		cp.Rules = nil
		v, _ := json.Marshal(cp)
		var settings map[string]any
		json.Unmarshal(v, &settings)
		for k, v := range settings {
			if v != nil {
				put("settings", k, v)
			}
		}
		return m
	}
	publicA, publicB := sections(a.Profile, oldSelected), sections(b.Profile, newSelected)
	fullA, fullB := sections(rawA, oldSelected), sections(rawB, newSelected)
	out := []Difference{}
	orderKeys := func(p *profile.Profile) map[string][]string {
		m := map[string][]string{}
		for _, v := range p.Proxies {
			m["nodes"] = append(m["nodes"], v.Name)
		}
		for _, v := range p.Subscriptions {
			m["subscriptions"] = append(m["subscriptions"], v.Name)
		}
		for _, v := range p.RuleSets {
			m["rule_sets"] = append(m["rule_sets"], v.Name)
		}
		for _, v := range p.Groups {
			m["groups"] = append(m["groups"], v.Name)
		}
		for _, v := range p.NetworkPolicies {
			m["network_policies"] = append(m["network_policies"], v.Name)
		}
		return m
	}
	oa, ob := orderKeys(rawA), orderKeys(rawB)
	for _, section := range []string{"nodes", "subscriptions", "rule_sets", "groups", "network_policies"} {
		a, b := oa[section], ob[section]
		sa, sb := slices.Clone(a), slices.Clone(b)
		sort.Strings(sa)
		sort.Strings(sb)
		if !slices.Equal(a, b) && slices.Equal(sa, sb) {
			out = append(out, Difference{Section: section, Kind: "reordered", Name: "Order", Before: text(a), After: text(b)})
		}
	}
	keys := map[string]bool{}
	for k := range fullA {
		keys[k] = true
	}
	for k := range fullB {
		keys[k] = true
	}
	for _, section := range slices.Sorted(maps.Keys(keys)) {
		names := map[string]bool{}
		for k := range fullA[section] {
			names[k] = true
		}
		for k := range fullB[section] {
			names[k] = true
		}
		for _, name := range slices.Sorted(maps.Keys(names)) {
			av, aok := fullA[section][name]
			bv, bok := fullB[section][name]
			if reflect.DeepEqual(av, bv) {
				continue
			}
			kind := "modified"
			if !aok {
				kind = "added"
			}
			if !bok {
				kind = "removed"
			}
			prev, next := text(publicA[section][name]), text(publicB[section][name])
			if prev == next {
				prev = "[sensitive fields hidden]"
				next = prev
			}
			out = append(out, Difference{Section: section, Kind: kind, Name: name, Before: prev, After: next, Fields: changedFields(av, bv)})
		}
	}
	return append(out, ruleDiff(before.Rules, after.Rules)...)
}

func changedFields(a, b any) []string {
	rawA, _ := json.Marshal(a)
	rawB, _ := json.Marshal(b)
	var ma, mb map[string]any
	if json.Unmarshal(rawA, &ma) != nil || json.Unmarshal(rawB, &mb) != nil {
		return nil
	}
	keys := map[string]bool{}
	for k := range ma {
		keys[k] = true
	}
	for k := range mb {
		keys[k] = true
	}
	out := []string{}
	for _, k := range slices.Sorted(maps.Keys(keys)) {
		if !reflect.DeepEqual(ma[k], mb[k]) {
			out = append(out, k)
		}
	}
	return out
}
