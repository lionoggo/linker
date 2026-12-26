package daemon

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/profile"
)

// Temporary rules last from a minute to a week.
const (
	tempMin = time.Minute
	tempMax = 7 * 24 * time.Hour
	// tempBatch: when an expiry needs a reload, the ones due within this
	// time end with it, so a few expiries make one reload.
	tempBatch = 30 * time.Second
	// tempEvery is how often expiries are looked for.
	tempEvery = 5 * time.Second
)

// tempEnd is when a temporary rule asked for at now ends: For is a
// duration (90m, 2h, 1d) and Until a time (RFC 3339).
func tempEnd(now time.Time, t api.Temporary) (time.Time, error) {
	var end time.Time
	switch {
	case t.For != "" && t.Until != "":
		return end, errorf(api.CodeBadRequest, "pass for or until, not both", "two ends given")
	case t.Until != "":
		u, err := time.Parse(time.RFC3339, t.Until)
		if err != nil {
			return end, errorf(api.CodeBadRequest, "until is a time such as 2026-12-01T23:59:00+08:00", "until %q: %v", t.Until, err)
		}
		end = u
	default:
		d, err := tempDuration(t.For)
		if err != nil {
			return end, errorf(api.CodeBadRequest, "use a duration such as 30m, 2h or 1d", "for %q: %v", t.For, err)
		}
		end = now.Add(d)
	}
	if d := end.Sub(now); d < tempMin || d > tempMax {
		return end, errorf(api.CodeBadRequest, "a temporary rule lasts from 1 minute to 7 days", "it would last %s", d.Round(time.Second))
	}
	return end, nil
}

// tempDuration reads a Go duration, or a number of days (2d).
func tempDuration(s string) (time.Duration, error) {
	if n, ok := strings.CutSuffix(strings.TrimSpace(s), "d"); ok {
		days, err := strconv.Atoi(n)
		if err != nil {
			return 0, err
		}
		return time.Duration(days) * 24 * time.Hour, nil
	}
	return time.ParseDuration(strings.TrimSpace(s))
}

func newLayerID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// untilText is how an end reads in English summaries.
func untilText(t time.Time) string { return t.Local().Format("Jan 2 15:04") }

// addTemp lays a temporary rule over the profile: l carries what it
// matches and where it goes (Matches, Via, Groups, Hosts, Subject) and sm
// what it does; it replaces another temporary rule about the same
// subject. The rule must work with the profile, or nothing changes.
// Callers hold s.mu.
func (s *Service) addTemp(l layer, sm summary, t api.Temporary, dry bool) (api.Change, error) {
	now := s.now()
	end, err := tempEnd(now, t)
	if err != nil {
		return api.Change{}, err
	}
	l.ID, l.Source, l.Created, l.Expires = newLayerID(), "temp", now, end
	l.Code, l.Args, l.Text = sm.code, sm.args, sm.text
	trial, _, _ := layOver(s.withOverlayMode(s.prof), []layer{l}, nil)
	if _, err := s.resolve(trial); err != nil {
		return api.Change{}, errorf(api.CodeInvalid, "", "%v", err)
	}
	prev := s.st.Layers
	s.st.Layers = append(slices.DeleteFunc(slices.Clone(prev), func(x layer) bool { return x.Subject == l.Subject }), l)
	out := sm
	out.text += " until " + untilText(end)
	out.args = mapsWith(sm.args, api.SumArgUntil, end.Format(time.RFC3339))
	ch, err := s.applyLayers(out, dry)
	if err != nil || dry {
		s.st.Layers = prev
		s.layerFixup()
		if err != nil {
			// applyLayers may have saved the new layer before its reload
			// failed: the rule is not kept, so neither is it on disk. Nor
			// is a reload scheduled for it.
			s.saveState()
			return api.Change{}, err
		}
	}
	tr := s.tempRule(l)
	ch.TemporaryRule = &tr
	return ch, nil
}

// applyLayers checks the profile with the layers as they are now and,
// unless dry, keeps them and reloads a running core. Callers hold s.mu.
func (s *Service) applyLayers(sm summary, dry bool) (api.Change, error) {
	_, res, _, err := s.build(s.prof)
	if err != nil {
		return api.Change{}, err
	}
	ch := sm.change(api.Change{DryRun: dry, Revision: s.rev, Warnings: res.Warnings})
	if dry {
		return ch, nil
	}
	// Every caller puts its change back on an error, so no reload is ever
	// scheduled from here: a Helper that does not say whether its core runs
	// refuses the change rather than keep it unloaded.
	running, known := s.autoRunStateLocked()
	if !known {
		return api.Change{}, errHelperStatusUnknown()
	}
	s.saveState()
	ch.Applied = true
	if running {
		if err := s.reloadLocked(sm.text, true); err != nil {
			// Every caller puts its change back on this error.
			return ch, actFirst(errorf(api.CodeUnavailable, "the change was not applied; fix the cause and try again (`linker core start` if the core stopped)", "reload: %v", err))
		}
		ch.Reloaded = true
	}
	return ch, nil
}

