package daemon

import (
	"slices"
	"strings"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/profile"
)

// SetLinesFrom sets which sources the main group and its automatic group
// take lines from. Without req.Enabled it is the current subscription:
// that source only (or every source). With it, one source is turned on or
// off and the others stay. If the main group's line is no longer in it,
// it moves to the fastest line left (the first when none was tested).
func (s *Service) SetLinesFrom(req api.LinesFromRequest) (api.Change, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	src := strings.TrimSpace(req.Source)
	if src == "all" {
		src = ""
	}
	name := strings.TrimPrefix(src, profile.LinesFromSubscription)
	switch {
	case src == "" && req.Enabled == nil:
	case src == profile.LinesFromProfile:
	case strings.HasPrefix(src, profile.LinesFromSubscription) && slices.ContainsFunc(s.prof.Subscriptions, func(x profile.Subscription) bool { return x.Name == name }):
	default:
		return api.Change{}, errorf(api.CodeNotFound, "use all, profile or subscription:<name> (`linker sub list` shows subscriptions)", "no source %q", req.Source)
	}
	p := s.prof.Clone()
	if req.Enabled == nil {
		p.LinesFrom, p.LinesOff = src, nil
	} else {
		r, err := s.resolve(s.prof)
		if err != nil {
			return api.Change{}, errorf(api.CodeInvalid, "", "%v", err)
		}
		sources := lineSources(s.prof, r)
		if !slices.ContainsFunc(sources, func(x api.LineSource) bool { return x.ID == src }) {
			return api.Change{}, errorf(api.CodeNotFound, "add lines by hand first (`linker node import`)", "no lines added by hand")
		}
		// Sources not listed now (no lines added by hand at the moment)
		// keep their entry, so they come back as they were.
		listed := map[string]bool{}
		var off []string
		left := 0
		for _, x := range sources {
			listed[x.ID] = true
			on := x.Enabled
			if x.ID == src {
				on = *req.Enabled
			}
			switch {
			case !on:
				off = append(off, x.ID)
			case x.Lines > 0:
				left++ // a source in use with no lines leaves the group empty
			}
		}
		if left == 0 {
			return api.Change{}, errorf(api.CodeInvalid, "turn on another source with lines first", "%s is the last source in use with lines", req.Source)
		}
		if s.prof.LinesFrom == "" {
			for _, x := range s.prof.LinesOff {
				if !listed[x] {
					off = append(off, x)
				}
			}
		}
		p.LinesFrom, p.LinesOff = "", off
	}
	r, err := s.resolve(p)
	if err != nil {
		return api.Change{}, errorf(api.CodeInvalid, "", "%v", err)
	}
	main := p.MainGroup()
	moved := ""
	if g, ok := r.Group(main); ok && g.Type == profile.GroupSelect && !r.DNSDetourPolicies()[main] {
		if cur := s.st.Selected[main]; cur != "" && !slices.Contains(g.Members, cur) {
			moved = s.fastestLine(g.Members, r.Sources)
		}
	}
	sm := linesSummary(src, name, req.Enabled, moved)
	if req.DryRun || moved == "" {
		return s.apply(p, req.DryRun, sm)
	}
	// The new line is chosen before the core restarts, so it starts on it.
	if s.st.Selected == nil {
		s.st.Selected = map[string]string{}
	}
	prev, had := s.st.Selected[main]
	s.st.Selected[main] = moved
	ch, err := s.apply(p, false, sm)
	if err != nil {
		if had {
			s.st.Selected[main] = prev
		} else {
			delete(s.st.Selected, main)
		}
		return ch, err
	}
	s.saveState()
	if s.core.Running() {
		_ = s.core.Select(main, moved)
	}
	return ch, nil
}

