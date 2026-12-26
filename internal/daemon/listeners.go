package daemon

import (
	"maps"
	"slices"
	"strings"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/profile"
)

// Listeners lists the listeners; passwords are *** unless secrets.
func (s *Service) Listeners(secrets bool) api.ListenerList {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.prof.Clone()
	out := api.ListenerList{Listeners: p.Listeners, SubRules: slices.Sorted(maps.Keys(p.SubRules)), Warnings: p.ListenerWarnings()}
	if out.Listeners == nil {
		out.Listeners = []profile.Listener{}
	}
	if out.SubRules == nil {
		out.SubRules = []string{}
	}
	if !secrets {
		maskListeners(out.Listeners)
	}
	return out
}

// SetListener adds a listener or replaces the one with its name. The
// result's warnings say when it is open to other devices without a
// password.
func (s *Service) SetListener(req api.ListenerSet) (api.Change, error) {
	l := req.Listener
	l.Name, l.Type, l.Listen = strings.TrimSpace(l.Name), strings.ToLower(strings.TrimSpace(l.Type)), strings.TrimSpace(l.Listen)
	if l.Type == "" {
		l.Type = profile.ListenerMixed
	}
	switch {
	case l.Name == "":
		return api.Change{}, errorf(api.CodeBadRequest, "pass the listener's name", "a listener needs a name")
	case l.Listen == "":
		return api.Change{}, errorf(api.CodeBadRequest, "pass an address such as 127.0.0.1:7920 (0.0.0.0:7920 opens it to other devices)", "listener %q needs a listen address", l.Name)
	case !slices.Contains(profile.ListenerTypes, l.Type):
		return api.Change{}, errorf(api.CodeBadRequest, "use "+strings.Join(profile.ListenerTypes, ", "), "unknown listener type %q", l.Type)
	}
	return s.ChangeProfileWithBackup(sum(api.SumListenerSet, "listener %s set on %s", "name", l.Name, "listen", l.Listen), req.DryRun, func(p *profile.Profile) error {
		if err := mergeListenerSecrets([]profile.Listener{l}, p.Listeners); err != nil {
			return err
		}
		if i := slices.IndexFunc(p.Listeners, func(x profile.Listener) bool { return x.Name == l.Name }); i >= 0 {
			if l.Limit == nil {
				// A client that does not know limits (or a change that
				// leaves it out) keeps the saved one; {} removes it.
				l.Limit = p.Listeners[i].Limit
			}
			if !l.Limit.Any() {
				l.Limit = nil
			}
			p.Listeners[i] = l
		} else {
			if !l.Limit.Any() {
				l.Limit = nil
			}
			p.Listeners = append(p.Listeners, l)
		}
		return nil
	})
}

// RemoveListener removes a listener no rule names any more.
func (s *Service) RemoveListener(req api.ListenerRemove) (api.Change, error) {
	return s.ChangeProfileWithBackup(sum(api.SumListenerRemoved, "listener %s removed", "name", req.Name), req.DryRun, func(p *profile.Profile) error {
		i := slices.IndexFunc(p.Listeners, func(x profile.Listener) bool { return x.Name == req.Name })
		if i < 0 {
			return errorf(api.CodeNotFound, "`linker listener list` shows listeners", "no listener %q", req.Name)
		}
		if refs := inNameRefs(p, req.Name); len(refs) > 0 {
			e := errorf(api.CodeInvalid, "change or remove these rules first", "listener %q is still named by %d rule(s)", req.Name, len(refs))
			e.Details = refs
			return e
		}
		p.Listeners = slices.Delete(p.Listeners, i, i+1)
		return nil
	})
}

