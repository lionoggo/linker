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
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/ruleset"
)

// Rule sets fetched from the internet: the profile's rule lists, the
// IP-ASN data its rules use, and the GeoIP / GeoSite data (geoip-cn,
// geosite-apple) the compiler adds. Linker downloads all of them to
// <home>/rulesets and the core loads its copies from there, reloading a
// file in place when it changes, except that a set shared by named DNS
// and connection resolution is validated and frozen at core startup.
// A geo set Linker has no copy of yet is normally downloaded by the core
// itself; once Linker has one it is used from the next reload on.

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
	if t.kind == "geoip" || t.kind == "geosite" || (t.kind == "list" && t.format != "" && t.format != profile.RuleSetList) {
		return "core"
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
	return out
}

// UpdateRuleSets downloads the named rule sets now (all when none), POST
// /v1/rulesets/update. A copy is replaced only by a download that checks
// out; a failure keeps the copy and records the error. The core is
// reloaded for a first copy or changed format of a set the config uses,
// or for changed contents of a set frozen for DNS policy.
func (s *Service) UpdateRuleSets(ctx context.Context, req api.RuleSetUpdate) (api.RuleSetUpdateResult, error) {
	return s.updateRuleSets(ctx, req.Names, req.DryRun, true)
}

// updateRuleSets is UpdateRuleSets; explicit is false for the background
// updates, which do not reload the core to switch a geo set from the
// core's download to Linker's copy (that waits for the next reload).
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
			out.ReloadReason, out.ReloadFor = reloadReason(first), first
		}
		return out, nil
	}
	s.updMu.Lock()
	defer s.updMu.Unlock()
	changed := map[string]bool{}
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
			s.event("rules", "rule set %s updated (%s)", t.name, l.Kind)
		} else {
			item.Error = scrubURLs(ruleListError(err), t.url)
			m := s.ruleListMeta(t.key)
			m.Error, m.TriedAt = item.Error, time.Now().UTC()
			s.saveRuleListMeta(t.key, m)
			s.event("rules", "rule set %s: update failed, the copy from before is kept: %s", t.name, item.Error)
		}
		out.Results = append(out.Results, item)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	reloaded, bound, err := s.reloadForRuleSetCopies(all, changed, explicit)
	if err != nil || len(reloaded) == 0 {
		return out, err
	}
	out.Reload, out.ReloadReason, out.ReloadFor = "reloaded", reloadReason(reloaded), reloaded
	if bound {
		out.ReloadReason = "updated DNS policy rule sets: validated and reloaded with the resolver bindings"
	}
	return out, nil
}

// reloadForRuleSetCopies is shared by both download APIs. Sets frozen
// for named DNS must be revalidated even if the filename did not change.
// Callers hold s.mu.
func (s *Service) reloadForRuleSetCopies(targets []ruleSetTarget, changed map[string]bool, explicit bool) ([]string, bool, error) {
	if s.compiledFiles == nil {
		return nil, false, nil
	}
	cur := s.ruleSetFiles(s.prof)
	dnsSets := dnsPolicyRuleSets(s.prof)
	var first []string
	bound := false
	for _, t := range targets {
		if dnsSets[t.key] && changed[t.key] {
			first = append(first, t.name)
			bound = true
			continue
		}
		if a, b := s.compiledFiles[t.key], cur[t.key]; a != b && b.Path != "" {
			geo := t.kind == "geoip" || t.kind == "geosite"
			if explicit || !geo {
				first = append(first, t.name)
			}
		}
	}
	if len(first) == 0 {
		return nil, false, nil // new geo copies wait for the next reload
	}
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
		var err error
		if running, err = s.coreRunningForDNSChange(); err != nil {
			return nil, bound, fail(err)
		}
	} else {
		// A protected Helper core that does not answer is not stopped:
		// apply queues the reload.
		var known bool
		running, known = s.autoRunStateLocked()
		running = running || !known
	}
	if !running {
		return nil, bound, nil // a stopped core loads the copies when it starts
	}
	ch, err := s.apply(s.prof, false, sum(api.SumRuleListsUpdated, "rule lists downloaded"))
	if err != nil {
		return nil, bound, fail(err)
	}
	if bound && !ch.Reloaded {
		// A Helper status change between probes must not report success.
		return nil, bound, fail(errorf(api.CodeUnavailable, "restart the core to load the updated rule sets", "DNS policy rule sets changed without a core reload"))
	}
	if !ch.Reloaded {
		return nil, false, nil
	}
	return first, bound, nil
}

func reloadReason(first []string) string {
	return fmt.Sprintf("first copy of %s: the core starts over to load it, which ends open connections; later updates reload in place", strings.Join(first, ", "))
}

// fetchRuleSet downloads t and checks it before anything is replaced: not
// larger than maxRuleSetBytes, a list Linker can read, and for the geo
// data a whole sing-box binary rule set.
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
	l, err := ruleset.Convert(body)
	if err != nil {
		return nil, err
	}
	if (t.kind == "geoip" || t.kind == "geosite") && l.Kind != "sing-box binary" {
		return nil, fmt.Errorf("not a sing-box binary rule set (%s)", l.Kind)
	}
	return l, nil
}

// dueRuleSets are the rule sets to download now: never downloaded, or
// older than their interval; a failed try waits ten minutes.
func (s *Service) dueRuleSets() []string {
	s.mu.Lock()
	all := s.ruleSetTargets(s.prof)
	s.mu.Unlock()
	var due []string
	now := time.Now()
	for _, t := range all {
		m := s.ruleListMeta(t.key)
		if m.Error != "" && now.Sub(m.TriedAt) < 10*time.Minute {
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
	prevIndexes := s.builtIndexes
	s.ruleFileOverride, s.checkOnlyBuild = override, true
	defer func() {
		s.ruleFileOverride, s.checkOnlyBuild = nil, false
		s.layers, s.ovr, s.modView = prevLayers, prevOvr, prevModView
		s.wantSel, s.builtRules, s.builtFiles, s.builtGeo, s.builtNamedDNS = prevWant, prevRules, prevFiles, prevGeo, prevNamed
		s.builtIndexes = prevIndexes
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
	return shortError(err)
}
