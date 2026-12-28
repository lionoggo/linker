package daemon

import (
	"slices"
	"strings"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/node"
	"github.com/chenhg5/linker/internal/profile"
)

// A line in the profile (added by hand, pasted, or copied by a whole-config
// import or a migration) can be the very line a subscription serves: a
// provider's subscription is itself a Clash config with its lines inline,
// and apps such as Clash Verge keep that file as the "profile" that gets
// imported. Such a pair is listed twice, and the profile copy never follows
// the provider. How a pair came to be is not recorded, so it is found by
// content alone: every field but the name, and the chain, the same.

// dupLine is a profile line identical to a subscription's line.
type dupLine struct {
	name string // the profile line
	sub  string // the subscription
	twin string // the subscription's line, as named now
}

// sameLineKey identifies a line by everything but its name. A line
// restored without its credentials is never anyone's twin: its secrets are
// unknown.
func sameLineKey(n node.Node, via string) string {
	if n.MissingCredentials {
		return ""
	}
	return nodeKey(n) + "\x00" + via
}

// duplicateLines lists the profile's own lines (not those an override
// adds) that a subscription also serves, in profile order. A line two
// subscriptions serve pairs with the first.
func duplicateLines(r *profile.Resolved) []dupLine {
	subLine := map[string][2]string{} // key -> subscription, line
	for _, n := range r.Nodes {
		src := r.Sources[n.Name]
		sub, ok := strings.CutPrefix(src, profile.LinesFromSubscription)
		if !ok || r.NodeMarks[n.Name].Added != "" {
			continue
		}
		if k := sameLineKey(n, r.Chains[n.Name]); k != "" {
			if _, seen := subLine[k]; !seen {
				subLine[k] = [2]string{sub, n.Name}
			}
		}
	}
	var out []dupLine
	if len(subLine) == 0 {
		return nil
	}
	for _, n := range r.Nodes {
		if r.Sources[n.Name] != profile.LinesFromProfile || r.NodeMarks[n.Name].Added != "" {
			continue
		}
		if t, ok := subLine[sameLineKey(n, r.Chains[n.Name])]; ok {
			out = append(out, dupLine{name: n.Name, sub: t[0], twin: t[1]})
		}
	}
	return out
}

// subscriptionTwins maps the key of every line the profile's subscriptions
// serve now to the subscription that serves it. Callers hold s.mu.
func (s *Service) subscriptionTwins(p *profile.Profile) map[string]string {
	r, err := s.resolve(p)
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, n := range r.Nodes {
		sub, ok := strings.CutPrefix(r.Sources[n.Name], profile.LinesFromSubscription)
		if !ok || r.NodeMarks[n.Name].Added != "" {
			continue
		}
		if k := sameLineKey(n, r.Chains[n.Name]); k != "" {
			if _, seen := out[k]; !seen {
				out[k] = sub
			}
		}
	}
	return out
}

// DuplicateLines lists the profile lines a subscription also serves.
func (s *Service) DuplicateLines() (api.DuplicateLines, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.resolve(s.prof)
	if err != nil {
		return api.DuplicateLines{}, errorf(api.CodeInvalid, "", "%v", err)
	}
	out := api.DuplicateLines{Lines: []api.DuplicateLine{}}
	for _, d := range duplicateLines(r) {
		out.Lines = append(out.Lines, api.DuplicateLine{Name: d.name, Subscription: d.sub, Twin: d.twin})
	}
	return out, nil
}

// RemoveDuplicateLines removes the profile lines a subscription also
// serves (req.Names, or all of them) and points everything that named them
// at the subscription's line: groups, rules, listeners, the global policy,
// nicknames, network policies, chains and the current selections. Nothing
// else changes. A recovery point is saved first, so the change can be
// undone.
func (s *Service) RemoveDuplicateLines(req api.DuplicateRemove) (api.DuplicateRemoved, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var only map[string]bool
	if len(req.Names) > 0 {
		only = map[string]bool{}
		for _, n := range req.Names {
			only[n] = true
		}
	}
	p := s.prof.Clone()
	lines, renamed, err := s.foldDuplicates(p, only)
	if err != nil {
		return api.DuplicateRemoved{}, err
	}
	if only != nil && len(lines) < len(only) {
		var not []string
		for n := range only {
			if !slices.ContainsFunc(lines, func(l api.DuplicateLine) bool { return l.Name == n }) {
				not = append(not, n)
			}
		}
		slices.Sort(not)
		return api.DuplicateRemoved{}, errorf(api.CodeNotFound, "`linker node duplicates` lists the lines a subscription also serves", "not the same as a subscription's line: %s", strings.Join(not, ", "))
	}
	if len(lines) == 0 {
		return api.DuplicateRemoved{}, errorf(api.CodeNotFound, "", "no profile line is the same as a subscription's line")
	}
	ch, err := s.applyConfig(p, req.DryRun, sum(api.SumLinesDeduped, "removed %d hand-added line(s) a subscription also serves", "count", len(lines)), "before removing duplicate lines")
	if err != nil {
		return api.DuplicateRemoved{Change: ch, Lines: lines}, err
	}
	if !req.DryRun {
		moveSelections(s, renamed)
	}
	return api.DuplicateRemoved{Change: ch, Lines: lines}, nil
}

