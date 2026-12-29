package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/ruleset"
)

// Rule sets fetched from the internet: the profile's rule lists, the
// IP-ASN data its rules use, and the GeoIP / GeoSite data (geoip-cn,
// geosite-apple) the compiler adds. Linker downloads all of them to
// <home>/rulesets and the core loads its copies from there, reloading a
// file in place when it changes: an update cuts no connection, except that
// a set shared by named DNS and connection resolution is validated and
// frozen at core startup, so new contents reload the core. A core in
// the Linker Helper (enhanced mode) does not see such a change: the Helper
// gives it private copies made when it starts (helper.prepareConfig), so
// Linker hands the Helper the new contents (deliverRuleSets). When that
// fails, or the Helper is too old to take them, a rule list with new
// contents reloads the core (#361), while geo data waits for the next
// reload or update (deliverGeoSets) unless someone asked for this one. A set
// Linker has no copy of yet is an empty stand-in, so the core starts at
// once whatever the network; Linker fetches it in the background (directly,
// then through its own proxy) and its first copy reloads the core one time.
// A copy is used for as long as it exists (a failed update keeps it).

// GeoRuleSetEvery is how often the geo data updates.
var GeoRuleSetEvery = 72 * time.Hour

// maxRuleSetBytes is the largest rule set Linker downloads.
const maxRuleSetBytes = 32 << 20

// ruleSetTarget is one rule set Linker keeps a copy of.
type ruleSetTarget struct {
	key      string // cache key: the rule list's name, or the ASN / geo key
	name     string // the name shown and taken: list name, AS<n>, geoip-cn
	kind     string // list, asn, geoip, geosite
	url      string
	format   string // the profile's format, for lists
	interval string
	prefetch bool // explicitly requested for future use, not in this build
}

func (t ruleSetTarget) every() time.Duration {
	if d, err := time.ParseDuration(t.interval); err == nil && d > 0 {
		return d
	}
	if t.kind == "geoip" || t.kind == "geosite" {
		return GeoRuleSetEvery
	}
	return RuleListEvery
}

func (s *Service) geoIndexPath() string { return filepath.Join(s.home, "rulesets", "geo.json") }

// geoIndex is every geo set the config has used (tag -> URL): their copies
// are offered to the compiler.
func (s *Service) geoIndex() map[string]string {
	s.geoMu.Lock()
	defer s.geoMu.Unlock()
	m := map[string]string{}
	if b, err := os.ReadFile(s.geoIndexPath()); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

// noteGeoSets records the geo sets a build used.
func (s *Service) noteGeoSets(sets []compile.GeoSet) {
	s.geoMu.Lock()
	s.geoUsed = slices.Clone(sets)
	s.geoMu.Unlock()
	idx := s.geoIndex()
	added := false
	for _, g := range sets {
		if idx[g.Tag] != g.URL {
			idx[g.Tag], added = g.URL, true
		}
	}
	if !added {
		return
	}
	s.geoMu.Lock()
	defer s.geoMu.Unlock()
	b, _ := json.MarshalIndent(idx, "", "  ")
	_ = os.MkdirAll(filepath.Dir(s.geoIndexPath()), 0o700)
	_ = os.WriteFile(s.geoIndexPath(), b, 0o600)
}

// geoTargets are the geo sets the config uses (the last build's), else
// every one recorded.
func (s *Service) geoTargets() []ruleSetTarget {
	s.geoMu.Lock()
	used := slices.Clone(s.geoUsed)
	s.geoMu.Unlock()
	if used == nil {
		for tag, u := range s.geoIndex() {
			used = append(used, compile.GeoSet{Tag: tag, URL: u})
		}
	}
	sort.Slice(used, func(i, j int) bool { return used[i].Tag < used[j].Tag })
	out := make([]ruleSetTarget, 0, len(used))
	for _, g := range used {
		kind := "geosite"
		if strings.HasPrefix(g.Tag, "geoip-") {
			kind = "geoip"
		}
		out = append(out, ruleSetTarget{key: profile.GeoRuleSetName(g.Tag), name: g.Tag, kind: kind, url: g.URL, format: ruleset.FormatBinary})
	}
	return out
}

// ruleSetTargets are all of them: rule lists and ASN data from p, then the
// geo sets. Callers hold s.mu.
func (s *Service) ruleSetTargets(p *profile.Profile) []ruleSetTarget {
	var out []ruleSetTarget
	for _, rs := range p.DownloadRuleSets() {
		t := ruleSetTarget{key: rs.Name, name: rs.Name, kind: "list", url: rs.URL, format: rs.Format, interval: rs.Interval}
		if profile.IsASNRuleSet(rs.Name) {
			t.name, t.kind = "AS"+strings.TrimPrefix(rs.Name, profile.ASNRuleSetPrefix), "asn"
		}
		out = append(out, t)
	}
	out = append(out, s.geoTargets()...)
	for _, key := range slices.Sorted(maps.Keys(dnsPolicyRuleSets(p))) {
		if tag := strings.TrimPrefix(key, profile.GeoRuleSetName("")); strings.HasPrefix(tag, "geosite-") &&
			!slices.ContainsFunc(out, func(t ruleSetTarget) bool { return t.key == key }) {
			if target, ok := namedDNSGeoSiteTarget(tag); ok {
				out = append(out, target)
			}
		}
	}
	return out
}

func namedDNSGeoSiteTarget(tag string) (ruleSetTarget, bool) {
	category, ok := strings.CutPrefix(strings.ToLower(tag), "geosite-")
	if !ok || category == "" || strings.ContainsFunc(category, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '@')
	}) {
		return ruleSetTarget{}, false
	}
	tag = "geosite-" + category
	return ruleSetTarget{key: profile.GeoRuleSetName(tag), name: tag, kind: "geosite", url: compile.GeoSiteDataURL(category), format: ruleset.FormatBinary}, true
}