// inNameRefs lists the rules (main and sub-rule tables) that name
// listener n with IN-NAME.
func inNameRefs(p *profile.Profile, n string) []string {
	var refs []string
	names := func(line string) bool {
		r, err := profile.ParseRule(line)
		found := false
		if err == nil {
			r.Walk(func(c profile.Rule) { found = found || (c.Type == profile.RuleInboundName && c.Value == n) })
		}
		return found
	}
	for _, line := range p.Rules {
		if names(line) {
			refs = append(refs, "rule "+line)
		}
	}
	for _, t := range slices.Sorted(maps.Keys(p.SubRules)) {
		for _, line := range p.SubRules[t] {
			if names(line) {
				refs = append(refs, "sub-rule table "+t+": "+line)
			}
		}
	}
	return refs
}

// SubRuleTables lists the sub-rule tables, by name, with what uses them.
func (s *Service) SubRuleTables() []api.SubRuleTable {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.prof.Clone()
	out := []api.SubRuleTable{}
	for _, name := range slices.Sorted(maps.Keys(p.SubRules)) {
		t := api.SubRuleTable{Name: name, Rules: p.SubRules[name]}
		if t.Rules == nil {
			t.Rules = []string{}
		}
		for _, l := range p.Listeners {
			if l.Rules == name {
				t.Listeners = append(t.Listeners, l.Name)
			}
		}
		t.SubRules = len(subRuleRefs(p, name))
		out = append(out, t)
	}
	return out
}

// SetSubRules adds a sub-rule table or replaces its rules. Blank lines
// are dropped; the profile checks apply (known policies, MATCH last, no
// SUB-RULE loops).
func (s *Service) SetSubRules(req api.SubRuleSet) (api.Change, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return api.Change{}, errorf(api.CodeBadRequest, "pass the table's name", "a sub-rule table needs a name")
	}
	rules := []string{}
	for _, line := range req.Rules {
		if line = strings.TrimSpace(line); line != "" {
			rules = append(rules, line)
		}
	}
	return s.ChangeProfileWithBackup(sum(api.SumSubRulesSet, "sub-rule table %s set (%d rules)", "name", name, "count", len(rules)), req.DryRun, func(p *profile.Profile) error {
		if p.SubRules == nil {
			p.SubRules = map[string][]string{}
		}
		p.SubRules[name] = rules
		return nil
	})
}

// RemoveSubRules removes a sub-rule table nothing uses any more.
func (s *Service) RemoveSubRules(req api.SubRuleRemove) (api.Change, error) {
	return s.ChangeProfileWithBackup(sum(api.SumSubRulesRemoved, "sub-rule table %s removed", "name", req.Name), req.DryRun, func(p *profile.Profile) error {
		if _, ok := p.SubRules[req.Name]; !ok {
			return errorf(api.CodeNotFound, "`linker subrule list` shows the tables", "no sub-rule table %q", req.Name)
		}
		var refs []string
		for _, l := range p.Listeners {
			if l.Rules == req.Name {
				refs = append(refs, "listener "+l.Name)
			}
		}
		refs = append(refs, subRuleRefs(p, req.Name)...)
		if len(refs) > 0 {
			e := errorf(api.CodeInvalid, "change or remove these first", "sub-rule table %q is still in use (%d reference(s))", req.Name, len(refs))
			e.Details = refs
			return e
		}
		delete(p.SubRules, req.Name)
		return nil
	})
}

// subRuleRefs lists the SUB-RULE rules (main and in tables) entering
// table n.
func subRuleRefs(p *profile.Profile, n string) []string {
	var refs []string
	enters := func(line string) bool {
		r, err := profile.ParseRule(line)
		return err == nil && r.Type == profile.RuleSubRule && r.Sub == n
	}
	for _, line := range p.Rules {
		if enters(line) {
			refs = append(refs, "rule "+line)
		}
	}
	for _, t := range slices.Sorted(maps.Keys(p.SubRules)) {
		for _, line := range p.SubRules[t] {
			if enters(line) {
				refs = append(refs, "sub-rule table "+t+": "+line)
			}
		}
	}
	return refs
}
