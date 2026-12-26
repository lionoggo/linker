package daemon

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/profile"
)

var countryCode = regexp.MustCompile(`^[A-Za-z]{2}$`)

// RouteApp sets how one app's traffic goes, as one profile change: it
// replaces the app's PROCESS-NAME rules (one per process name) and adds
// the automatic group the choice needs, if the profile has none yet.
func (s *Service) RouteApp(req api.AppRoute) (api.Change, error) {
	matches := req.Matches
	if len(matches) == 0 {
		for _, a := range s.Apps().Apps {
			if strings.EqualFold(a.Name, req.Name) {
				matches = a.Matches
			}
		}
	}
	if len(matches) == 0 && req.Name != "" {
		matches = []string{req.Name}
	}
	if len(matches) == 0 {
		return api.Change{}, errorf(api.CodeBadRequest, "pass the app name from `linker app list`", "no app given")
	}
	via := strings.TrimSpace(req.Via)

	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.prof.Clone()
	if strings.EqualFold(via, "reject") {
		return api.Change{}, errorf(api.CodeBadRequest, "use follow, auto, direct, proxy, a country code or node:<name>", "an app cannot be blocked here")
	}
	var policy, added string
	if !strings.EqualFold(via, "follow") && via != "" {
		var err error
		if policy, added, err = s.policyFor(p, via); err != nil {
			return api.Change{}, err
		}
	}
	if policy == profile.PolicyDirect && s.blockedApp(req.Name, matches) {
		return api.Change{}, actFirst(errorf(api.CodeInvalid, "turn the block off first (linker app unblock)", "%s is blocked when Linker is off, so it can't go direct", req.Name))
	}
	// A policy group the person chose is named by the app's rules
	// themselves (PROCESS-NAME,<app>,<group>): no "App:" group of its own,
	// which would list every node again beside the group (#311).
	asGroup := strings.HasPrefix(via, "group:")

	name := req.Name
	if name == "" {
		name = matches[0]
	}
	appGroup := appGroupName(name)
	sm := sum(api.SumAppFollow, "%s follows the current line", "app", name)
	if policy != "" {
		sm = sum(api.SumAppRoute, "%s goes through %s", "app", name, "via", policy)
	}
	sm = sm.warn(s.tailnetRouteWarning(p, policy))
	if req.Wanted() {
		// A temporary route: PROCESS-NAME rules laid over the profile
		// (temp.go), not the app's own group.
		if policy == "" {
			return api.Change{}, tempSubjectErr("following the current line")
		}
		l := layer{Subject: "app:" + name, Via: policy, Groups: newGroups(s.prof, p)}
		for _, m := range matches {
			l.Matches = append(l.Matches, profile.RuleProcessName+","+m)
		}
		return s.addTemp(l, sm.newGroup(added), req.Temporary, req.DryRun)
	}
	closeApp := func() int {
		return s.closeConns(func(c core.Connection) bool {
			base := c.Process[strings.LastIndexAny(c.Process, `/\`)+1:]
			return c.Process != "" && slices.ContainsFunc(matches, func(m string) bool { return strings.EqualFold(m, base) })
		})
	}

	// Fast path: the app already routes through its own group, and the
	// new choice is one of that group's members. Switching the member is
	// instant and leaves every other app's connections alone; no reload.
	if policy != "" && !asGroup && added == "" && s.appRoutesThrough(matches, appGroup) {
		if r, err := s.resolve(s.prof); err == nil {
			if g, ok := r.Group(appGroup); ok && slices.Contains(g.Members, policy) {
				ch := sm.change(api.Change{DryRun: req.DryRun, Revision: s.rev})
				current := s.st.Selected[appGroup]
				if overlaid, ok := s.netOv.sel[appGroup]; ok {
					current = overlaid
				}
				if s.core.Running() {
					// A saved or overlaid pick cannot prove the running selector
					// already uses it when live state is unavailable.
					current = ""
					if groups, err := s.core.Groups(); err == nil {
						for _, group := range groups {
							if group.Name == appGroup && group.Selected != "" {
								current = group.Selected
								break
							}
						}
					}
				}
				ch.Changed = current != policy || s.st.Selected[appGroup] != policy
				if !ch.Changed {
					return ch, nil
				}
				if req.DryRun {
					return ch, nil
				}
				if s.core.Running() {
					if err := s.core.Select(appGroup, policy); err != nil {
						return api.Change{}, errorf(api.CodeInternal, "", "%v", err)
					}
				}
				if s.st.Selected == nil {
					s.st.Selected = map[string]string{}
				}
				s.st.Selected[appGroup] = policy
				delete(s.netOv.sel, appGroup)
				s.saveState()
				ch.Applied = true
				n := closeApp()
				s.event("route", "%s (switched in place, no reload); moved %d of its open connections", sm.text, n)
				return ch, nil
			}
		}
	}

	// Slow path: write the rules and the app's group, then reload once.
	target := appGroup
	if asGroup {
		target = policy
	}
	kept := make([]string, 0, len(p.Rules)+len(matches))
	have := make([]bool, len(matches))
	for _, line := range p.Rules {
		if r, err := profile.ParseRule(line); err == nil && r.Type == profile.RuleProcessName {
			i := slices.IndexFunc(matches, func(m string) bool { return strings.EqualFold(m, r.Value) })
			if i >= 0 {
				have[i] = true
				if policy != "" {
					line = fmt.Sprintf("%s,%s,%s", profile.RuleProcessName, matches[i], target)
					if r.NoResolve {
						line += ",no-resolve"
					}
					kept = append(kept, line)
				}
				continue
			}
			if policy == "" && r.Policy == appGroup {
				continue // include helpers no longer in the recent-app tracker
			}
		}
		kept = append(kept, line)
	}
	p.Rules = kept
	if policy != "" {
		if !asGroup {
			p.Groups = slices.DeleteFunc(p.Groups, func(g profile.Group) bool { return g.Name == appGroup })
			p.Groups = append(p.Groups, appGroupFor(p, appGroup))
		}
		lines := make([]string, 0, len(matches))
		for i, m := range matches {
			if !have[i] {
				lines = append(lines, fmt.Sprintf("%s,%s,%s", profile.RuleProcessName, m, target))
			}
		}
		p.Rules = slices.Insert(p.Rules, ruleEnd(p.Rules), lines...)
	}
	if (policy == "" || asGroup) && !appGroupReferenced(p, appGroup) {
		p.Groups = slices.DeleteFunc(p.Groups, func(g profile.Group) bool { return g.Name == appGroup })
	}
	if added != "" {
		sm = sm.newGroup(added)
	}
	var prevSel string
	hadSel := false
	if policy != "" && !asGroup && !req.DryRun {
		// The reloaded core starts the app's group on the choice.
		if s.st.Selected == nil {
			s.st.Selected = map[string]string{}
		}
		prevSel, hadSel = s.st.Selected[appGroup]
		s.st.Selected[appGroup] = policy
	}
	ch, err := s.apply(p, req.DryRun, sm)
	if err != nil && policy != "" && !req.DryRun {
		if hadSel {
			s.st.Selected[appGroup] = prevSel
		} else {
			delete(s.st.Selected, appGroup)
		}
	}
	if err == nil && ch.Applied {
		s.saveState()
		// The core's cache file restores each selector's last member on
		// reload, which would override the new choice (an app just moved
		// to a group that blocks would keep its old line): set it again.
		if policy != "" && !asGroup && ch.Reloaded {
			if err := s.core.Select(appGroup, policy); err != nil {
				s.event("route", "%s: could not select %s after reload: %v", name, policy, err)
			}
		}
		n := closeApp()
		s.event("route", "%s; closed %d of its open connections so they reconnect", sm.text, n)
	}
	return ch, err
}

func appGroupReferenced(p *profile.Profile, group string) bool {
	for _, line := range p.Rules {
		if r, err := profile.ParseRule(line); err == nil && r.Policy == group {
			return true
		}
	}
	return slices.ContainsFunc(p.Groups, func(g profile.Group) bool { return g.Name != group && slices.Contains(g.Proxies, group) })
}

// policyFor turns a route choice into the policy a rule names, creating
// the automatic group it needs in p (added names it). via is node:<name>
// (or a node's exact name), group:<name> (one of the person's policy
// groups), proxy (the main group, the home page choice), auto (the
// fastest node), a country code such as US (the fastest node exiting
// there), direct or reject. Callers hold s.mu.
func (s *Service) policyFor(p *profile.Profile, via string) (policy, added string, err error) {
	via = strings.TrimSpace(via)
	// The built-in tailnet is a policy too (plan 6.5): a site, an app or a
	// device can be routed into it by its name.
	if name := p.TailnetPolicy(); name != "" && strings.EqualFold(via, name) {
		return name, "", nil
	}
	if n, ok := strings.CutPrefix(via, "group:"); ok {
		g, err := groupChoice(p, n)
		return g, "", err
	}
	if n, ok := strings.CutPrefix(via, "node:"); ok || s.isNode(via) {
		if !ok {
			n = via
		}
		if !s.isNode(n) {
			return "", "", errorf(api.CodeNotFound, "node names: linker node list", "no node %q", n)
		}
		if strings.Contains(n, ",") {
			return "", "", errorf(api.CodeInvalid, "rename the node, or choose its country", "node %q has a comma in its name, which a rule cannot name", n)
		}
		return n, "", nil
	}
	switch strings.ToLower(via) {
	case "direct":
		return profile.PolicyDirect, "", nil
	case "reject":
		return profile.PolicyReject, "", nil
	case "proxy":
		if g := mainGroupOf(p); g != "" {
			return g, "", nil
		}
		return "", "", errorf(api.CodeInvalid, "add a select group, or choose auto or a country", "the profile has no main group")
	case "auto":
		policy, added = ensureAutoGroup(p, "")
		return policy, added, nil
	}
	if !countryCode.MatchString(via) {
		return "", "", errorf(api.CodeBadRequest, "use proxy, auto, direct, reject, a country code such as US, or node:<name>", "unknown route %q", via)
	}
	policy, added = ensureAutoGroup(p, strings.ToUpper(via))
	return policy, added, nil
}

// tailnetRouteWarning says that a route into the built-in tailnet only
// reaches tailnet addresses while no exit node is chosen ("" when the
// policy is not the tailnet's, or an exit node is). Callers hold s.mu.
func (s *Service) tailnetRouteWarning(p *profile.Profile, policy string) string {
	if p.Tailscale == nil || policy != p.TailnetPolicy() {
		return ""
	}
	if want, _ := s.tailnetWant(p); want != "" {
		return ""
	}
	return fmt.Sprintf("%s has no exit node: only tailnet addresses will work through it", policy)
}

// groupChoice checks that name is a policy group a rule may name
// directly: not an app's own group, and without a comma.
func groupChoice(p *profile.Profile, name string) (string, error) {
	name = strings.TrimSpace(name)
	if !slices.ContainsFunc(p.Groups, func(g profile.Group) bool { return g.Name == name }) || strings.HasPrefix(name, "App: ") {
		return "", errorf(api.CodeNotFound, "policy groups: linker group list", "no policy group %q", name)
	}
	if strings.Contains(name, ",") {
		return "", errorf(api.CodeInvalid, "rename the group", "policy group %q has a comma in its name, which a rule cannot name", name)
	}
	return name, nil
}

// mainGroupOf is the main group (what the home page picks).
func mainGroupOf(p *profile.Profile) string { return p.MainGroup() }

// appGroupName is the group an app's choice lives in.
func appGroupName(app string) string { return "App: " + app }

// appGroupFor builds an app's group: every node, DIRECT, the main group
// and the automatic groups, so moving the app between any of them is a
// switch of the group's member, not a profile change.
func appGroupFor(p *profile.Profile, name string) profile.Group {
	g := profile.Group{Name: name, Type: profile.GroupSelect, IncludeAll: true, Proxies: []string{profile.PolicyDirect}}
	for _, x := range p.Groups {
		if x.Name == name || strings.HasPrefix(x.Name, "App: ") {
			continue
		}
		if x.Type == profile.GroupSelect && len(g.Proxies) == 1 && x.Pick == "" {
			g.Proxies = append(g.Proxies, x.Name) // the main group: the home page choice
			continue
		}
		if isAutoGroup(x) {
			g.Proxies = append(g.Proxies, x.Name)
		}
	}
	return g
}

// appRoutesThrough reports whether every one of the app's process names
// has its rule pointing at group. Callers hold s.mu.
func (s *Service) appRoutesThrough(matches []string, group string) bool {
	found := map[string]bool{}
	for _, line := range s.prof.Rules {
		r, err := profile.ParseRule(line)
		if err != nil || r.Type != profile.RuleProcessName {
			continue
		}
		for _, m := range matches {
			if strings.EqualFold(m, r.Value) {
				if r.Policy != group {
					return false
				}
				found[strings.ToLower(m)] = true
			}
		}
	}
	return len(found) == len(matches)
}

// ensureAutoGroup finds the automatic group over every node (country "")
// or over one country's nodes, creating it if needed: a smart group, which
// sends each new connection over the node that works best for its
// destination (see docs/profile.md). It returns the group's name and,
// when it created one, that name again.
func ensureAutoGroup(p *profile.Profile, country string) (name, added string) {
	for _, g := range p.Groups {
		if isAutoGroup(g) && strings.EqualFold(g.Country, country) && (country != "" || g.IncludeAll) {
			return g.Name, ""
		}
	}
	name = "Auto"
	if country != "" {
		name = "Auto " + country
	}
	taken := func(n string) bool {
		return slices.ContainsFunc(p.Groups, func(g profile.Group) bool { return g.Name == n }) ||
			slices.ContainsFunc(p.Proxies, func(e profile.ProxyEntry) bool { return e.Name == n })
	}
	for i := 2; taken(name); i++ {
		name = fmt.Sprintf("Auto %s %d", country, i)
		name = strings.Join(strings.Fields(name), " ")
	}
	p.Groups = append(p.Groups, profile.Group{Name: name, Type: profile.GroupSmart, IncludeAll: country == "", Country: country})
	return name, name
}

// isAutoGroup: a group that picks its member by itself, over every node
// or one country's nodes (what ensureAutoGroup makes, and what earlier
// Linkers made).
func isAutoGroup(g profile.Group) bool {
	return (g.Type == profile.GroupSmart || g.Type == profile.GroupURLTest || g.Pick == profile.PickSpeed) && (g.IncludeAll || g.Country != "")
}

// autoGroupName matches the names ensureAutoGroup gives: "Auto", "Auto
// US", and with a number when the name was taken ("Auto 2", "Auto US 2").
var autoGroupName = regexp.MustCompile(`^Auto( [A-Z]{2})?( [0-9]+)?$`)

// madeByLinker reports whether g has exactly the shape an earlier Linker
// gave its automatic groups: a url-test group, or a select group picked
// by speed, named as ensureAutoGroup names them, over every node or one
// country's nodes, with nothing set by hand (members, subscriptions, a
// filter, a test URL, interval, tolerance or timeout). A group imported
// from Clash or written by hand has at least one of those, or another
// name, and is left alone.
func madeByLinker(g profile.Group) bool {
	old := (g.Type == profile.GroupURLTest && g.Pick == "") || (g.Type == profile.GroupSelect && g.Pick == profile.PickSpeed)
	if !old || !autoGroupName.MatchString(g.Name) {
		return false
	}
	if g.IncludeAll == (g.Country != "") {
		return false // exactly one of: every node, or one country
	}
	if g.Country != "" && !strings.HasPrefix(g.Name, "Auto "+strings.ToUpper(g.Country)) {
		return false
	}
	return len(g.Proxies) == 0 && len(g.Use) == 0 && g.Filter == "" && g.URL == "" && g.Interval == "" && g.Tolerance == 0 && g.Timeout == 0 && g.Strategy == ""
}

// migrateAutoGroups turns the automatic groups earlier Linkers made into
// smart groups, which choose per destination from real connections. Only
// groups madeByLinker are touched. It reports whether p changed.
func migrateAutoGroups(p *profile.Profile) bool {
	changed := false
	for i, g := range p.Groups {
		if madeByLinker(g) {
			p.Groups[i].Type, p.Groups[i].Pick = profile.GroupSmart, ""
			changed = true
		}
	}
	return changed
}

// isNode reports whether name is a node (not a group). Callers hold s.mu.
// It resolves the whole profile: in a loop, use one nodeLookup instead.
func (s *Service) isNode(name string) bool { return s.nodeLookup()(name) }

// nodeLookup is isNode for many names: it resolves the profile once, on its
// first use, so a loop over the rules stays linear (#206: thousands of rules
// each resolving every rule kept the tray's refresh spinning). Callers hold
// s.mu while they use it.
func (s *Service) nodeLookup() func(string) bool {
	var nodes map[string]bool
	return func(name string) bool {
		if name == "" {
			return false
		}
		if nodes == nil {
			nodes = map[string]bool{}
			if r, err := s.resolve(s.prof); err == nil {
				for _, n := range r.Nodes {
					nodes[n.Name] = true
				}
			}
		}
		return nodes[name]
	}
}

// routeOf names an app's current choice (see api.AppInfo.Route): a
// policy group other than the main and automatic ones is group:<name>.
func routeOf(p *profile.Profile, policy string, isNode func(string) bool) string {
	if policy == "" {
		return "follow"
	}
	if isNode(policy) {
		return "node:" + policy
	}
	if strings.HasPrefix(policy, "App: ") {
		return "custom" // resolved by the caller from the group's member
	}
	if policy == profile.PolicyDirect {
		return "direct"
	}
	for _, g := range p.Groups {
		if g.Name != policy {
			continue
		}
		switch {
		case isAutoGroup(g) && g.Country != "":
			return strings.ToUpper(g.Country)
		case isAutoGroup(g):
			return "auto"
		case g.Type == profile.GroupSelect:
			for _, first := range p.Groups {
				if first.Type == profile.GroupSelect {
					if first.Name == policy {
						return "proxy"
					}
					break
				}
			}
		}
		return "group:" + policy
	}
	return "custom"
}

// routeGroups are the policy groups a route can name as group:<name>
// (api.Status.RouteGroups): the person's own, in profile order, without
// the main group (the home page choice), the automatic groups (fastest,
// a country) and apps' own groups.
func routeGroups(p *profile.Profile) []string {
	main := mainGroupOf(p)
	var out []string
	for _, g := range p.Groups {
		if g.Name == main || isAutoGroup(g) || strings.HasPrefix(g.Name, "App: ") || strings.Contains(g.Name, ",") {
			continue
		}
		out = append(out, g.Name)
	}
	return out
}
