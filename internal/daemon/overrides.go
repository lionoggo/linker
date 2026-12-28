package daemon

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/node"
	"github.com/chenhg5/linker/internal/profile"
	"gopkg.in/yaml.v3"
)

// OverrideNoDiff is the warning that a change has no diff because the
// profile as saved does not resolve.
const OverrideNoDiff = "override.no_diff"

// headersKey is the patch field whose values may hold credentials (an
// Authorization header, a token): masked like secrets.
const headersKey = "transport.headers"

// maskOverride hides an override's secrets in place: the secrets of the
// nodes it adds, and transport.headers values in its patches. o must be a
// copy (its slices and maps are changed).
func maskOverride(o *profile.Override) {
	if o.Nodes == nil {
		return
	}
	for i, e := range o.Nodes.Add {
		if e.URI != "" {
			o.Nodes.Add[i].URI = maskURI(e.URI)
			continue
		}
		o.Nodes.Add[i].Node = e.Node.Redacted()
		if t := o.Nodes.Add[i].Node.Transport; t != nil && len(t.Headers) > 0 {
			tc := *t
			tc.Headers = maskHeaders(t.Headers)
			o.Nodes.Add[i].Node.Transport = &tc
		}
	}
	for i, pt := range o.Nodes.Patch {
		h, ok := pt.Set[headersKey]
		if !ok {
			continue
		}
		set := maps.Clone(pt.Set)
		set[headersKey] = maskHeaders(toStringMap(h))
		o.Nodes.Patch[i].Set = set
	}
}

func maskHeaders(h map[string]string) map[string]string {
	out := map[string]string{}
	for k := range h {
		out[k] = secretPlaceholder
	}
	return out
}

func toStringMap(v any) map[string]string {
	out := map[string]string{}
	switch x := v.(type) {
	case map[string]string:
		return x
	case map[string]any:
		for k, e := range x {
			out[k] = fmt.Sprint(e)
		}
	}
	return out
}

// mergeOverrideSecrets puts saved secrets back where o (as shown without
// secrets) has placeholders: in the nodes it adds (by node name) and in
// transport.headers values (by patch match and header name), from the
// saved override of the same name. A placeholder with nothing to keep is
// an error, and so is an added node that now goes to another server. It
// returns the patches (HeaderKey) whose header values it put back, for
// pinHeaders.
func mergeOverrideSecrets(o *profile.Override, cur []profile.Override) (keptSecrets, error) {
	var kept keptSecrets
	if o.Nodes == nil {
		return kept, nil
	}
	var saved *profile.Override
	for i := range cur {
		if cur[i].Name == o.Name {
			saved = &cur[i]
		}
	}
	var savedAdd []profile.ProxyEntry
	if saved != nil && saved.Nodes != nil {
		savedAdd = saved.Nodes.Add
	}
	nodes, err := mergeEntrySecrets(o.Nodes.Add, savedAdd)
	if err != nil {
		return kept, err
	}
	kept.nodes = nodes
	for i, pt := range o.Nodes.Patch {
		h, ok := pt.Set[headersKey]
		if !ok {
			continue
		}
		hs := toStringMap(h)
		masked := false
		for _, v := range hs {
			masked = masked || v == secretPlaceholder
		}
		if !masked {
			continue
		}
		var old map[string]string
		if saved != nil && saved.Nodes != nil {
			for _, sp := range saved.Nodes.Patch {
				if sp.Match == pt.Match {
					if v, ok := sp.Set[headersKey]; ok {
						old = toStringMap(v)
					}
				}
			}
		}
		out := map[string]any{}
		for k, v := range hs {
			if v == secretPlaceholder {
				ov, ok := old[k]
				if !ok {
					return kept, placeholderErr(o.Name, "header "+k+" of the patch for "+pt.Match+" has no saved value; give the value")
				}
				v = ov
			}
			out[k] = v
		}
		set := maps.Clone(pt.Set)
		set[headersKey] = out
		o.Nodes.Patch[i].Set = set
		kept.headers = append(kept.headers, profile.HeaderKey(o.Name, pt.Match))
	}
	return kept, nil
}