// layerFixup rebuilds the layer view after the layers were put back.
func (s *Service) layerFixup() { s.withLayers(s.withOverlayMode(s.prof)) }

// layerFixupIfStale is layerFixup, unless the last withLayers was such a
// fixup of the same profile, mode, layers and modules. Sites reads the
// layers on every call, and laying them over a large profile takes tens of
// milliseconds per module (#206). Callers hold s.mu.
func (s *Service) layerFixupIfStale() {
	key := s.layerKey()
	if s.fixedFor == key {
		return
	}
	s.layerFixup()
	s.fixedFor = key
}

// layerKey sums up what layerFixup depends on besides time: the profile,
// its mode, the temporary layers and each module (state and loaded rules).
func (s *Service) layerKey() string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s|%s|%d", s.rev, s.effectiveMode(s.prof), len(s.st.Layers))
	for _, m := range s.st.Modules {
		fmt.Fprintf(&b, "|%s,%t,%s,%d,%p", m.Name, m.Enabled, m.Via, m.Updated.UnixNano(), s.mods[m.Name])
	}
	return b.String()
}

// withOverlayMode is p with the network policy's mode only.
func (s *Service) withOverlayMode(p *profile.Profile) *profile.Profile {
	if m := s.effectiveMode(p); m != p.Mode {
		cp := *p
		cp.Mode = m
		return &cp
	}
	return p
}

func mapsWith(m map[string]string, k, v string) map[string]string {
	out := map[string]string{k: v}
	for a, b := range m {
		out[a] = b
	}
	return out
}

// tempRule is the API view of l. Callers hold s.mu.
func (s *Service) tempRule(l layer) api.TempRule {
	fb := s.layers.fallback[l.ID]
	var lines []string
	for _, m := range l.Matches {
		lines = append(lines, layerLine(m, l.Via))
	}
	return api.TempRule{ID: l.ID, Subject: l.Subject, Code: l.Code, Args: l.Args, Text: l.Text, Via: l.Via, Rules: lines,
		Created: l.Created, Expires: l.Expires, SwitchesLive: fb != "", Fallback: fb}
}

// TempRules lists the temporary rules in force, the soonest to end first.
func (s *Service) TempRules() api.TempRules {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := api.TempRules{Rules: []api.TempRule{}}
	for _, l := range s.liveLayers() {
		if l.Source == "temp" {
			out.Rules = append(out.Rules, s.tempRule(l))
		}
	}
	sort.Slice(out.Rules, func(i, j int) bool { return out.Rules[i].Expires.Before(out.Rules[j].Expires) })
	return out
}

// findTemp is the index of a live temporary rule. Callers hold s.mu.
func (s *Service) findTemp(id string) (int, error) {
	now := s.now()
	i := slices.IndexFunc(s.st.Layers, func(l layer) bool { return l.ID == id && l.Source == "temp" && l.live(now) })
	if i < 0 {
		return -1, errorf(api.CodeNotFound, "`linker temp list` shows them", "no temporary rule %q", id)
	}
	return i, nil
}

// subjectValue is what a subject names (chatgpt.com, Telegram, ai, ...).
func subjectValue(subject string) string {
	_, v, _ := strings.Cut(subject, ":")
	return v
}

// ExtendTemp moves a temporary rule's end: For from now, or Until. Only
// the end changes, so the core is not reloaded.
func (s *Service) ExtendTemp(req api.TempChange) (api.Change, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, err := s.findTemp(req.ID)
	if err != nil {
		return api.Change{}, err
	}
	end, err := tempEnd(s.now(), req.Temporary)
	if err != nil {
		return api.Change{}, err
	}
	subject := subjectValue(s.st.Layers[i].Subject)
	sm := sum(api.SumTempExtended, "temporary rule for %s now ends %s", "subject", subject, "until", untilText(end))
	sm.args["until"] = end.Format(time.RFC3339)
	ch := sm.change(api.Change{DryRun: req.DryRun, Revision: s.rev})
	if !req.DryRun {
		s.st.Layers[i].Expires = end
		s.saveState()
		ch.Applied = true
		s.event("rules", "%s", sm.text)
	}
	tr := s.tempRule(s.st.Layers[i])
	if req.DryRun {
		tr.Expires = end
	}
	ch.TemporaryRule = &tr
	return ch, nil
}