// loaded is what the core uses for t now (api.RuleSetInfo.Loaded).
func (s *Service) loaded(t ruleSetTarget) string {
	if _, ok := s.compiledFiles[t.key]; ok {
		return "local"
	}
	if s.compiledFiles == nil { // not built yet: a copy is used once it is
		if _, ok := s.ruleSetFiles(s.prof)[t.key]; ok {
			return "local"
		}
	}
	return "waiting"
}

// RuleSets lists the downloaded rule sets (GET /v1/rulesets).
func (s *Service) RuleSets() api.RuleSetList {
	s.mu.Lock()
	targets := s.ruleSetTargets(s.prof)
	loaded := make([]string, len(targets))
	for i, t := range targets {
		loaded[i] = s.loaded(t)
	}
	s.mu.Unlock()
	out := api.RuleSetList{RuleSets: make([]api.RuleSetInfo, 0, len(targets))}
	for i, t := range targets {
		m := s.ruleListMeta(t.key)
		info := api.RuleSetInfo{Name: t.name, Kind: t.kind, Source: sourceURL(t.url), Loaded: loaded[i], Format: m.Format,
			UpdatedAt: m.UpdatedAt, TriedAt: m.TriedAt, Error: scrubURLs(m.Error, t.url), Interval: shortDuration(t.every())}
		if m.Rules > 0 {
			info.Rules = m.Rules
		}
		if m.Format != "" {
			if fi, err := os.Stat(ruleListFile(s.ruleListBase(t.key), m.Format)); err == nil {
				info.Bytes = fi.Size()
			}
		}
		out.RuleSets = append(out.RuleSets, info)
	}
	out.HelperOutdated = s.ruleSetHelperOutdated()
	return out
}