// keptSecrets is what a save put back from placeholders: the nodes whose
// secrets it kept (by name) and the header patches (HeaderKey).
type keptSecrets struct{ nodes, headers []string }

func (k *keptSecrets) add(o keptSecrets) {
	k.nodes = append(k.nodes, o.nodes...)
	k.headers = append(k.headers, o.headers...)
}

// keepSecrets finishes a save that kept secrets from placeholders: header
// patches are pinned (pinHeaders), and a node whose secret was kept must
// still reach its server the same way. Sending it via another node or
// group, or turning off its certificate checks, would let whoever runs
// that node or sits on the path read the secret, so either needs the
// secret given again. Callers hold s.mu.
func (s *Service) keepSecrets(p *profile.Profile, kept keptSecrets) error {
	s.pinHeaders(p, kept.headers)
	if len(kept.nodes) == 0 {
		return nil
	}
	before, _, _, err := s.overrideState(s.prof)
	if err != nil {
		return nil // nothing to compare with; the secret stays where it was saved
	}
	after, _, _, err := s.overrideState(p)
	if err != nil {
		return nil // the change fails on its own
	}
	insecure := func(r *profile.Resolved) map[string]bool {
		out := map[string]bool{}
		for _, n := range r.Nodes {
			out[n.Name] = n.TLS != nil && n.TLS.Insecure
		}
		return out
	}
	bi, ai := insecure(before), insecure(after)
	for _, name := range kept.nodes {
		if _, ok := ai[name]; !ok {
			continue
		}
		if after.Chains[name] != before.Chains[name] {
			return placeholderErr(name, "the node now connects via another node or group; give its password or key again")
		}
		if ai[name] && !bi[name] {
			return placeholderErr(name, "certificate checks are now off for the node; give its password or key again")
		}
	}
	return nil
}

// pinHeaders sets, for every patch of p with transport.headers, the
// servers its values may go to (NodePatch.Servers): for values kept from
// placeholders (kept, by HeaderKey), the servers they were saved for, so a
// caller without the secrets can never widen them; for values given, the
// servers of the nodes the patch matches now. What the caller sent as
// servers is not used. Callers hold s.mu.
func (s *Service) pinHeaders(p *profile.Profile, kept []string) {
	saved := map[string]profile.ServerList{}
	var legacy []string // kept patches saved without servers
	for _, o := range s.prof.Overrides {
		if o.Nodes == nil {
			continue
		}
		for _, pt := range o.Nodes.Patch {
			if _, ok := pt.Set[headersKey]; ok {
				saved[profile.HeaderKey(o.Name, pt.Match)] = pt.Servers
			}
		}
	}
	for _, k := range kept {
		if saved[k] == nil {
			legacy = append(legacy, k)
		}
	}
	reach := func(q *profile.Profile) map[string][]string {
		if r, _, _, err := s.overrideState(q); err == nil {
			return r.HeaderReach
		}
		return nil
	}
	var before map[string][]string
	if len(legacy) > 0 {
		before = reach(s.prof)
	}
	var now map[string][]string
	for _, pass := range []int{0, 1} {
		for i := range p.Overrides {
			o := &p.Overrides[i]
			if o.Nodes == nil {
				continue
			}
			for j := range o.Nodes.Patch {
				pt := &o.Nodes.Patch[j]
				k := profile.HeaderKey(o.Name, pt.Match)
				_, hdr := pt.Set[headersKey]
				switch {
				case !hdr:
					pt.Servers = nil
				case slices.Contains(kept, k):
					if sv := saved[k]; sv != nil {
						pt.Servers = append(profile.ServerList{}, sv...)
					} else {
						pt.Servers = append(profile.ServerList{}, before[k]...)
					}
				case pass == 0:
					// Given values: where the patch reaches now, below.
				default:
					pt.Servers = append(profile.ServerList{}, now[k]...)
				}
			}
		}
		if pass == 0 {
			now = reach(p) // HeaderReach does not depend on Servers
		}
	}
}

