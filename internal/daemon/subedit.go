package daemon

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/profile"
)

// defaultSubInterval is how often a new subscription updates when neither
// the person nor the provider says.
const defaultSubInterval = "24h"

// normInterval checks an interval: "" keeps the default, "0" (or
// "manual") means update by hand only, which the profile writes as "".
func normInterval(iv string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(iv)) {
	case "0", "manual", "off":
		return "", nil
	}
	d, err := time.ParseDuration(iv)
	if err != nil || d < time.Minute {
		return "", errorf(api.CodeBadRequest, "e.g. 12h, or 0 to update by hand only", "interval %q", iv)
	}
	return d.String(), nil
}

// edited returns sub with req's changes.
func edited(sub profile.Subscription, req api.SubscriptionSet) (profile.Subscription, error) {
	if req.Interval != nil {
		iv, err := normInterval(*req.Interval)
		if err != nil {
			return sub, err
		}
		sub.Interval = iv
	}
	if req.Filter != nil {
		sub.Filter = *req.Filter
	}
	if req.Exclude != nil {
		sub.Exclude = *req.Exclude
	}
	if req.Rename != nil {
		sub.Rename = slices.Clone(*req.Rename)
	}
	if req.Flag != nil {
		sub.Flag = *req.Flag
	}
	if req.UserAgent != nil {
		ua, err := checkUA(*req.UserAgent)
		if err != nil {
			return sub, err
		}
		sub.UserAgent = ua
	}
	if req.UpdateVia != nil {
		v, err := checkUpdateVia(*req.UpdateVia)
		if err != nil {
			return sub, err
		}
		sub.UpdateVia = v
	}
	return sub, nil
}

// checkUpdateVia takes a subscription's update_via; "automatic" and
// "auto" are the default, written as "".
func checkUpdateVia(v string) (string, error) {
	v = strings.ToLower(strings.TrimSpace(v))
	switch v {
	case "auto", "automatic":
		v = profile.UpdateViaAuto
	case "system-proxy", "system":
		v = profile.UpdateViaSystemProxy
	}
	if err := profile.CheckUpdateVia(v); err != nil {
		return "", errorf(api.CodeBadRequest, "automatic, or system_proxy", "%v", err)
	}
	return v, nil
}

// checkUA trims a subscription's User-Agent and checks it can be sent.
func checkUA(ua string) (string, error) {
	ua = strings.TrimSpace(ua)
	if err := profile.CheckUserAgent(ua); err != nil {
		return "", errorf(api.CodeBadRequest, `one line, e.g. "clash-verge/v2.0.0"; leave it empty for Linker's own`, "%v", err)
	}
	return ua, nil
}

// subMapping compares how a subscription's cached nodes are named before
// and after an edit: renamed maps old to new names; dropped lists names
// that no longer appear.
func (s *Service) subMapping(before, after profile.Subscription) (view []profile.SubscriptionNode, renamed map[string]string, dropped []string, err error) {
	var names []string
	for _, n := range s.loadSub(before.Name).Nodes {
		names = append(names, n.Name)
	}
	regions := s.regions.get()
	countryOf := func(n string) string { return regions[n].Country }
	old, err := profile.SubscriptionView(before, names, countryOf)
	if err != nil {
		old = nil // a broken old filter: nothing was in use
	}
	view, err = profile.SubscriptionView(after, names, countryOf)
	if err != nil {
		return nil, nil, nil, errorf(api.CodeBadRequest, "check the regular expression", "%v", err)
	}
	renamed = map[string]string{}
	for i, o := range old {
		if !o.Kept {
			continue
		}
		switch n := view[i]; {
		case !n.Kept:
			dropped = append(dropped, o.Name)
		case n.Name != o.Name:
			renamed[o.Name] = n.Name
		}
	}
	return view, renamed, dropped, nil
}

