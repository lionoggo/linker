package daemon

import (
	"fmt"
	"slices"
	"strings"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/profile"
)

// Device rules (an exact-host SRC-IP-CIDR, written by the Devices page)
// come before every other rule, so a device's route wins over site, app,
// category and subnet rules. Adding, moving and editing rules keeps them
// there.

// isDeviceRule reports whether r is a device rule.
func isDeviceRule(r profile.Rule) bool { return profile.IsDeviceRule(r) }

func isDeviceLine(line string) bool {
	r, err := profile.ParseRule(line)
	return err == nil && isDeviceRule(r)
}

// deviceRun is the number of device rules at the start of rules.
func deviceRun(rules []string) int {
	for i, line := range rules {
		if !isDeviceLine(line) {
			return i
		}
	}
	return len(rules)
}

// devicesFirst reports whether no device rule comes after another rule.
func devicesFirst(rules []string) bool {
	n := deviceRun(rules)
	return !slices.ContainsFunc(rules[n:], isDeviceLine)
}

// ruleSource infers the condition's role; it is not the author of a rule.
func ruleSource(r profile.Rule, cats map[string]string) string {
	if _, ok := cats[ruleKey(r.Type, r.Value)]; ok {
		return api.RuleSourceCategory
	}
	switch {
	case isDeviceRule(r):
		return api.RuleSourceDevice
	case r.Type == profile.RuleMatch:
		return api.RuleSourceFinal
	case r.Type == profile.RuleProcessName || r.Type == profile.RuleProcessPath:
		return api.RuleSourceApp
	case r.Type == profile.RuleInboundUser:
		return api.RuleSourceBrowser
	case r.Type == profile.RuleDomain || r.Type == profile.RuleDomainSuffix:
		return api.RuleSourceSite
	case r.Type == profile.RuleRuleSet:
		return api.RuleSourceList
	}
	return api.RuleSourceManual
}

// Rules lists parsed rules with their source; lines Linker cannot read
// carry their error.
func (s *Service) Rules() api.RuleList {
	s.mu.Lock()
	defer s.mu.Unlock()
	cats := categoryOf()
	gone := s.goneLines()
	out := api.RuleList{Revision: s.ruleConfigBase(), PreviewBase: s.ruleEditBase(), Rules: []api.RuleInfo{}}
	for _, line := range s.prof.Rules {
		r, err := profile.ParseRule(line)
		if err != nil {
			out.Rules = append(out.Rules, api.RuleInfo{Rule: profile.Rule{Type: r.Type, Line: line}, Error: err.Error()})
			continue
		}
		out.Rules = append(out.Rules, api.RuleInfo{Rule: r, Source: ruleSource(r, cats), Gone: goneInfo(gone, r.Policy)})
	}
	// Where overrides' rules go, and which of the person's they delete.
	// Overrides that do not check out add nothing (the profile does not
	// build either, and the overrides list says why).
	if len(s.prof.CheckOverrides()) > 0 {
		return out
	}
	applied, owner, _ := s.prof.WithOverrideRoutes()
	for i, name := range owner.Removed {
		if i >= 0 && i < len(out.Rules) {
			out.Rules[i].RemovedBy = name
		}
	}
	for i, o := range owner.Origin {
		if o >= 0 {
			continue
		}
		before := len(out.Rules)
		for _, next := range owner.Origin[i+1:] {
			if next >= 0 {
				before = next
				break
			}
		}
		line := applied.Rules[i]
		r, err := profile.ParseRule(line)
		info := api.OverrideRule{Rule: r, Override: owner.Rules[i], Before: before}
		if err != nil {
			info.Rule, info.Error = profile.Rule{Type: r.Type, Line: line}, err.Error()
		}
		out.Overrides = append(out.Overrides, info)
	}
	if view, err := s.ruleView(s.prof); err == nil {
		for i, r := range view.Resolved.Rules {
			layer, own := view.Layers.layerOf(i, view.Owner)
			entry := api.EffectiveRule{Rule: r, Layer: layer}
			if layer == "" {
				entry.Index = &own
			}
			if strings.HasPrefix(r.Policy, tempGroupPrefix) {
				if g, ok := view.Resolved.Group(r.Policy); ok && len(g.Members) > 0 {
					entry.DisplayPolicy = g.Members[0]
				}
			}
			out.Effective = append(out.Effective, entry)
		}
	}
	return out
}

// RuleTypes lists rule types and the policies and rule sets rules can name.
func (s *Service) RuleTypes() api.RuleTypes {
	s.mu.Lock()
	defer s.mu.Unlock()
	groups, nodes := s.policyNames(s.prof)
	out := api.RuleTypes{
		Types:    profile.RuleTypeDetails(),
		Policies: append(append(builtinPolicies(s.prof), groups...), nodes...),
		Groups:   groups,
		RuleSets: []string{},
	}
	for _, c := range SiteCategories {
		out.Categories = append(out.Categories, api.RuleCategory{ID: c.ID, Matches: slices.Clone(c.Rules)})
	}
	for _, rs := range s.prof.RuleSets {
		out.RuleSets = append(out.RuleSets, rs.Name)
	}
	return out
}

// builtinPolicies are the policies rules can name besides groups and nodes:
// DIRECT, REJECT and, when p has one, the tailnet.
func builtinPolicies(p *profile.Profile) []string {
	out := []string{profile.PolicyDirect, profile.PolicyReject}
	if t := p.TailnetPolicy(); t != "" {
		out = append(out, t)
	}
	return out
}