// linesSummary says what SetLinesFrom did.
func linesSummary(src, name string, enabled *bool, moved string) summary {
	manual := src == profile.LinesFromProfile
	switch {
	case enabled != nil && *enabled && manual:
		return sum(api.SumLinesManualOn, "the lines added by hand are in use again")
	case enabled != nil && *enabled:
		return sum(api.SumLinesSubOn, "the lines of subscription %s are in use again", "name", name)
	case enabled != nil && manual && moved == "":
		return sum(api.SumLinesManualOff, "the lines added by hand are left out")
	case enabled != nil && manual:
		return sum(api.SumLinesManualOffMoved, "the lines added by hand are left out; now using %s", "node", moved)
	case enabled != nil && moved == "":
		return sum(api.SumLinesSubOff, "the lines of subscription %s are left out", "name", name)
	case enabled != nil:
		return sum(api.SumLinesSubOffMoved, "the lines of subscription %s are left out; now using %s", "name", name, "node", moved)
	case src == "":
		return sum(api.SumLinesAll, "lines from every source")
	case manual && moved == "":
		return sum(api.SumLinesManual, "only the lines added by hand")
	case manual:
		return sum(api.SumLinesManualMoved, "only the lines added by hand; now using %s", "node", moved)
	case moved == "":
		return sum(api.SumLinesSub, "only the lines of subscription %s", "name", name)
	default:
		return sum(api.SumLinesSubMoved, "only the lines of subscription %s; now using %s", "name", name, "node", moved)
	}
}

// keepMainLine moves the main group to its fastest line left when the
// line it was on is gone (its subscription or node removed), rather than
// leave the core to fall back to the group's first member. Callers hold
// s.mu and call it after a successful, applied change.
func (s *Service) keepMainLine() *api.Selection {
	r, err := s.resolve(s.prof)
	if err != nil {
		return nil
	}
	main := s.prof.MainGroup()
	if r.DNSDetourPolicies()[main] {
		return nil // a lost protected selection must remain blocked
	}
	if _, overlaid := s.netOv.sel[main]; overlaid {
		return nil // a network policy chooses this group's line now
	}
	g, ok := r.Group(main)
	cur := s.st.Selected[main]
	if !ok || g.Type != profile.GroupSelect || cur == "" || slices.Contains(g.Members, cur) {
		return nil
	}
	moved := s.fastestLine(g.Members, r.Sources)
	if moved == "" {
		return nil
	}
	s.st.Selected[main] = moved
	if s.wantSel != nil {
		s.wantSel[main] = moved
	}
	s.saveState()
	if s.core.Running() {
		_ = s.core.Select(main, moved)
	}
	return &api.Selection{Group: main, Member: moved}
}

// fastestLine is the node among members with the lowest measured latency,
// else the first node; "" when there is none.
func (s *Service) fastestLine(members []string, sources map[string]string) string {
	delays := s.delays.fresh(time.Now())
	best, bestMS, first := "", 0, ""
	for _, m := range members {
		if _, node := sources[m]; !node {
			continue
		}
		if first == "" {
			first = m
		}
		if d, ok := delays[m]; ok && d.Error == "" && d.MS > 0 && (best == "" || d.MS < bestMS) {
			best, bestMS = m, d.MS
		}
	}
	if best != "" {
		return best
	}
	return first
}

// noSourceLeft clears lines_off when it leaves no source with lines in
// use (the source in use was removed): every line is used again, as when
// the subscription lines_from names is removed.
func (s *Service) noSourceLeft(p *profile.Profile) {
	if len(p.LinesOff) == 0 {
		p.LinesOff = nil
		return
	}
	r, err := s.resolve(p)
	if err != nil {
		return
	}
	for _, x := range lineSources(p, r) {
		if x.Enabled && x.Lines > 0 {
			return
		}
	}
	p.LinesOff = nil
}

// lineSources lists the sources of lines for Status: the lines added by
// hand (when there are any) and every subscription, each saying whether
// it is in use.
func lineSources(p *profile.Profile, r *profile.Resolved) []api.LineSource {
	subNames := map[string]bool{}
	for _, sub := range p.Subscriptions {
		subNames[sub.Name] = true
	}
	on, _ := p.LinesOn(subNames)
	count := map[string]int{}
	for _, src := range r.Sources {
		count[src]++
	}
	var out []api.LineSource
	if count[profile.LinesFromProfile] > 0 {
		out = append(out, api.LineSource{ID: profile.LinesFromProfile, Lines: count[profile.LinesFromProfile], Enabled: on(profile.LinesFromProfile)})
	}
	for _, sub := range p.Subscriptions {
		id := profile.LinesFromSubscription + sub.Name
		out = append(out, api.LineSource{ID: id, Name: sub.Name, Lines: count[id], Enabled: on(id)})
	}
	return out
}