// overrideCopy is a deep copy of an override.
func overrideCopy(o profile.Override) profile.Override {
	p := &profile.Profile{Overrides: []profile.Override{o}}
	return p.Clone().Overrides[0]
}

// overrideState resolves p as the daemon does (the overrides' groups and
// rules applied, no layers): the result, the rules with the overrides
// applied, and every override warning. Callers hold s.mu.
func (s *Service) overrideState(p *profile.Profile) (*profile.Resolved, []string, []profile.OverrideWarning, error) {
	applied, owner, warns := p.WithOverrideRoutes()
	warns = append(warns, owner.Clashes...)
	r, err := s.resolve(applied)
	if err != nil {
		return nil, nil, warns, err
	}
	return r, applied.Rules, append(warns, r.OverrideWarnings...), nil
}

// Overrides lists the profile's overrides with how they apply.
func (s *Service) Overrides(secrets bool) api.OverrideList {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := api.OverrideList{Overrides: []api.OverrideInfo{}, PatchFields: profile.PatchFields()}
	_, _, warns, _ := s.overrideState(s.prof)
	subs := map[string]bool{}
	for _, sub := range s.prof.Subscriptions {
		subs[sub.Name] = true
	}
	for _, o := range s.prof.Overrides {
		c := overrideCopy(o)
		if !secrets {
			maskOverride(&c)
		}
		info := api.OverrideInfo{Override: c, Active: o.On() && (o.Scope == profile.OverrideScopeAll || subs[o.Subscription()])}
		for _, w := range warns {
			if w.Override == o.Name {
				info.Warnings = append(info.Warnings, w)
			}
		}
		out.Overrides = append(out.Overrides, info)
	}
	return out
}

// changeOverrides changes the profile's overrides with fn, as a profile
// change with a recovery point, and says what it does.
func (s *Service) changeOverrides(sm summary, dry bool, expect string, fn func(p *profile.Profile) error) (api.OverrideChange, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if expect != "" && expect != s.rev {
		return api.OverrideChange{}, reason(actFirst(errorf(api.CodeConflict, "preview the change again", "the profile changed since the preview (revision is %s, the preview was of %s)", s.rev, expect)), api.ReasonProfileConflict)
	}
	p := s.prof.Clone()
	if err := fn(p); err != nil {
		return api.OverrideChange{}, err
	}
	before, beforeRules, _, berr := s.overrideState(s.prof)
	after, afterRules, warns, err := s.overrideState(p)
	var diff api.OverrideDiff
	switch {
	case err == nil && berr == nil:
		diff = overrideDiff(before, after, beforeRules, afterRules)
	case err == nil:
		// Nothing to compare with: say so rather than show an empty diff.
		warns = append(warns, profile.OverrideWarning{Code: OverrideNoDiff, Text: "the profile as saved does not resolve, so the change cannot be compared with it: " + berr.Error()})
	}
	diff.Warnings = warns
	ch, err := s.applyConfig(p, dry, sm, sm.text)
	if err != nil {
		return api.OverrideChange{}, err
	}
	return api.OverrideChange{Change: ch, Diff: diff}, nil
}

func overrideIndex(p *profile.Profile, name string) int {
	return slices.IndexFunc(p.Overrides, func(o profile.Override) bool { return o.Name == name })
}

func noOverride(name string) error {
	return errorf(api.CodeNotFound, "`linker override list` shows them", "no override %q", name)
}