// policyNames returns the group and node names of p (resolved when p
// resolves, else as written).
func (s *Service) policyNames(p *profile.Profile) (groups, nodes []string) {
	groups, nodes = []string{}, []string{}
	if r, err := s.resolve(p); err == nil {
		for _, g := range r.Groups {
			groups = append(groups, g.Name)
		}
		for _, n := range r.Nodes {
			nodes = append(nodes, n.Name)
		}
		return groups, nodes
	}
	for _, g := range p.Groups {
		groups = append(groups, g.Name)
	}
	for _, n := range p.Proxies {
		nodes = append(nodes, n.Name)
	}
	return groups, nodes
}

// checkRule parses line and checks that its policy and rule sets exist. With
// index set it checks line as a replacement for that rule.
func (s *Service) checkRule(p *profile.Profile, line string, index *int) (profile.Rule, *api.Error) {
	rule, err := profile.ParseRule(line)
	if err != nil {
		return rule, errorf(api.CodeBadRequest, ruleHint(rule.Type), "%v", err)
	}
	if index != nil {
		i := *index
		if i < 0 || i >= len(p.Rules) {
			return rule, errorf(api.CodeNotFound, "`linker rule list` shows rules and indexes", "no rule at index %d", i)
		}
		old, err := profile.ParseRule(p.Rules[i])
		wasFinal := err == nil && old.Type == profile.RuleMatch
		switch {
		case wasFinal && rule.Type != profile.RuleMatch:
			return rule, errorf(api.CodeBadRequest, "change only its policy, e.g. MATCH,Proxy", "the final rule must stay MATCH")
		case !wasFinal && rule.Type == profile.RuleMatch:
			return rule, errorf(api.CodeBadRequest, "edit the final rule to change where everything else goes", "MATCH can only be the final rule")
		}
	} else if rule.Type == profile.RuleMatch {
		return rule, errorf(api.CodeBadRequest, "edit the final rule to change where everything else goes", "MATCH cannot be added; the profile already ends with one")
	}
	groups, nodes := s.policyNames(p)
	known := slices.Contains(builtinPolicies(p), rule.Policy) ||
		slices.Contains(groups, rule.Policy) || slices.Contains(nodes, rule.Policy)
	if rule.Type == profile.RuleSubRule {
		if _, ok := p.SubRules[rule.Sub]; !ok {
			return rule, errorf(api.CodeBadRequest, "`linker subrule list` shows the tables; `linker subrule set` adds one", "unknown sub-rule table %q", rule.Sub)
		}
		known = true
	}
	if !known {
		return rule, errorf(api.CodeBadRequest, "use DIRECT, REJECT, the tailnet, a group or a node (`linker rule types` lists them)", "unknown policy %q", rule.Policy)
	}
	var missing string
	rule.Walk(func(c profile.Rule) {
		if c.Type == profile.RuleRuleSet && missing == "" &&
			!slices.ContainsFunc(p.RuleSets, func(rs profile.RuleSet) bool { return rs.Name == c.Value }) {
			missing = c.Value
		}
	})
	if missing != "" {
		return rule, errorf(api.CodeBadRequest, "subscribe in Rules > Manage rule lists or with `linker rulelist add` first", "unknown rule set %q", missing)
	}
	return rule, nil
}

// ruleHint is an example line for a rule type.
func ruleHint(typ string) string {
	for _, t := range profile.RuleTypeDetails() {
		if t.Type != typ {
			continue
		}
		switch {
		case t.Logical && t.MaxConditions == 1:
			return "format: NOT,((DOMAIN-SUFFIX,example.com)),Proxy"
		case t.Logical:
			return fmt.Sprintf("format: %s,((DOMAIN-SUFFIX,example.com),(NETWORK,udp)),Proxy", typ)
		case t.Kind == "final":
			return "format: MATCH,Proxy"
		case t.Example != "":
			return fmt.Sprintf("format: %s,%s,Proxy", typ, t.Example)
		}
		return fmt.Sprintf("format: %s,VALUE,Proxy", typ)
	}
	return "format: TYPE,VALUE,POLICY e.g. DOMAIN-SUFFIX,openai.com,Proxy (`linker rule types` lists types)"
}

// CheckRule validates a rule without saving it.
func (s *Service) CheckRule(req api.RuleCheck) api.RuleCheckResult {
	s.mu.Lock()
	defer s.mu.Unlock()
	rule, e := s.checkRule(s.prof, req.Rule, req.Index)
	if e != nil {
		return api.RuleCheckResult{Error: e.Message, Suggestion: e.Suggestion}
	}
	return api.RuleCheckResult{OK: true, Rule: &rule}
}

// UpdateRule replaces the rule at an index in place.
func (s *Service) UpdateRule(req api.RuleUpdate) (api.Change, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rule, e := s.checkRule(s.prof, req.Rule, &req.Index)
	if e != nil {
		return api.Change{}, e
	}
	p := s.prof.Clone()
	old := p.Rules[req.Index]
	p.Rules[req.Index] = rule.Line
	if devicesFirst(s.prof.Rules) && !devicesFirst(p.Rules) {
		return api.Change{}, errorf(api.CodeBadRequest, "device rules come first; remove this rule and add the new one instead",
			"rule %d would break the device rules' place at the top", req.Index)
	}
	if strings.TrimSpace(old) == rule.Line {
		return unchanged(sum(api.SumRuleUnchanged, "rule %d unchanged", "index", req.Index).change(api.Change{})), nil
	}
	return s.apply(p, req.DryRun, sum(api.SumRuleReplaced, "rule %d %q replaced by %q", "index", req.Index, "old", old, "rule", rule.Line))
}