// RemoveTemp ends a temporary rule now, the way it would end by itself.
func (s *Service) RemoveTemp(req api.TempChange) (api.Change, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, err := s.findTemp(req.ID)
	if err != nil {
		return api.Change{}, err
	}
	l := s.st.Layers[i]
	sm := sum(api.SumTempRemoved, "temporary rule for %s removed", "subject", subjectValue(l.Subject))
	ch := sm.change(api.Change{DryRun: req.DryRun, Revision: s.rev})
	if req.DryRun {
		return ch, nil
	}
	running, known := s.autoRunStateLocked()
	reload := s.endLayers([]int{i}, false, running)
	s.saveState()
	ch.Applied = true
	if !reload {
		return ch, nil
	}
	// The removal is kept whatever happens next; a reload the Helper could
	// not answer for is retried (markReloadPendingLocked).
	switch {
	case !known:
		err := errHelperStatusUnknown()
		s.markReloadPendingLocked(sm.text, err, nil)
		return ch, errorf(api.CodeUnavailable, "the removal is kept; Linker reloads when the Linker Helper answers", "reload: %v", err)
	case running:
		if err := s.reloadLocked(sm.text, true); err != nil {
			if isHelperStateUnknown(err) {
				s.markReloadPendingLocked(sm.text, err, nil)
			}
			return ch, errorf(api.CodeUnavailable, "", "reload: %v", err)
		}
		ch.Reloaded = true
	}
	return ch, nil
}

// endLayers ends the layers at idx: a layer whose fallback is known
// switches to it in the running core, closing only its own connections;
// it is dropped at the next build. The others are dropped now, and the
// result says the core must reload. expired says they ran out (an event
// each) rather than were removed; running whether the core is known to
// run. Callers hold s.mu.
func (s *Service) endLayers(idx []int, expired, running bool) (reload bool) {
	for _, i := range idx {
		l := &s.st.Layers[i]
		group := tempGroupPrefix + l.ID
		fb := s.layers.fallback[l.ID]
		live := fb != "" && running && s.core.Select(group, fb) == nil
		if live {
			n := s.closeConns(func(c core.Connection) bool { return slices.Contains(c.Chain, group) })
			s.event("rules", "%s: back to %s; closed %d of its connections", l.Text, fb, n)
		} else {
			reload = true
		}
		l.Expired = true
		if expired {
			s.eventCode("rules", sum(api.EvTempExpired, "temporary rule for %s ended", "subject", subjectValue(l.Subject)))
		}
	}
	if reload {
		s.pruneLayers()
	}
	return reload
}

// pruneLayers drops ended layers from the state. Callers hold s.mu.
func (s *Service) pruneLayers() {
	now := s.now()
	s.st.Layers = slices.DeleteFunc(s.st.Layers, func(l layer) bool { return !l.live(now) })
}

// expireTemp ends the temporary rules that ran out. When one needs a
// reload, those running out within tempBatch end with it.
func (s *Service) expireTemp() {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	due := func(l layer, at time.Time) bool { return !l.Expired && !l.Expires.IsZero() && !at.Before(l.Expires) }
	var idx []int
	for i, l := range s.st.Layers {
		if due(l, now) {
			idx = append(idx, i)
		}
	}
	if len(idx) == 0 {
		return
	}
	// A Helper that does not answer its status RPC is not a stopped core:
	// the expiry then waits for a reload (markReloadPendingLocked).
	running, known := s.autoRunStateLocked()
	needsReload := false
	for _, i := range idx {
		if s.layers.fallback[s.st.Layers[i].ID] == "" || !running {
			needsReload = true
		}
	}
	if needsReload {
		for i, l := range s.st.Layers {
			if !slices.Contains(idx, i) && due(l, now.Add(tempBatch)) && s.layers.fallback[l.ID] == "" {
				idx = append(idx, i)
			}
		}
	}
	reload := s.endLayers(idx, true, running)
	s.saveState()
	if !reload {
		return
	}
	const summary = "temporary rules ended"
	switch {
	case !known:
		s.markReloadPendingLocked(summary, errHelperStatusUnknown(), nil)
	case running:
		if err := s.reloadLocked(summary, true); err != nil {
			s.lastErr = err.Error()
			if isHelperStateUnknown(err) {
				s.markReloadPendingLocked(summary, err, nil)
			}
		}
	}
}

// TempLoop ends temporary rules when they run out, and retries an
// automatic reload that waited for the Linker Helper.
func (s *Service) TempLoop(ctx context.Context) {
	t := time.NewTicker(tempEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.tempTick()
		}
	}
}

// tempTick is one TempLoop tick. expireTemp goes first: a reload it makes
// clears a waiting one, and one it cannot make postpones it, so a tick
// reloads at most once.
func (s *Service) tempTick() {
	s.expireTemp()
	s.retryPendingReload()
}

// tempSubjectErr: a route that cannot be temporary.
func tempSubjectErr(what string) error {
	return errorf(api.CodeBadRequest, "make it permanent instead (leave out for and until)", "%s cannot be temporary", what)
}