// foldDuplicates removes from p, in place, its lines that a subscription
// also serves (only those named in only, if given) and points what named
// them, or the subscription's copy, at the subscription's line under the
// name it has once the copy is gone. It returns the lines removed and the
// renames, for the selections. Callers hold s.mu.
func (s *Service) foldDuplicates(p *profile.Profile, only map[string]bool) ([]api.DuplicateLine, map[string]string, error) {
	r, err := s.resolve(p)
	if err != nil {
		return nil, nil, errorf(api.CodeInvalid, "", "%v", err)
	}
	dups := slices.DeleteFunc(duplicateLines(r), func(d dupLine) bool { return only != nil && !only[d.name] })
	if len(dups) == 0 {
		return nil, nil, nil
	}
	refs := map[string][]string{}
	for _, d := range dups {
		refs[d.name] = nodeRefs(p, d.name)
	}
	drop := map[string]bool{}
	for _, d := range dups {
		drop[d.name] = true
	}
	keys := map[string]string{} // removed line -> its key
	for _, n := range r.Nodes {
		if drop[n.Name] {
			keys[n.Name] = sameLineKey(n, r.Chains[n.Name])
		}
	}
	p.Proxies = slices.DeleteFunc(p.Proxies, func(e profile.ProxyEntry) bool {
		n, err := e.Resolve()
		return err == nil && drop[n.Name]
	})
	// Without the profile copy the subscription's line no longer collides:
	// it usually gets back the plain name. Find each by content.
	after, err := s.resolve(p)
	if err != nil {
		return nil, nil, errorf(api.CodeInvalid, "", "%v", err)
	}
	byKey := map[string]string{}
	for _, n := range after.Nodes {
		if _, ok := strings.CutPrefix(after.Sources[n.Name], profile.LinesFromSubscription); ok {
			if k := sameLineKey(n, after.Chains[n.Name]); k != "" {
				if _, seen := byKey[k]; !seen {
					byKey[k] = n.Name
				}
			}
		}
	}
	renamed := map[string]string{}
	var lines []api.DuplicateLine
	for _, d := range dups {
		to, ok := byKey[keys[d.name]]
		if !ok {
			return nil, nil, errorf(api.CodeInternal, "", "the subscription line for %s was not found after removing the copy", d.name)
		}
		if to != d.name {
			renamed[d.name] = to
		}
		if d.twin != to {
			renamed[d.twin] = to
		}
		lines = append(lines, api.DuplicateLine{Name: d.name, Subscription: d.sub, Twin: to, Refs: refs[d.name]})
	}
	// A nickname given to either copy stays: the one on the profile line
	// first, which is the one shown so far.
	for _, d := range dups {
		if nick, ok := p.Nicknames[d.name]; ok && d.twin != d.name {
			delete(p.Nicknames, d.twin)
			p.Nicknames[d.twin] = nick
			delete(p.Nicknames, d.name)
		}
	}
	renameRefs(p, renamed)
	s.dedupeMembers(p, lines)
	return lines, renamed, nil
}

// dedupeMembers removes, from each group's own member list, a line the
// cleanup pointed there that the group already has: listed twice, or
// taken from the subscription the group uses.
func (s *Service) dedupeMembers(p *profile.Profile, lines []api.DuplicateLine) {
	moved := map[string]bool{}
	for _, l := range lines {
		moved[l.Twin] = true
	}
	fromUse := s.useMembers(p)
	for i := range p.Groups {
		g := &p.Groups[i]
		seen := map[string]bool{}
		g.Proxies = slices.DeleteFunc(g.Proxies, func(m string) bool {
			if !moved[m] {
				return false
			}
			dup := seen[m] || fromUse[g.Name][m]
			seen[m] = true
			return dup
		})
	}
}

// useMembers is, for each group of p, the lines it gets besides its own
// list: from the subscriptions it uses, include-all or its country. A
// group's own list can name lines it lacks for now (Resolved.Gone), so
// its resolved members do not start with that list: resolve without it.
func (s *Service) useMembers(p *profile.Profile) map[string]map[string]bool {
	cp := p.Clone()
	for i := range cp.Groups {
		cp.Groups[i].Proxies = nil
	}
	out := map[string]map[string]bool{}
	r, err := s.resolve(cp)
	if err != nil {
		return out // the members stay; Resolve lists each once anyway
	}
	for _, g := range r.Groups {
		set := map[string]bool{}
		for _, m := range g.Members {
			if m != profile.PolicyDirect && m != profile.PolicyReject {
				set[m] = true
			}
		}
		out[g.Name] = set
	}
	return out
}

// moveSelections points the current selections at new names, live.
// Callers hold s.mu.
func moveSelections(s *Service, renamed map[string]string) {
	moved := false
	for g, m := range s.st.Selected {
		n, ok := renamed[m]
		if !ok {
			continue
		}
		s.st.Selected[g], moved = n, true
		if s.core.Running() {
			_ = s.core.Select(g, n)
		}
		if s.wantSel != nil {
			s.wantSel[g] = n
		}
	}
	if moved {
		s.saveState()
	}
}

// sameAsSubscription says, for import results, which subscription already
// serves a line.
func sameAsSubscription(twins map[string]string, n node.Node) (string, bool) {
	sub, ok := twins[sameLineKey(n, "")]
	return sub, ok
}