// SetOverride adds an override, or replaces the one with the same name in
// place. Secrets shown as placeholders keep their saved values.
func (s *Service) SetOverride(req api.OverrideSet) (api.OverrideSetResult, error) {
	in := req.Override
	fromYAML := strings.TrimSpace(req.YAML) != ""
	if fromYAML {
		if len(req.YAML) > maxCVRBytes {
			return api.OverrideSetResult{}, errorf(api.CodeInvalid, "split it into smaller overrides", "%s: the override is %d bytes, at most %d", profile.OverrideTooLarge, len(req.YAML), maxCVRBytes)
		}
		in = profile.Override{}
		dec := yaml.NewDecoder(strings.NewReader(req.YAML))
		dec.KnownFields(true) // a misspelt key is an error, not an empty override
		if err := dec.Decode(&in); err != nil {
			return api.OverrideSetResult{}, errorf(api.CodeBadRequest, "give one override: name, scope, enabled, nodes, groups, rules", "override YAML: %v", err)
		}
		var more any
		if err := dec.Decode(&more); err != io.EOF {
			return api.OverrideSetResult{}, errorf(api.CodeBadRequest, "give one override; remove the --- and what follows", "override YAML has more than one document")
		}
	}
	// A copy: the saved profile must not share slices or maps with the
	// caller's value, which secrets are merged into.
	o := overrideCopy(in)
	o.Name = strings.TrimSpace(o.Name)
	if o.Name == "" {
		return api.OverrideSetResult{}, errorf(api.CodeBadRequest, "give the override a name", "an override needs a name")
	}
	if o.Scope == "" {
		o.Scope = profile.OverrideScopeAll
	}
	// The override as read from the YAML, for the editor's other tabs: it
	// only echoes what the caller sent (before saved secrets are merged
	// in), so it is not masked, and a secret typed in the YAML is not
	// turned into a placeholder. Servers are Linker's own; not echoed.
	var read *profile.Override
	if fromYAML {
		c := overrideCopy(o)
		if c.Nodes != nil {
			for i := range c.Nodes.Patch {
				c.Nodes.Patch[i].Servers = nil
			}
		}
		read = &c
	}
	ch, err := s.changeOverrides(sum(api.SumOverrideSet, "override %s saved", "name", o.Name), req.DryRun, req.ExpectRevision, func(p *profile.Profile) error {
		kept, err := mergeOverrideSecrets(&o, p.Overrides)
		if err != nil {
			return err
		}
		if i := overrideIndex(p, o.Name); i >= 0 {
			p.Overrides[i] = o
		} else {
			p.Overrides = append(p.Overrides, o)
		}
		return s.keepSecrets(p, kept)
	})
	if err != nil {
		return api.OverrideSetResult{}, err
	}
	return api.OverrideSetResult{OverrideChange: ch, Override: read}, nil
}

// RemoveOverride removes an override.
func (s *Service) RemoveOverride(req api.OverrideName) (api.OverrideChange, error) {
	return s.changeOverrides(sum(api.SumOverrideRemoved, "override %s removed", "name", req.Name), req.DryRun, req.ExpectRevision, func(p *profile.Profile) error {
		i := overrideIndex(p, req.Name)
		if i < 0 {
			return noOverride(req.Name)
		}
		p.Overrides = slices.Delete(p.Overrides, i, i+1)
		return nil
	})
}

// EnableOverride switches an override on or off.
func (s *Service) EnableOverride(req api.OverrideEnable) (api.OverrideChange, error) {
	sm := sum(api.SumOverrideDisabled, "override %s switched off", "name", req.Name)
	if req.Enabled {
		sm = sum(api.SumOverrideEnabled, "override %s switched on", "name", req.Name)
	}
	return s.changeOverrides(sm, req.DryRun, req.ExpectRevision, func(p *profile.Profile) error {
		i := overrideIndex(p, req.Name)
		if i < 0 {
			return noOverride(req.Name)
		}
		if req.Enabled {
			p.Overrides[i].Enabled = nil // on is the default
		} else {
			off := false
			p.Overrides[i].Enabled = &off
		}
		return nil
	})
}