// listenerRefs lists the listeners and sub-rule table rules that send
// traffic to policy n.
func listenerRefs(p *profile.Profile, n string) []string {
	var where []string
	for _, l := range p.Listeners {
		if l.Policy == n {
			where = append(where, "listener "+l.Name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(p.SubRules)) {
		for _, line := range p.SubRules[name] {
			if r, err := profile.ParseRule(line); err == nil && r.Policy == n {
				where = append(where, "sub-rule table "+name+": "+line)
			}
		}
	}
	return where
}

// nodeRefs lists where p names node n: groups, rules, the global policy,
// nicknames, network policies, chains (n goes via another, or others via
// n).
func nodeRefs(p *profile.Profile, n string) []string {
	var where []string
	for _, g := range p.Groups {
		if slices.Contains(g.Proxies, n) {
			where = append(where, "group "+g.Name)
		}
	}
	for _, line := range p.Rules {
		if r, err := profile.ParseRule(line); err == nil && r.Policy == n {
			where = append(where, "rule "+line)
		}
	}
	where = append(where, listenerRefs(p, n)...)
	if p.Global == n {
		where = append(where, "global policy")
	}
	for _, s := range p.DNS.Servers {
		if s.Via == n {
			where = append(where, "DNS resolver "+s.Name)
		}
	}
	if _, ok := p.Nicknames[n]; ok {
		where = append(where, "nickname")
	}
	for _, np := range p.NetworkPolicies {
		for g, m := range np.Select {
			if m == n {
				where = append(where, fmt.Sprintf("network policy %s (%s)", np.Name, g))
			}
		}
	}
	if v, ok := p.Via[n]; ok && v != "" {
		where = append(where, "via "+v)
	}
	for _, k := range slices.Sorted(maps.Keys(p.Via)) {
		if p.Via[k] == n {
			where = append(where, "via of "+k)
		}
	}
	return where
}

// renameRefs points p's references to renamed nodes at their new names:
// group members, rule policies (sub-rule tables' too), listeners'
// policies, the global policy, nicknames, network policies, and chains
// (via) on either side.
func renameRefs(p *profile.Profile, renamed map[string]string) {
	for i := range p.Groups {
		for j, m := range p.Groups[i].Proxies {
			if n, ok := renamed[m]; ok {
				p.Groups[i].Proxies[j] = n
			}
		}
	}
	renameRules := func(lines []string) {
		for i, line := range lines {
			r, err := profile.ParseRule(line)
			if err != nil {
				continue
			}
			if n, ok := renamed[r.Policy]; ok {
				lines[i] = replacePolicy(line, r.Policy, n)
			}
		}
	}
	renameRules(p.Rules)
	for _, lines := range p.SubRules {
		renameRules(lines)
	}
	for i := range p.Listeners {
		if n, ok := renamed[p.Listeners[i].Policy]; ok {
			p.Listeners[i].Policy = n
		}
	}
	if n, ok := renamed[p.Global]; ok {
		p.Global = n
	}
	for i := range p.DNS.Servers {
		if n, ok := renamed[p.DNS.Servers[i].Via]; ok {
			p.DNS.Servers[i].Via = n
		}
	}
	for old, n := range renamed {
		if nick, ok := p.Nicknames[old]; ok {
			delete(p.Nicknames, old)
			p.Nicknames[n] = nick
		}
	}
	for i := range p.NetworkPolicies {
		for g, m := range p.NetworkPolicies[i].Select {
			if n, ok := renamed[m]; ok {
				p.NetworkPolicies[i].Select[g] = n
			}
		}
	}
	// Chains: both the node that goes via another and the one it goes via.
	if len(p.Via) > 0 {
		via := make(map[string]string, len(p.Via))
		for k, v := range p.Via {
			if n, ok := renamed[k]; ok {
				k = n
			}
			if n, ok := renamed[v]; ok {
				v = n
			}
			via[k] = v
		}
		p.Via = via
	}
}

// replacePolicy swaps a rule line's policy (the last field, or the one
// before an option such as no-resolve).
func replacePolicy(line, old, n string) string {
	if strings.HasSuffix(line, ","+old) {
		return strings.TrimSuffix(line, old) + n
	}
	if i := strings.LastIndex(line, ","+old+","); i >= 0 {
		return line[:i+1] + n + line[i+1+len(old):]
	}
	return line
}

// PreviewSubscription shows how an edit would name and filter the cached
// nodes, and which references would follow renamed nodes or lose dropped
// ones. Nothing is saved.
func (s *Service) PreviewSubscription(req api.SubscriptionSet) (api.SubscriptionPreview, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.prof.Subscriptions, func(x profile.Subscription) bool { return x.Name == req.Name })
	if i < 0 {
		return api.SubscriptionPreview{}, errorf(api.CodeNotFound, "`linker sub list` shows subscriptions", "no subscription %q", req.Name)
	}
	before := s.prof.Subscriptions[i]
	after, err := edited(before, req)
	if err != nil {
		return api.SubscriptionPreview{}, err
	}
	view, renamed, dropped, err := s.subMapping(before, after)
	if err != nil {
		return api.SubscriptionPreview{}, err
	}
	out := api.SubscriptionPreview{Nodes: view, Total: len(view)}
	if out.Nodes == nil {
		out.Nodes = []profile.SubscriptionNode{}
	}
	for _, n := range view {
		if n.Kept {
			out.Kept++
		}
		if n.Name != n.Original {
			out.Renamed++
		}
	}
	for _, old := range slices.Sorted(maps.Keys(renamed)) {
		if where := s.refsWithSelection(old); len(where) > 0 {
			out.Follow = append(out.Follow, api.NodeRefChange{Name: old, NewName: renamed[old], Where: where})
		}
	}
	for _, old := range dropped {
		if where := s.refsWithSelection(old); len(where) > 0 {
			out.Lost = append(out.Lost, api.NodeRefChange{Name: old, Where: where})
		}
	}
	return out, nil
}

// refsWithSelection is nodeRefs plus the groups currently set to n.
func (s *Service) refsWithSelection(n string) []string {
	where := nodeRefs(s.prof, n)
	for g, m := range s.st.Selected {
		if m == n {
			where = append(where, "selected in "+g)
		}
	}
	return where
}

// SetSubscription changes a subscription's interval, filter, exclude,
// renames or flag. References to renamed nodes (groups, rules, nicknames,
// network policies, selections) follow the new names; references to
// dropped nodes are reported as warnings.
func (s *Service) SetSubscription(req api.SubscriptionSet) (api.Change, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.prof.Clone()
	i := slices.IndexFunc(p.Subscriptions, func(x profile.Subscription) bool { return x.Name == req.Name })
	if i < 0 {
		return api.Change{}, errorf(api.CodeNotFound, "`linker sub list` shows subscriptions", "no subscription %q", req.Name)
	}
	before := p.Subscriptions[i]
	after, err := edited(before, req)
	if err != nil {
		return api.Change{}, err
	}
	_, renamed, dropped, err := s.subMapping(before, after)
	if err != nil {
		return api.Change{}, err
	}
	newName := ""
	if req.NewName != nil && strings.TrimSpace(*req.NewName) != req.Name {
		newName = strings.TrimSpace(*req.NewName)
		if err := checkSubName(p, newName); err != nil {
			return api.Change{}, err
		}
		after.Name = newName
		renameSubRefs(p, req.Name, newName)
	}
	p.Subscriptions[i] = after
	if p.Nicknames != nil {
		p.Nicknames = maps.Clone(p.Nicknames)
	}
	renameRefs(p, renamed)
	if newName != "" {
		// The profile names the subscription anew before it is applied:
		// its cached nodes must answer to the new name for the reload, and
		// go back if the change fails or was only a dry run.
		s.subs[newName] = s.loadSub(req.Name)
	}
	var lost []string
	for _, old := range dropped {
		if where := s.refsWithSelection(old); len(where) > 0 {
			lost = append(lost, fmt.Sprintf("%s is no longer in the subscription but is used by %s", old, strings.Join(where, ", ")))
		}
	}
	sm := sum(api.SumSubChanged, "subscription %s changed", "name", req.Name)
	if len(renamed) > 0 {
		sm = sum(api.SumSubChangedRenamed, "subscription %s changed; %d node(s) renamed", "name", req.Name, "count", len(renamed))
	}
	if newName != "" {
		sm = sum(api.SumSubRenamed, "subscription %s renamed to %s", "name", req.Name, "to", newName)
	}
	ch, err := s.apply(p, req.DryRun, sm)
	if newName != "" && (err != nil || req.DryRun) {
		delete(s.subs, newName) // not renamed (after all)
	}
	if err != nil {
		return ch, err
	}
	if newName != "" && !req.DryRun {
		// Saved: the cache file follows the name too.
		if err := os.Rename(s.subPath(req.Name), s.subPath(newName)); err != nil && !errors.Is(err, os.ErrNotExist) {
			ch.Warnings = append(ch.Warnings, "the cached nodes could not be moved; `linker sub update` fetches them again")
		}
		delete(s.subs, req.Name)
	}
	if !req.DryRun {
		// Selections are the person's picks: they follow the new names
		// too. The reload captured them under the old names, so move them
		// now, live, without another reload.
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
	ch.Warnings = append(ch.Warnings, lost...)
	return ch, nil
}

// checkSubName: name can be a subscription's new name in p.
func checkSubName(p *profile.Profile, name string) error {
	if name == "" {
		return errorf(api.CodeBadRequest, "give the subscription a name", "empty subscription name")
	}
	if strings.ContainsAny(name, "\n\r") || utf8.RuneCountInString(name) > 64 {
		return errorf(api.CodeBadRequest, "one line, at most 64 characters", "subscription name %q", name)
	}
	if slices.ContainsFunc(p.Subscriptions, func(x profile.Subscription) bool { return x.Name == name }) {
		return errorf(api.CodeConflict, "pick another name", "a subscription is already named %q", name)
	}
	return nil
}

// renameSubRefs points p's references to subscription old at name: groups
// that use it, the current subscription (lines_from), the sources turned
// off (lines_off) and overrides scoped to it.
func renameSubRefs(p *profile.Profile, old, name string) {
	for i := range p.Groups {
		for j, u := range p.Groups[i].Use {
			if u == old {
				p.Groups[i].Use[j] = name
			}
		}
	}
	if p.LinesFrom == profile.LinesFromSubscription+old {
		p.LinesFrom = profile.LinesFromSubscription + name
	}
	for i, src := range p.LinesOff {
		if src == profile.LinesFromSubscription+old {
			p.LinesOff[i] = profile.LinesFromSubscription + name
		}
	}
	for i := range p.Overrides {
		if p.Overrides[i].Scope == profile.OverrideScopeSubscription+old {
			p.Overrides[i].Scope = profile.OverrideScopeSubscription + name
		}
	}
}