// ruleSetHelperOutdated reports whether the core runs in a Linker Helper
// that cannot load a changed rule set in place; false when the Helper does
// not say. It reads only immutable state: callers need not hold s.mu.
func (s *Service) ruleSetHelperOutdated() bool {
	if !s.privateRuleSets() {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	has, err := s.helperUpdatesRuleSets(ctx)
	return err == nil && !has
}

// UpdateRuleSets downloads the named rule sets now (all when none), POST
// /v1/rulesets/update. A copy is replaced only by a download that checks
// out; a failure keeps the copy and records the error. The core is
// reloaded only for a first copy (or a changed format) of a set the
// config uses, and for changed contents of a set frozen for DNS policy:
// other changed contents reload in place. In the Linker Helper that takes
// a Helper with core.FeatureRuleSetUpdate, and contents a running core can
// load; else its core starts over for them too (loadRuleSetCopies).
func (s *Service) UpdateRuleSets(ctx context.Context, req api.RuleSetUpdate) (api.RuleSetUpdateResult, error) {
	return s.updateRuleSets(ctx, req.Names, req.DryRun, true)
}

// updateRuleSets is UpdateRuleSets; explicit is false for the background
// updates, which reload the core for a set's first copy (replacing its
// empty stand-in) and, in the Linker Helper, for a rule list's new
// contents that could not be loaded in place, but not for a geo copy with a
// new format or, in the Helper, new contents that could not be (those wait
// for the next reload).
func (s *Service) updateRuleSets(ctx context.Context, names []string, dry, explicit bool) (api.RuleSetUpdateResult, error) {
	s.mu.Lock()
	all := s.ruleSetTargets(s.prof)
	s.mu.Unlock()
	var todo []ruleSetTarget
	if len(names) == 0 {
		todo = all
	} else {
		for _, n := range names {
			i := slices.IndexFunc(all, func(t ruleSetTarget) bool { return strings.EqualFold(t.name, n) || t.key == n })
			if i < 0 {
				target, geo := namedDNSGeoSiteTarget(n)
				if !explicit || !geo {
					return api.RuleSetUpdateResult{}, errorf(api.CodeNotFound, "`linker ruleset list` shows the rule sets", "no rule set %q", n)
				}
				target.prefetch = true
				all = append(all, target) // prefetch a GeoSite before binding a resolver
				i = len(all) - 1
			}
			if !slices.ContainsFunc(todo, func(t ruleSetTarget) bool { return t.key == all[i].key }) {
				todo = append(todo, all[i])
			}
		}
	}
	out := api.RuleSetUpdateResult{Results: make([]api.RuleSetUpdateItem, 0, len(todo)), Reload: "none", DryRun: dry}
	if dry {
		s.mu.Lock()
		var first []string
		dnsSets := dnsPolicyRuleSets(s.prof)
		for _, t := range todo {
			out.Results = append(out.Results, api.RuleSetUpdateItem{Name: t.name})
			if !t.prefetch && s.compiledFiles != nil && s.core.Running() && (dnsSets[t.key] || s.loaded(t) != "local") {
				first = append(first, t.name)
			}
		}
		s.mu.Unlock()
		if len(first) > 0 && explicit {
			out.Reload = "would_reload"
			out.ReloadReason, out.ReloadFor = reloadReason(first, nil), first
		}
		return out, nil
	}
	s.updMu.Lock()
	defer s.updMu.Unlock()
	changed := map[string]bool{}
	s.ruleBusy.Store(true)
	defer s.ruleBusy.Store(false)
	for _, t := range todo {
		item := api.RuleSetUpdateItem{Name: t.name}
		l, err := s.fetchRuleSet(ctx, t)
		if err == nil {
			item.Changed, err = s.storeFetchedRuleList(t.key, l)
			changed[t.key] = item.Changed
		}
		if err == nil {
			if l.Rules > 0 {
				item.Rules = l.Rules
			}
			if fi, serr := os.Stat(ruleListFile(s.ruleListBase(t.key), l.Format)); serr == nil {
				item.Bytes = fi.Size()
			}
			s.noteRuleListStored(t)
			s.event("rules", "rule set %s updated (%s)", t.name, l.Kind)
		} else {
			item.Error = s.noteRuleListFailure(t, err)
			s.event("rules", "rule set %s: update failed, the copy from before is kept: %s", t.name, item.Error)
		}
		out.Results = append(out.Results, item)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	l, err := s.loadRuleSetCopies(all, changed, explicit)
	if err != nil || len(l.first)+len(l.stale) == 0 {
		return out, err
	}
	out.Reload, out.ReloadReason, out.ReloadFor = "reloaded", reloadReason(l.first, l.stale), append(l.first, l.stale...)
	if l.failed != nil {
		out.ReloadReason = fmt.Sprintf("new contents of %s: the core in the Linker Helper (enhanced mode) could not load them while running, so it started over to load them, which ends open connections (%v)", strings.Join(l.stale, ", "), l.failed)
	}
	if l.bound {
		out.ReloadReason = "updated DNS policy rule sets: validated and reloaded with the resolver bindings"
	}
	return out, nil
}

// reloadForRuleSetCopies is shared by both download APIs. Sets frozen
// for named DNS must be revalidated even if the filename did not change
// (bound). first are the sets loaded for a first copy, a new format or as
// frozen sets, stale those whose new contents a core in the Linker Helper
// did not load in place (staleSets). Both are empty when the core did not
// start over. Callers hold s.mu.
func (s *Service) reloadForRuleSetCopies(targets []ruleSetTarget, changed map[string]bool, explicit bool) (first, stale []string, bound bool, err error) {
	l, err := s.loadRuleSetCopies(targets, changed, explicit)
	return l.first, l.stale, l.bound, err
}

// ruleSetReload is why the core started over: what reloadForRuleSetCopies
// returns, and why the contents of stale were not loaded in place (nil when
// that was not tried).
type ruleSetReload struct {
	first, stale []string
	bound        bool
	failed       error
}

// loadRuleSetCopies is reloadForRuleSetCopies. Callers hold s.mu.
func (s *Service) loadRuleSetCopies(targets []ruleSetTarget, changed map[string]bool, explicit bool) (l ruleSetReload, err error) {
	if s.compiledFiles == nil {
		return l, nil
	}
	cur := s.ruleSetFiles(s.prof)
	dnsSets := dnsPolicyRuleSets(s.prof)
	old := s.staleSets(cur)
	var first []string
	var stale, geoStale []*ruleSetDelivery // geoStale never restarts the core
	bound := false
	for _, t := range targets {
		if dnsSets[t.key] && changed[t.key] {
			first = append(first, t.name)
			bound = true
			continue
		}
		geo := t.kind == "geoip" || t.kind == "geosite"
		if a, b := s.compiledFiles[t.key], cur[t.key]; a != b && b.Path != "" {
			// A first copy replaces an empty stand-in: load it now. A geo
			// copy in a new format waits for the next reload unless asked.
			if explicit || !geo || a.Path == "" {
				first = append(first, t.name)
			}
		} else if d := (&ruleSetDelivery{name: t.name, path: cur[t.key].Path}); old[t.key] {
			if explicit || !geo {
				stale = append(stale, d)
			} else if now, err := os.Stat(d.path); err == nil && !sameCopy(s.geoTried[d.path], now) {
				geoStale = append(geoStale, d)
			}
		}
	}
	if len(first)+len(stale)+len(geoStale) == 0 {
		return l, nil // nothing new, or geo copies that wait for the next reload
	}
	l.bound = bound
	fail := func(err error) error {
		if bound {
			if !s.dnsReloadSuspended {
				err = s.failDNSReload(err, true)
			}
			s.lastErr = err.Error()
		}
		return err
	}
	var running bool
	if bound {
		if running, err = s.coreRunningForDNSChange(); err != nil {
			return l, fail(err)
		}
	} else {
		// A protected Helper core that does not answer is not stopped:
		// apply queues the reload.
		var known bool
		running, known = s.autoRunStateLocked()
		running = running || !known
	}
	if !running {
		return l, nil // a stopped core loads the copies when it starts
	}
	// The core starts over for any of first, and then loads the rest too.
	var u core.RuleSetUpdater
	if len(first) == 0 {
		u = s.ruleSetUpdater()
	}
	ctx, cancel := context.WithTimeout(context.Background(), ruleSetDeliveryTimeout)
	defer cancel()
	if u != nil {
		l.failed = s.deliverRuleSets(ctx, u, stale, true)
	}
	var left []string // of stale
	for _, d := range stale {
		if !d.loaded {
			left = append(left, d.name)
		}
	}
	if len(first)+len(left) == 0 {
		if u != nil && len(geoStale) > 0 {
			s.deliverGeoSets(ctx, u, geoStale)
		}
		return l, nil // loaded in place, or geo data that waits
	}
	if l.failed != nil {
		s.event("rules", "the running core did not load new contents of %s, so it has to start over: %v", strings.Join(left, ", "), l.failed)
	}
	ch, err := s.apply(s.prof, false, sum(api.SumRuleListsUpdated, "rule lists downloaded"))
	if err != nil {
		return l, fail(err)
	}
	if bound && !ch.Reloaded {
		// A Helper status change between probes must not report success.
		return l, fail(errorf(api.CodeUnavailable, "restart the core to load the updated rule sets", "DNS policy rule sets changed without a core reload"))
	}
	if !ch.Reloaded {
		return l, nil
	}
	l.first, l.stale = first, left
	return l, nil
}

// ruleSetUpdater is the core, if it runs in a Linker Helper that takes new
// contents for a running rule set; nil when the Helper is older, or does
// not answer.
func (s *Service) ruleSetUpdater() core.RuleSetUpdater {
	u, ok := s.core.(core.RuleSetUpdater)
	if !ok {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if has, err := s.helperUpdatesRuleSets(ctx); err != nil || !has {
		return nil
	}
	return u
}

// helperUpdatesRuleSets asks the Linker Helper for
// core.FeatureRuleSetUpdate. An error means that it did not answer.
func (s *Service) helperUpdatesRuleSets(ctx context.Context) (bool, error) {
	h, ok := s.core.(interface {
		HelperStatus(context.Context) (core.HelperStatus, error)
	})
	if !ok {
		return s.helperHas(core.FeatureRuleSetUpdate), nil
	}
	st, err := h.HelperStatus(ctx)
	return slices.Contains(st.Features, core.FeatureRuleSetUpdate), err
}

// ruleSetDeliveries is how many rule sets deliverRuleSets hands over at
// once, as many as the Helper receives.
const ruleSetDeliveries = 4

// ruleSetDeliveryTimeout is how long the deliveries of one update may take:
// changing anything else waits meanwhile, as it does while the core starts
// over.
var ruleSetDeliveryTimeout = 15 * time.Second

// ruleSetDelivery is a rule set with new contents for the running core.
type ruleSetDelivery struct {
	name, path string
	// tried is the file that was read, nil when it was not this one's turn.
	tried os.FileInfo
	// loaded: the core matches with it. Else err says why not, when tried.
	loaded bool
	err    error
}

// deliverRuleSets hands the Linker Helper the new contents of rule sets its
// core runs with (staleSets) and returns the first failure. With all, any
// failure ends the other deliveries too, since the core has to start over
// then. Without, it concerns its set alone, unless it is one the next would
// most likely meet as well (deliveriesEnd). Callers hold s.mu.
func (s *Service) deliverRuleSets(ctx context.Context, u core.RuleSetUpdater, sets []*ruleSetDelivery, all bool) (err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	late := fmt.Errorf("the Linker Helper took longer than %v", ruleSetDeliveryTimeout)
	var next atomic.Int64
	var once sync.Once
	var wg sync.WaitGroup
	for range min(ruleSetDeliveries, len(sets)) {
		wg.Go(func() {
			for ctx.Err() == nil {
				i := int(next.Add(1)) - 1
				if i >= len(sets) {
					return
				}
				d := sets[i]
				d.tried, d.err = deliverRuleSet(ctx, u, s.runSetFiles[d.path], d.path)
				if d.loaded = d.err == nil; d.loaded {
					continue
				}
				if errors.Is(ctx.Err(), context.DeadlineExceeded) {
					d.err = late
				}
				once.Do(func() { err = fmt.Errorf("%s: %w", d.name, d.err) })
				switch {
				case all:
					cancel()
				case deliveriesEnd(d.err):
					next.Store(int64(len(sets)))
				}
			}
		})
	}
	wg.Wait()
	for _, d := range sets {
		if d.loaded {
			set := s.runSetFiles[d.path]
			set.FileInfo = d.tried
			s.runSetFiles[d.path] = set
		} else if err == nil { // out of time between two of them
			err = late
		}
	}
	return err
}

// deliveriesEnd reports a failure of the Helper or its core rather than of
// one rule set: the core did not confirm the contents, or there was no
// answer.
func deliveriesEnd(err error) bool {
	var re *core.RuleSetError
	return !errors.As(err, &re) || re.Code == core.RuleSetUnconfirmed
}

// deliverGeoSets hands over geo data that a background update brought. It
// never restarts the core. Contents it cannot take wait for its next start
// and are not tried again until then, unless someone asks for an update.
// After trouble with the Helper or its core (deliveriesEnd), which says
// nothing about the contents, the next update tries again. Callers hold s.mu.
func (s *Service) deliverGeoSets(ctx context.Context, u core.RuleSetUpdater, sets []*ruleSetDelivery) {
	err := s.deliverRuleSets(ctx, u, sets, false)
	if err == nil {
		return
	}
	var refused, why, later []string
	var trouble error
	for _, d := range sets {
		switch {
		case d.loaded:
		case d.err != nil && !deliveriesEnd(d.err):
			refused = append(refused, d.name)
			why = append(why, fmt.Sprintf("%s: %v", d.name, d.err))
			if s.geoTried == nil {
				s.geoTried = map[string]os.FileInfo{}
			}
			s.geoTried[d.path] = d.tried
		default:
			later = append(later, d.name)
			if trouble == nil && d.err != nil {
				trouble = fmt.Errorf("%s: %w", d.name, d.err)
			}
		}
	}
	if len(refused) > 0 {
		s.event("rules", "the running core keeps the previous contents of %s until it starts again: %s", strings.Join(refused, ", "), strings.Join(why, "; "))
	}
	if len(later) > 0 {
		if trouble == nil { // out of time before their turn
			trouble = err
		}
		s.event("rules", "the running core keeps the previous contents of %s until the next update tries again: %v", strings.Join(later, ", "), trouble)
	}
}

// deliverRuleSet hands over one rule set and returns the file it read,
// which may already be a newer one than staleSets saw, and may have been
// replaced since.
func deliverRuleSet(ctx context.Context, u core.RuleSetUpdater, set runSetFile, path string) (os.FileInfo, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	return fi, u.UpdateRuleSet(ctx, set.tag, set.format, fi.Size(), f)
}

// reloadReason says why the core starts over: sets that got their first
// copy, and sets whose new contents the Helper's core cannot load in place.
func reloadReason(first, changed []string) string {
	var why []string
	if len(first) > 0 {
		why = append(why, fmt.Sprintf("first copy of %s: the core starts over to load it, which ends open connections; later updates reload in place", strings.Join(first, ", ")))
	}
	if len(changed) > 0 {
		why = append(why, fmt.Sprintf("new contents of %s: the core runs in the Linker Helper (enhanced mode) with its own copies, so it starts over to load them, which ends open connections", strings.Join(changed, ", ")))
	}
	return strings.Join(why, "; ")
}

// runSetFile is a rule set file as the running core loaded it, with the tag
// and format its config gives it.
type runSetFile struct {
	os.FileInfo
	tag, format string
}

// configSetFiles stats the rule set files cfg loads, by path.
func configSetFiles(cfg []byte) map[string]runSetFile {
	var c struct {
		Route struct {
			RuleSet []struct{ Type, Tag, Format, Path string } `json:"rule_set"`
		} `json:"route"`
	}
	_ = json.Unmarshal(cfg, &c)
	out := map[string]runSetFile{}
	for _, rs := range c.Route.RuleSet {
		if rs.Type != "local" || rs.Path == "" {
			continue
		}
		if fi, err := os.Stat(rs.Path); err == nil {
			out[rs.Path] = runSetFile{fi, rs.Tag, rs.Format}
		}
	}
	return out
}

// privateRuleSets reports whether the core runs on private copies of the
// rule set files, which the Linker Helper made when it started. A core in
// this process watches the files and reloads them by itself; so does the
// one enhanced mode uses on Windows.
func (s *Service) privateRuleSets() bool {
	if c, ok := s.core.(interface{ PrivateRuleSets() bool }); ok {
		return c.PrivateRuleSets()
	}
	sw, ok := s.core.(switcher)
	return ok && sw.Remoted()
}

// staleSets are the sets in files (cache keys) that the running core loaded
// and whose file was replaced since. Only a core with private copies of the
// files has any (privateRuleSets): later contents reach it only through
// deliverRuleSets.
// Callers hold s.mu.
func (s *Service) staleSets(files map[string]compile.LocalRuleSet) map[string]bool {
	if !s.privateRuleSets() {
		return nil
	}
	stale := map[string]bool{}
	for key, f := range files {
		was, loaded := s.runSetFiles[f.Path]
		if !loaded {
			continue
		}
		// storeRuleList replaces a file only when its contents change, with
		// a new file: comparing identity and time needs no reading.
		now, err := os.Stat(f.Path)
		if err == nil && !sameCopy(was.FileInfo, now) {
			stale[key] = true
		}
	}
	return stale
}

// sameCopy reports that a rule set file (nil for none) was not replaced since: a and
// b are the same one, unchanged.
func sameCopy(a, b os.FileInfo) bool {
	return a != nil && os.SameFile(a, b) && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

// fetchRuleSet downloads t and checks it before anything is replaced: not
// larger than maxRuleSetBytes, a list Linker can read, for the geo data a
// whole sing-box binary rule set, and for a rule list contents that look
// like that list (checkRuleListUpdate). A rule list comes back in the form
// it is stored in.
func (s *Service) fetchRuleSet(ctx context.Context, t ruleSetTarget) (*ruleset.List, error) {
	body, err := s.downloadAny(ctx, t.url)
	if err != nil {
		return nil, err
	}
	if len(body) >= maxRuleSetBytes {
		return nil, fmt.Errorf("larger than %d MB", maxRuleSetBytes>>20)
	}
	if t.kind == "asn" {
		if _, err := ruleset.ASNPrefixes(body); err != nil {
			return nil, err
		}
	}
	l, err := convertRuleList(t.url, body)
	if err != nil {
		return nil, err
	}
	if (t.kind == "geoip" || t.kind == "geosite") && l.Kind != "sing-box binary" {
		return nil, fmt.Errorf("not a sing-box binary rule set (%s)", l.Kind)
	}
	if t.kind == "list" {
		l = compactRuleList(t.key, l)
		if err := s.checkRuleListUpdate(t, body, l); err != nil {
			return nil, err
		}
	}
	return l, nil
}

// ruleDataState is Status.RuleData: the sets the running config stands in
// for that still have no copy. Callers hold s.mu.
func (s *Service) ruleDataState(running bool) *api.RuleDataState {
	if !running || len(s.runPending) == 0 {
		return nil
	}
	var st api.RuleDataState
	for _, key := range s.runPending {
		m := s.ruleListMeta(key)
		if m.Format != "" {
			continue
		}
		st.Pending = append(st.Pending, ruleSetDisplayName(key))
		if st.Error == "" {
			st.Error = m.Error
		}
	}
	if len(st.Pending) == 0 {
		return nil
	}
	st.Downloading = s.ruleBusy.Load()
	return &st
}

// ruleSetDisplayName is the name GET /v1/rulesets shows for a cache key.
func ruleSetDisplayName(key string) string {
	switch {
	case profile.IsGeoRuleSet(key):
		return strings.TrimPrefix(key, profile.GeoRuleSetPrefix)
	case profile.IsASNRuleSet(key):
		return "AS" + strings.TrimPrefix(key, profile.ASNRuleSetPrefix)
	}
	return key
}

// dueRuleSets are the rule sets to download now: never downloaded, or
// older than their interval. A failed try waits ten minutes, or one
// minute for a set Linker has no copy of yet (its rules match nothing
// meanwhile; once a line works the next try goes through it). A rule list
// whose update was held back waits for its interval: the address answered,
// and will most likely answer the same.
func (s *Service) dueRuleSets() []string {
	s.mu.Lock()
	all := s.ruleSetTargets(s.prof)
	s.mu.Unlock()
	var due []string
	now := time.Now()
	for _, t := range all {
		m := s.ruleListMeta(t.key)
		wait := 10 * time.Minute
		if m.Format == "" {
			wait = time.Minute
		} else if m.Held != "" {
			wait = t.every()
		}
		if m.Error != "" && now.Sub(m.TriedAt) < wait {
			continue
		}
		if m.Format == "" || now.Sub(m.UpdatedAt) >= t.every() {
			due = append(due, t.key)
		}
	}
	return due
}

// shortDuration is d without empty units: 72h, 1h30m, 90s.
func shortDuration(d time.Duration) string {
	out := d.String()
	if strings.HasSuffix(out, "m0s") {
		out = strings.TrimSuffix(out, "0s")
	}
	if strings.HasSuffix(out, "h0m") {
		out = strings.TrimSuffix(out, "0m")
	}
	return out
}

// sourceURL is where a rule set comes from, without anything that may be
// a token: scheme://host/… (a path, even a file name, can be one).
func sourceURL(raw string) string { return MaskURL(raw) }

// storeFetchedRuleList stores a downloaded copy l of key like
// storeRuleList. Whether a named DNS policy uses the set is decided here,
// under s.mu, from the profile in force now: it may have changed while the
// copy downloaded. Such a set accepts only domain rules, so a new copy is
// checked first as a candidate file of its own (checkRuleListCandidateLocked)
// and replaces the stored copy only when the configuration builds with it.
// Until then, and when it does not, the stored copy and its metadata stay
// as they are: no reader sees an unchecked copy, and the running core is
// not suspended for it. Callers hold s.updMu but not s.mu.
func (s *Service) storeFetchedRuleList(key string, l *ruleset.List) (bool, error) {
	l = compactRuleList(key, l) // before s.mu: parsing a large list takes a while
	s.mu.Lock()
	defer s.mu.Unlock()
	if !dnsPolicyRuleSets(s.prof)[key] {
		return s.storeRuleList(key, l)
	}
	// The copy in use is the file of the format its metadata names: a file
	// of the other format may be an old, unused one with the same bytes.
	inUse := s.ruleListMeta(key).Format
	if inUse == l.Format {
		if old, err := os.ReadFile(ruleListFile(s.ruleListBase(key), l.Format)); err == nil && bytes.Equal(old, l.Data) {
			return s.storeRuleList(key, l) // the copy in use itself: nothing new to check
		}
	}
	if err := s.checkRuleListCandidateLocked(key, l); err != nil {
		return false, &dnsRuleListRejected{"the update cannot be used by a named DNS policy, so the previous copy is kept: " + err.Error()}
	}
	changed, err := s.storeRuleList(key, l)
	// A new format is a new copy for the core, even when a file of that
	// format with these bytes was already there: report it, so the frozen
	// set is reloaded.
	return err == nil && (changed || inUse != l.Format), err
}

// ruleListCandidateDir holds candidate copies while they are checked: a
// folder of their own in Linker's home, apart from the copies the core
// loads and watches.
func (s *Service) ruleListCandidateDir() string {
	return filepath.Join(s.home, "rulesets", ".candidates")
}

// checkRuleListCandidateLocked checks the current configuration with key's
// copy replaced by l, written to a candidate file that is removed
// afterwards (checkBuildLocked). The error names no resolver URL. Callers
// hold s.mu.
func (s *Service) checkRuleListCandidateLocked(key string, l *ruleset.List) error {
	dir := s.ruleListCandidateDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("cannot prepare the candidate copy: %w", err)
	}
	f, err := os.CreateTemp(dir, "candidate-*"+filepath.Ext(ruleListFile("", l.Format)))
	if err != nil {
		return fmt.Errorf("cannot prepare the candidate copy: %w", err)
	}
	name := f.Name()
	defer os.Remove(name)
	_, err = f.Write(l.Data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("cannot write the candidate copy: %w", err)
	}
	if err := s.checkBuildLocked(map[string]compile.LocalRuleSet{key: {Path: name, Format: l.Format}}); err != nil {
		return errors.New(redactDNSURLs(err.Error(), s.prof))
	}
	return nil
}

// checkBuildLocked builds and checks the current configuration (the same
// compiler and core check as build) with the rule set files in override,
// and changes no state: layers that ended are left out but stay for
// expireTemp, nothing is noted or saved, and the views and results a build
// records for the core to load (layers, overrides, modules, selections,
// rule layers, files, geo sets) are put back. Callers hold s.mu.
func (s *Service) checkBuildLocked(override map[string]compile.LocalRuleSet) error {
	_, err := s.checkOnlyBuildLocked(s.prof, override)
	return err
}

// checkOnlyBuildLocked builds p as checkBuildLocked does (no state
// changes, no tailnet folders, no check for the Tailscale app) and returns
// the configuration. Callers hold s.mu.
func (s *Service) checkOnlyBuildLocked(p *profile.Profile, override map[string]compile.LocalRuleSet) ([]byte, error) {
	prevLayers, prevOvr, prevModView := s.layers, s.ovr, s.modView
	prevWant, prevRules, prevFiles, prevGeo, prevNamed := s.wantSel, s.builtRules, s.builtFiles, s.builtGeo, s.builtNamedDNS
	prevIndexes, prevLines, prevULA := s.builtIndexes, s.builtRuleLines, s.builtULA
	prevFetch, prevPending := s.builtFetch, s.builtPending
	prevDevices, prevDeviceNet := s.builtDeviceFallback, s.builtDeviceNetwork
	prevPlan, prevBound, prevSources := s.lanGW.plan, s.lanBound, s.lanSources
	s.ruleFileOverride, s.checkOnlyBuild = override, true
	defer func() {
		s.ruleFileOverride, s.checkOnlyBuild = nil, false
		s.layers, s.ovr, s.modView = prevLayers, prevOvr, prevModView
		s.wantSel, s.builtRules, s.builtFiles, s.builtGeo, s.builtNamedDNS = prevWant, prevRules, prevFiles, prevGeo, prevNamed
		s.builtIndexes, s.builtRuleLines, s.builtULA = prevIndexes, prevLines, prevULA
		s.builtFetch, s.builtPending = prevFetch, prevPending
		s.builtDeviceFallback, s.builtDeviceNetwork = prevDevices, prevDeviceNet
		s.lanGW.plan, s.lanBound, s.lanSources = prevPlan, prevBound, prevSources
	}()
	_, _, cfg, err := s.build(p)
	return cfg, err
}

// dnsRuleListRejected is a downloaded copy that a named DNS policy cannot
// use. Its whole text is the result: shortError would drop the part that
// says the previous copy is kept.
type dnsRuleListRejected struct{ msg string }

func (e *dnsRuleListRejected) Error() string { return e.msg }

func ruleListError(err error) string {
	var rejected *dnsRuleListRejected
	if errors.As(err, &rejected) {
		return rejected.msg
	}
	var held *ruleListHeld
	if errors.As(err, &held) {
		return held.msg
	}
	return shortError(err)
}