// MoveOverride puts an override at another position (overrides apply in
// order).
func (s *Service) MoveOverride(req api.OverrideMove) (api.OverrideChange, error) {
	return s.changeOverrides(sum(api.SumOverrideMoved, "override %s moved to %d", "name", req.Name, "to", req.To), req.DryRun, req.ExpectRevision, func(p *profile.Profile) error {
		i := overrideIndex(p, req.Name)
		if i < 0 {
			return noOverride(req.Name)
		}
		if req.To < 0 || req.To >= len(p.Overrides) {
			return errorf(api.CodeBadRequest, fmt.Sprintf("give a position from 0 to %d", len(p.Overrides)-1), "position %d is out of range", req.To)
		}
		o := p.Overrides[i]
		p.Overrides = slices.Insert(slices.Delete(p.Overrides, i, i+1), req.To, o)
		return nil
	})
}

// overrideDiff compares two resolved profiles: nodes (field by field,
// secrets masked), groups and members, and rules.
func overrideDiff(before, after *profile.Resolved, beforeRules, afterRules []string) api.OverrideDiff {
	var d api.OverrideDiff
	old := map[string]node.Node{}
	for _, n := range before.Nodes {
		old[n.Name] = n
	}
	seen := map[string]bool{}
	for _, n := range after.Nodes {
		seen[n.Name] = true
		o, ok := old[n.Name]
		if !ok {
			d.Nodes.Added = append(d.Nodes.Added, n.Name)
			if n.TLS != nil && n.TLS.Insecure {
				d.Insecure = append(d.Insecure, n.Name)
			}
			continue
		}
		a, b := flatNode(o), flatNode(n)
		for _, k := range slices.Sorted(maps.Keys(unionKeys(a, b))) {
			if a[k] != b[k] {
				d.Nodes.Changed = append(d.Nodes.Changed, api.NodeChange{Name: n.Name, Field: k, From: a[k], To: b[k]})
			}
		}
		if n.TLS != nil && n.TLS.Insecure && (o.TLS == nil || !o.TLS.Insecure) {
			d.Insecure = append(d.Insecure, n.Name)
		}
	}
	for _, n := range before.Nodes {
		if !seen[n.Name] {
			d.Nodes.Removed = append(d.Nodes.Removed, n.Name)
		}
	}
	if chains := diffChains(before.Chains, after.Chains); len(chains) > 0 {
		d.Nodes.Changed = append(d.Nodes.Changed, chains...)
	}

	oldG := map[string][]string{}
	for _, g := range before.Groups {
		oldG[g.Name] = g.Members
	}
	newG := map[string]bool{}
	for _, g := range after.Groups {
		newG[g.Name] = true
		om, ok := oldG[g.Name]
		if !ok {
			d.Groups.Added = append(d.Groups.Added, g.Name)
			if len(g.Members) > 0 {
				d.Groups.Members = append(d.Groups.Members, api.GroupMembers{Group: g.Name, Added: g.Members})
			}
			continue
		}
		pairs, add, rem := matchLists(om, g.Members, func(s string) string { return s })
		gm := api.GroupMembers{Group: g.Name}
		for _, j := range add {
			gm.Added = append(gm.Added, g.Members[j])
		}
		for _, i := range rem {
			gm.Removed = append(gm.Removed, om[i])
		}
		if len(moved(pairs)) > 0 {
			gm.OrderFrom, gm.OrderTo = om, g.Members
		}
		if len(gm.Added) > 0 || len(gm.Removed) > 0 || gm.OrderTo != nil {
			d.Groups.Members = append(d.Groups.Members, gm)
		}
	}
	for _, g := range before.Groups {
		if !newG[g.Name] {
			d.Groups.Removed = append(d.Groups.Removed, g.Name)
		}
	}

	// Rules, matched by normalised line.
	pairs, add, rem := matchLists(beforeRules, afterRules, profile.RuleKey)
	for _, j := range add {
		d.Rules.Added = append(d.Rules.Added, api.RuleAt{Line: afterRules[j], At: j})
	}
	for _, i := range rem {
		d.Rules.Removed = append(d.Rules.Removed, beforeRules[i])
	}
	for _, pr := range moved(pairs) {
		d.Rules.Moved = append(d.Rules.Moved, api.RuleMoved{Line: afterRules[pr[1]], From: pr[0], To: pr[1]})
	}
	return d
}

// matchLists pairs the items of a and b with the same key (the n-th of a
// key in a with the n-th in b), in a's order, and lists the indexes of b
// with no pair (added) and of a (removed).
func matchLists(a, b []string, key func(string) string) (pairs [][2]int, added, removed []int) {
	at := map[string][]int{}
	for j, l := range b {
		at[key(l)] = append(at[key(l)], j)
	}
	used := make([]bool, len(b))
	for i, l := range a {
		k := key(l)
		if js := at[k]; len(js) > 0 {
			pairs = append(pairs, [2]int{i, js[0]})
			used[js[0]] = true
			at[k] = js[1:]
			continue
		}
		removed = append(removed, i)
	}
	for j := range b {
		if !used[j] {
			added = append(added, j)
		}
	}
	return pairs, added, removed
}

// moved are the pairs (in a's order) outside a longest run whose b
// indexes increase: the fewest items that changed order.
func moved(pairs [][2]int) [][2]int {
	n := len(pairs)
	if n < 2 {
		return nil
	}
	// Longest increasing subsequence of the b indexes, O(n log n).
	tails, prev := []int{}, make([]int, n)
	for i := range pairs {
		v := pairs[i][1]
		k, _ := slices.BinarySearchFunc(tails, v, func(t, v int) int { return pairs[t][1] - v })
		prev[i] = -1
		if k > 0 {
			prev[i] = tails[k-1]
		}
		if k == len(tails) {
			tails = append(tails, i)
		} else {
			tails[k] = i
		}
	}
	keep := make([]bool, n)
	for i := tails[len(tails)-1]; i >= 0; i = prev[i] {
		keep[i] = true
	}
	var out [][2]int
	for i, p := range pairs {
		if !keep[i] {
			out = append(out, p)
		}
	}
	return out
}

func unionKeys(a, b map[string]string) map[string]bool {
	out := map[string]bool{}
	for k := range a {
		out[k] = true
	}
	for k := range b {
		out[k] = true
	}
	return out
}

func diffChains(a, b map[string]string) []api.NodeChange {
	var out []api.NodeChange
	for _, n := range slices.Sorted(maps.Keys(unionKeys(a, b))) {
		if a[n] != b[n] {
			out = append(out, api.NodeChange{Name: n, Field: "via", From: a[n], To: b[n]})
		}
	}
	return out
}

// flatNode is a node's fields as dotted keys and string values, secrets
// and transport.headers values masked.
func flatNode(n node.Node) map[string]string {
	n = n.Redacted()
	if n.Transport != nil && len(n.Transport.Headers) > 0 {
		t := *n.Transport
		t.Headers = maskHeaders(t.Headers)
		n.Transport = &t
	}
	b, _ := json.Marshal(n)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	out := map[string]string{}
	var walk func(prefix string, v any)
	walk = func(prefix string, v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, e := range x {
				p := k
				if prefix != "" {
					p = prefix + "." + k
				}
				walk(p, e)
			}
		default:
			b, _ := json.Marshal(x)
			out[prefix] = strings.Trim(string(b), `"`)
		}
	}
	walk("", m)
	return out
}

// ImportCVR turns a Clash Verge Rev override file into one override (and
// the rule sets the rules it adds need) and saves it like SetOverride.
func (s *Service) ImportCVR(req api.OverrideImportCVR) (api.OverrideCVRResult, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "cvr"
	}
	scope := req.Scope
	if scope == "" {
		scope = profile.OverrideScopeAll
	}
	if len(req.YAML) > maxCVRBytes {
		return api.OverrideCVRResult{}, errorf(api.CodeInvalid, "split the file into smaller ones", "%s: the file is %d bytes, at most %d", profile.OverrideTooLarge, len(req.YAML), maxCVRBytes)
	}
	if len(name) > 64 {
		return api.OverrideCVRResult{}, errorf(api.CodeBadRequest, "give a shorter name (--name)", "override name of %d bytes, at most 64", len(name))
	}
	var imp *profile.CVRImport
	var uaSet []string
	ch, err := s.changeOverrides(sum(api.SumOverrideSet, "override %s saved", "name", name), req.DryRun, req.ExpectRevision, func(p *profile.Profile) error {
		// What the profile has without the override this one replaces:
		// re-importing a file must not clash with its own last import.
		at := overrideIndex(p, name)
		if at >= 0 {
			p.Overrides = slices.Delete(p.Overrides, at, at+1)
		} else {
			at = len(p.Overrides)
		}
		opt := profile.CVROptions{Kind: strings.ToLower(strings.TrimSpace(req.Kind)), Name: name, Scope: scope, Main: p.MainGroup()}
		for _, rs := range p.RuleSets {
			opt.RuleSets = append(opt.RuleSets, rs.Name)
		}
		known := map[string]bool{}
		if r, _, _, err := s.overrideState(p); err == nil {
			for _, n := range r.Nodes {
				known[n.Name] = true
			}
			for _, g := range r.Groups {
				known[g.Name] = true
			}
		}
		opt.Known = func(n string) bool { return known[n] }
		var err error
		if imp, err = profile.CVRToOverride([]byte(req.YAML), opt); err != nil {
			return errorf(api.CodeBadRequest, "export the override file from Clash Verge Rev as it is (a Script cannot be imported)", "%v", err)
		}
		o := imp.Override
		uaSet = nil
		if imp.UserAgent != "" {
			// global-ua: mihomo downloads the config's providers with it;
			// here they are subscriptions.
			for i, sub := range p.Subscriptions {
				if (scope == profile.OverrideScopeAll || o.Subscription() == sub.Name) && sub.UserAgent == "" {
					p.Subscriptions[i].UserAgent = imp.UserAgent
					uaSet = append(uaSet, sub.Name)
				}
			}
			if len(uaSet) == 0 {
				imp.Skipped = append(imp.Skipped, profile.ImportWarning{Item: "global-ua", Reason: "every subscription in the scope has its own User-Agent"})
			}
		}
		if o.Nodes == nil && o.Groups == nil && o.Rules == nil && len(uaSet) == 0 {
			var why []string
			for _, w := range imp.Skipped {
				why = append(why, w.Item+": "+w.Reason)
			}
			return errorf(api.CodeBadRequest, "Linker imports the rules, proxies and proxy groups a CVR file adds or deletes", "nothing in the file can be imported (%s)", strings.Join(why, "; "))
		}
		for _, rs := range imp.RuleSets {
			if !slices.ContainsFunc(p.RuleSets, func(x profile.RuleSet) bool { return x.Name == rs.Name }) {
				p.RuleSets = append(p.RuleSets, rs)
			}
		}
		p.Overrides = slices.Insert(p.Overrides, at, o) // in place of the one it replaces
		return nil
	})
	if err != nil {
		return api.OverrideCVRResult{}, err
	}
	o := imp.Override
	shown := overrideCopy(o)
	maskOverride(&shown)
	return api.OverrideCVRResult{OverrideChange: ch, Override: shown, RuleSets: imp.RuleSets, Skipped: imp.Skipped, UserAgentSet: uaSet}, nil
}

// maxCVRBytes bounds a CVR file.
const maxCVRBytes = 1 << 20
