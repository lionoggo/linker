package daemon

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/region"
	"github.com/chenhg5/linker/internal/rulematch"
	"github.com/chenhg5/linker/internal/ruleset"
)

// A site category is a kind of site people route as one: AI tools,
// streaming, ... Each is a few rule lines over community-maintained lists
// (sing-geosite) that update by themselves; the app names them.
type siteCategory struct {
	ID    string
	Rules []string // TYPE,VALUE[,no-resolve], without the policy
}

// SiteCategories lists the categories in the order the app shows them.
var SiteCategories = append([]siteCategory{
	{"ai", []string{"GEOSITE,category-ai-!cn"}},
	{"google", []string{"GEOSITE,google"}},
	{"streaming", []string{"GEOSITE,youtube", "GEOSITE,netflix", "GEOSITE,disney", "GEOSITE,hbo", "GEOSITE,primevideo", "GEOSITE,spotify"}},
	{"social", []string{"GEOSITE,twitter", "GEOSITE,facebook", "GEOSITE,instagram", "GEOSITE,whatsapp", "GEOSITE,discord", "GEOSITE,tiktok"}},
	{"telegram", []string{"GEOSITE,telegram",
		"IP-CIDR,91.108.0.0/16,no-resolve", "IP-CIDR,149.154.160.0/20,no-resolve", "IP-CIDR,95.161.64.0/20,no-resolve", "IP-CIDR,185.76.151.0/24,no-resolve",
		"IP-CIDR,2001:b28:f23d::/48,no-resolve", "IP-CIDR,2001:b28:f23f::/48,no-resolve", "IP-CIDR,2001:67c:4e8::/48,no-resolve"}},
	{"github", []string{"GEOSITE,github"}},
	{"microsoft", []string{"GEOSITE,microsoft"}},
	{"apple", []string{"GEOSITE,apple"}},
	{"games", []string{"GEOSITE,steam"}},
	{"ads", []string{"GEOSITE,category-ads-all"}},
}, regionCategories()...)

// regionCategories are the sites of each country Linker has default rules
// for ("cn", "ru", "ir"): a new profile sends one of them directly.
func regionCategories() []siteCategory {
	var out []siteCategory
	for _, r := range region.All {
		out = append(out, siteCategory{r.ID, r.Rules})
	}
	return out
}

// placeRank orders categories in the rule list: ad blocking first (an ad
// host may also belong to a service), the sites of a country last (the
// broadest).
func placeRank(id string) int {
	if id == "ads" {
		return -1
	}
	return slices.IndexFunc(SiteCategories, func(c siteCategory) bool { return c.ID == id })
}

// ruleKey identifies a rule line by type and value, ignoring the policy.
func ruleKey(typ, value string) string { return strings.ToUpper(typ) + "," + strings.ToLower(value) }

func catSpec(spec string) (typ, value string, noResolve bool) {
	f := strings.Split(spec, ",")
	return f[0], f[1], len(f) > 2 && f[2] == "no-resolve"
}

func catLine(spec, policy string) string {
	typ, value, nr := catSpec(spec)
	line := typ + "," + value + "," + policy
	if nr {
		line += ",no-resolve"
	}
	return line
}

// categoryOf maps rule keys to the category that writes them.
func categoryOf() map[string]string {
	m := map[string]string{}
	for _, c := range SiteCategories {
		for _, spec := range c.Rules {
			typ, value, _ := catSpec(spec)
			m[ruleKey(typ, value)] = c.ID
		}
	}
	return m
}

// routeName describes a rule's policy as a route (see api.SiteRoute).
func routeName(p *profile.Profile, policy string, isNode func(string) bool) string {
	switch policy {
	case "":
		return "off"
	case profile.PolicyReject:
		return "reject"
	}
	r := routeOf(p, policy, isNode)
	if r == "follow" {
		return "off"
	}
	return r
}

// Sites describes routing in plain terms.
func (s *Service) Sites() api.Sites {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.prof
	cats := categoryOf()
	gone := s.goneLines()
	isNode := withGone(s.nodeLookup(), gone)
	policies := map[string][]string{} // category -> policy of each of its lines present
	out := api.Sites{Categories: []api.SiteCategory{}, Sites: []api.SiteRule{}, Lists: []api.RuleListInfo{}}
	listRoute := map[string]string{}
	if len(s.st.Modules) > 0 {
		s.layerFixupIfStale() // which modules' rules are in use (s.modView)
	}
	decides := s.moduleDecider()
	for _, line := range p.Rules {
		r, err := profile.ParseRule(line)
		if err != nil {
			continue
		}
		if id, ok := cats[ruleKey(r.Type, r.Value)]; ok {
			policies[id] = append(policies[id], r.Policy)
			continue
		}
		switch r.Type {
		case profile.RuleDomainSuffix, profile.RuleDomain:
			out.Sites = append(out.Sites, api.SiteRule{Domain: r.Value, Exact: r.Type == profile.RuleDomain,
				SiteRoute: api.SiteRoute{Route: routeName(p, r.Policy, isNode), Policy: r.Policy, OverriddenBy: decides(r.Type, r.Value), Gone: goneInfo(gone, r.Policy)}})
		case profile.RuleRuleSet:
			if _, seen := listRoute[r.Value]; !seen {
				listRoute[r.Value] = r.Policy
			}
		case profile.RuleMatch:
			out.Final = api.SiteRoute{Route: routeName(p, r.Policy, isNode), Policy: r.Policy, Gone: goneInfo(gone, r.Policy)}
		}
	}
	for _, c := range SiteCategories {
		sc := api.SiteCategory{ID: c.ID, Rules: c.Rules, SiteRoute: api.SiteRoute{Route: "off"}}
		if ps := policies[c.ID]; len(ps) > 0 {
			sc.Policy = ps[0]
			sc.Route = routeName(p, ps[0], isNode)
			sc.Gone = goneInfo(gone, ps[0])
			if len(ps) != len(c.Rules) || slices.ContainsFunc(ps, func(x string) bool { return x != ps[0] }) {
				sc.Route = "custom" // some of its lines, or lines that disagree
			}
			typ, value, _ := catSpec(c.Rules[0])
			sc.OverriddenBy = decides(typ, value)
		}
		out.Categories = append(out.Categories, sc)
	}
	for _, rs := range p.RuleSets {
		m := s.ruleListMeta(rs.Name)
		info := api.RuleListInfo{Name: rs.Name, URL: rs.URL, Format: rs.Format, Interval: rs.Interval,
			Kind: m.Kind, Rules: m.Rules, Skipped: m.Skipped, UpdatedAt: m.UpdatedAt, Error: m.Error,
			SiteRoute: api.SiteRoute{Route: "off"}}
		if pol, ok := listRoute[rs.Name]; ok {
			info.SiteRoute = api.SiteRoute{Route: routeName(p, pol, isNode), Policy: pol, OverriddenBy: decides(profile.RuleRuleSet, rs.Name), Gone: goneInfo(gone, pol)}
		}
		out.Lists = append(out.Lists, info)
	}
	return out
}

// leadingRun is the index after the rules at the top whose type is in types.
// It starts after the device rules, which always come first.
func leadingRun(rules []string, types ...string) int {
	start := deviceRun(rules)
	for i, line := range rules[start:] {
		i += start
		r, err := profile.ParseRule(line)
		if err != nil || !slices.Contains(types, r.Type) {
			return i
		}
	}
	return len(rules)
}

var appTypes = []string{profile.RuleProcessName, profile.RuleProcessPath, profile.RuleInboundUser}

// zoneStart is where lists and categories go: after the apps' rules and
// the user's own sites, which are more specific.
func zoneStart(rules []string) int {
	return leadingRun(rules, append(slices.Clone(appTypes), profile.RuleDomain, profile.RuleDomainSuffix,
		profile.RuleDomainKeyword, profile.RuleDomainRegex)...)
}

// beforeMatch clamps i so nothing is inserted after the final MATCH rule.
func beforeMatch(rules []string, i int) int {
	if n := len(rules); n > 0 && i >= n {
		if r, err := profile.ParseRule(rules[n-1]); err == nil && r.Type == profile.RuleMatch {
			return n - 1
		}
	}
	return min(i, len(rules))
}

// NormalizeDomain turns "https://www.openai.com/x", "*.openai.com" or
// "OpenAI.com" into "openai.com".
func NormalizeDomain(in string) (string, error) {
	d := strings.TrimSpace(in)
	if strings.Contains(d, "://") {
		u, err := url.Parse(d)
		if err != nil || u.Hostname() == "" {
			return "", errorf(api.CodeBadRequest, "type a site such as openai.com", "cannot read %q", in)
		}
		d = u.Hostname()
	} else if i := strings.IndexAny(d, "/?#"); i >= 0 {
		d = d[:i]
	}
	d = strings.ToLower(strings.TrimSuffix(d, "."))
	for _, p := range []string{"*.", "+.", ".", "www."} {
		d = strings.TrimPrefix(d, p)
	}
	if h, _, err := net.SplitHostPort(d); err == nil {
		d = h
	}
	if d == "" || !strings.Contains(d, ".") || strings.ContainsAny(d, " ,*\t") || net.ParseIP(d) != nil {
		return "", errorf(api.CodeBadRequest, "type a site such as openai.com", "%q is not a site name", in)
	}
	return d, nil
}

// RouteSite sets how a category, a site, a rule list or everything else
// goes, as one profile change.
func (s *Service) RouteSite(req api.SiteRouteRequest) (api.Change, error) {
	targets := 0
	for _, set := range []bool{req.Category != "", req.Domain != "", req.List != "", req.Final} {
		if set {
			targets++
		}
	}
	if targets != 1 {
		return api.Change{}, errorf(api.CodeBadRequest, "pass one of category, domain, list or final", "say what to route")
	}
	via := strings.TrimSpace(req.Via)
	off := via == "" || strings.EqualFold(via, "off")
	if off && req.Final {
		return api.Change{}, errorf(api.CodeBadRequest, "choose proxy, auto, a country, direct or reject", "everything else has to go somewhere")
	}
	domain := ""
	if req.Domain != "" {
		var err error
		if domain, err = NormalizeDomain(req.Domain); err != nil {
			return api.Change{}, err
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.prof.Clone()
	policy, added := "", ""
	if !off {
		var err error
		if policy, added, err = s.policyFor(p, via); err != nil {
			return api.Change{}, err
		}
	}
	var sm summary
	if req.Wanted() {
		return s.routeSiteTemp(req, domain, policy, added, p, off)
	}
	switch {
	case req.Category != "":
		i := slices.IndexFunc(SiteCategories, func(c siteCategory) bool { return c.ID == req.Category })
		if i < 0 {
			ids := make([]string, len(SiteCategories))
			for j, c := range SiteCategories {
				ids[j] = c.ID
			}
			return api.Change{}, errorf(api.CodeNotFound, "categories: "+strings.Join(ids, ", "), "no category %q", req.Category)
		}
		p.Rules = setCategory(p.Rules, SiteCategories[i], policy)
		sm = sum(api.SumSiteCategory, "category %s goes through %s", "category", req.Category, "via", policy)
		if off {
			sm = sum(api.SumSiteCategoryClear, "category %s has no rule of its own now", "category", req.Category)
		}
	case domain != "":
		typ := profile.RuleDomainSuffix
		if req.Exact {
			typ = profile.RuleDomain
		}
		p.Rules = setSite(p.Rules, typ, domain, policy)
		sm = sum(api.SumSiteDomain, "%s goes through %s", "domain", domain, "via", policy)
		if off {
			sm = sum(api.SumSiteDomainClear, "%s has no rule of its own now", "domain", domain)
		}
	case req.List != "":
		if !slices.ContainsFunc(p.RuleSets, func(rs profile.RuleSet) bool { return rs.Name == req.List }) {
			return api.Change{}, errorf(api.CodeNotFound, "`linker site list` shows rule lists", "no rule list %q", req.List)
		}
		p.Rules = setList(p.Rules, req.List, policy)
		sm = sum(api.SumSiteList, "rule list %s goes through %s", "list", req.List, "via", policy)
		if off {
			sm = sum(api.SumSiteListOff, "rule list %s is off", "list", req.List)
		}
	default:
		if n := len(p.Rules); n > 0 {
			if r, err := profile.ParseRule(p.Rules[n-1]); err == nil && r.Type == profile.RuleMatch {
				p.Rules = p.Rules[:n-1]
			}
		}
		p.Rules = append(p.Rules, "MATCH,"+policy)
		sm = sum(api.SumSiteFinal, "everything else goes through %s", "via", policy)
	}
	sm = sm.newGroup(added)
	sm = sm.warn(s.tailnetRouteWarning(p, policy))
	ch, err := s.apply(p, req.DryRun, sm)
	if err == nil && ch.Applied {
		s.event("route", "%s", sm.text)
	}
	return ch, err
}

// setCategory changes existing lines in place and appends missing conditions
// before MATCH. A category's creation time never moves other rules.
func setCategory(rules []string, c siteCategory, policy string) []string {
	cats := categoryOf()
	seen := map[string]bool{}
	kept := make([]string, 0, len(rules))
	for _, line := range rules {
		if r, err := profile.ParseRule(line); err == nil && cats[ruleKey(r.Type, r.Value)] == c.ID {
			seen[ruleKey(r.Type, r.Value)] = true
			if policy != "" {
				kept = append(kept, ruleWithPolicy(r, policy))
			}
			continue
		}
		kept = append(kept, line)
	}
	if policy == "" {
		return kept
	}
	var lines []string
	for _, spec := range c.Rules {
		typ, value, _ := catSpec(spec)
		if !seen[ruleKey(typ, value)] {
			lines = append(lines, catLine(spec, policy))
		}
	}
	return slices.Insert(kept, ruleEnd(kept), lines...)
}

// setSite replaces the rule for one site (either kind), in place, or adds
// it before MATCH without moving existing rules.
func setSite(rules []string, typ, domain, policy string) []string {
	at := -1
	kept := make([]string, 0, len(rules))
	for _, line := range rules {
		if r, err := profile.ParseRule(line); err == nil && (r.Type == profile.RuleDomainSuffix || r.Type == profile.RuleDomain) &&
			strings.EqualFold(r.Value, domain) {
			if at < 0 {
				at = len(kept)
			}
			continue
		}
		kept = append(kept, line)
	}
	if policy == "" {
		return kept
	}
	if at < 0 {
		at = ruleEnd(kept)
	}
	return slices.Insert(kept, beforeMatch(kept, at), typ+","+domain+","+policy)
}

// setList replaces the RULE-SET rule of a list, in place or at the start
// before MATCH.
func setList(rules []string, name, policy string) []string {
	at := -1
	kept := make([]string, 0, len(rules))
	for _, line := range rules {
		if r, err := profile.ParseRule(line); err == nil && r.Type == profile.RuleRuleSet && r.Value == name {
			if at < 0 {
				at = len(kept)
			}
			continue
		}
		kept = append(kept, line)
	}
	if policy == "" {
		return kept
	}
	if at < 0 {
		at = ruleEnd(kept)
	}
	return slices.Insert(kept, beforeMatch(kept, at), profile.RuleRuleSet+","+name+","+policy)
}

// Rule lists: Linker downloads each subscribed list (directly, else
// through its own proxy), converts it and keeps it under rulesets/; the
// core loads the file and reloads it when it changes.

// RuleListEvery is how often lists update when they set no interval.
var RuleListEvery = 24 * time.Hour

type ruleListMeta struct {
	Kind      string    `json:"kind,omitempty"`
	Format    string    `json:"format,omitempty"`
	Rules     int       `json:"rules,omitempty"`
	Skipped   int       `json:"skipped,omitempty"`
	UpdatedAt time.Time `json:"updated_at,omitempty"`
	TriedAt   time.Time `json:"tried_at,omitempty"`
	Error     string    `json:"error,omitempty"`
	// Held is why the last update was held back (rulecheck.go), with Error.
	Held string `json:"held,omitempty"`
	// Source stands for the address the copy came from (ruleListSource).
	Source string `json:"source,omitempty"`
}

func (s *Service) ruleListBase(name string) string {
	h := sha256.Sum256([]byte(name))
	return filepath.Join(s.home, "rulesets", hex.EncodeToString(h[:8]))
}

func (s *Service) ruleListMeta(name string) ruleListMeta {
	var m ruleListMeta
	if b, err := os.ReadFile(s.ruleListBase(name) + ".meta.json"); err == nil {
		_ = json.Unmarshal(b, &m)
	}
	return m
}

func (s *Service) saveRuleListMeta(name string, m ruleListMeta) {
	b, _ := json.MarshalIndent(m, "", "  ")
	_ = os.MkdirAll(filepath.Dir(s.ruleListBase(name)), 0o700)
	_ = os.WriteFile(s.ruleListBase(name)+".meta.json", b, 0o600)
}

func ruleListFile(base, format string) string {
	if format == ruleset.FormatBinary {
		return base + ".srs"
	}
	return base + ".json"
}

// ruleSetFiles are the downloaded copies of p's rule sets, for the compiler.
func (s *Service) ruleSetFiles(p *profile.Profile) map[string]compile.LocalRuleSet {
	out := map[string]compile.LocalRuleSet{}
	names := []string{}
	for _, rs := range p.DownloadRuleSets() {
		names = append(names, rs.Name)
	}
	// The geo sets' copies too: the compiler uses those it needs.
	for tag := range s.geoIndex() {
		names = append(names, profile.GeoRuleSetName(tag))
	}
	for key := range dnsPolicyRuleSets(p) {
		names = append(names, key) // includes GeoSite before first start
	}
	for _, name := range names {
		m := s.ruleListMeta(name)
		if m.Format == "" {
			continue
		}
		f := ruleListFile(s.ruleListBase(name), m.Format)
		if _, err := os.Stat(f); err == nil {
			out[name] = compile.LocalRuleSet{Path: f, Format: m.Format}
		}
	}
	return out
}

// downloadAny fetches u directly, then through Linker's own proxy.
func (s *Service) downloadAny(ctx context.Context, u string) ([]byte, error) {
	body, err := s.download(ctx, u, noDowngrade(s.http))
	if via := s.viaLinker(); err != nil && via != nil {
		body, err = s.download(ctx, u, noDowngrade(via))
	}
	return body, err
}

// noDowngrade is c refusing a redirect from https to plain http.
func noDowngrade(c *http.Client) *http.Client {
	cc := *c
	next := c.CheckRedirect
	cc.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" && len(via) > 0 && via[0].URL.Scheme == "https" {
			return errors.New("redirected from https to an address that is not https")
		}
		if next != nil {
			return next(req, via)
		}
		if len(via) >= 10 {
			return errors.New("too many redirects")
		}
		return nil
	}
	return &cc
}

// viaLinker is a client through Linker's own proxy while the core runs
// (nil otherwise): the second try of a download that failed directly.
func (s *Service) viaLinker() *http.Client {
	if !s.core.Running() {
		return nil
	}
	host, port, err := s.listenHostPort()
	if err != nil {
		return nil
	}
	pu := &url.URL{Scheme: "http", Host: net.JoinHostPort(host, strconv.Itoa(port))}
	return &http.Client{Timeout: s.http.Timeout, Transport: &http.Transport{Proxy: http.ProxyURL(pu), IdleConnTimeout: oneOffIdle}}
}

// storeRuleList writes a converted list; it reports whether the file changed.
func (s *Service) storeRuleList(name string, l *ruleset.List) (bool, error) {
	base := s.ruleListBase(name)
	if err := os.MkdirAll(filepath.Dir(base), 0o700); err != nil {
		return false, err
	}
	s.storeMu.Lock()
	defer s.storeMu.Unlock()
	f := ruleListFile(base, l.Format)
	old, _ := os.ReadFile(f)
	changed := !bytes.Equal(old, l.Data)
	if changed {
		// A core in this process watches this folder and loads the file as
		// soon as it changes: it only ever sees a complete copy, renamed
		// into place once on disk (so a power cut cannot leave an empty one
		// either). A core in the Linker Helper runs on private copies and
		// is handed the new one (deliverRuleSets), or reloaded: see
		// staleSets, which relies on the new file.
		if err := writeFileSynced(f, l.Data); err != nil {
			return false, err
		}
	}
	now := time.Now().UTC()
	s.saveRuleListMeta(name, ruleListMeta{Kind: l.Kind, Format: l.Format, Rules: l.Rules, Skipped: l.Skipped, UpdatedAt: now, TriedAt: now})
	return changed, nil
}

// compactRuleList is the form a downloaded list is stored in: a source
// (JSON) rule set becomes a binary one. A core parsing a large JSON set
// allocates hundreds of MB at every start and keeps much of it; the binary
// form loads in a few. IP-ASN data stays source: Linker reads it itself
// (asnPrefixes).
func compactRuleList(name string, l *ruleset.List) *ruleset.List {
	if l.Format != ruleset.FormatSource || rulematch.CompileSource == nil || profile.IsASNRuleSet(name) {
		return l
	}
	bigListMu.Lock()
	defer bigListMu.Unlock()
	if len(l.Data) > 1<<20 {
		// As in ruleset.Convert: parsing a large set is mostly short-lived
		// garbage.
		defer debug.SetGCPercent(debug.SetGCPercent(10))
		defer debug.FreeOSMemory()
	}
	data, err := rulematch.CompileSource(l.Data)
	if err != nil {
		// A rule the binary form cannot hold: keep the source, which the
		// core reads or refuses as before.
		return l
	}
	c := *l
	c.Format, c.Data = ruleset.FormatBinary, data
	return &c
}

// compactStoredRuleSets gives p's rule lists still stored as source (JSON)
// a binary copy, which the core loads with a fraction of the memory: copies
// an earlier Linker stored that way, which may never be downloaded again.
// The source file is left in place. It runs before the first build.
func (s *Service) compactStoredRuleSets(p *profile.Profile) {
	for _, rs := range p.DownloadRuleSets() {
		m := s.ruleListMeta(rs.Name)
		if m.Format != ruleset.FormatSource || profile.IsASNRuleSet(rs.Name) {
			continue
		}
		base := s.ruleListBase(rs.Name)
		data, err := os.ReadFile(ruleListFile(base, m.Format))
		if err != nil {
			continue
		}
		l := compactRuleList(rs.Name, &ruleset.List{Format: m.Format, Data: data})
		if l.Format == m.Format {
			continue
		}
		if err := writeFileSynced(ruleListFile(base, l.Format), l.Data); err != nil {
			log.Printf("linkerd: compact rule list %s: %v", rs.Name, err)
			continue
		}
		m.Format = l.Format
		s.saveRuleListMeta(rs.Name, m)
	}
}

// writeFileSynced writes data to f through a temporary file of its own in
// the same folder, synced to disk before it is renamed into place.
func writeFileSynced(f string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(f), filepath.Base(f)+".*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(name, 0o600)
	}
	if err == nil {
		err = replaceFile(name, f)
	}
	if err != nil {
		_ = os.Remove(name)
	}
	return err
}

// UpdateRuleLists downloads the named lists (all when empty), with the
// checks of UpdateRuleSets (fetchRuleSet). Like it, it reloads when a list
// gets its first copy or changes format, when a set frozen for DNS policy
// changes, and when a core in the Linker Helper could not load changed
// contents in place (loadRuleSetCopies).
func (s *Service) UpdateRuleLists(ctx context.Context, names []string) ([]api.RuleListUpdateResult, error) {
	s.updMu.Lock()
	defer s.updMu.Unlock()
	s.mu.Lock()
	todo := slices.DeleteFunc(s.ruleSetTargets(s.prof), func(t ruleSetTarget) bool {
		return t.kind == "geoip" || t.kind == "geosite" || len(names) > 0 && !contains(names, t.key)
	})
	s.mu.Unlock()
	if len(todo) == 0 && len(names) > 0 {
		return nil, errorf(api.CodeNotFound, "`linker site list` shows rule lists", "no matching rule list")
	}
	results := make([]api.RuleListUpdateResult, 0, len(todo))
	changed := map[string]bool{}
	for _, t := range todo {
		res := api.RuleListUpdateResult{Name: t.key}
		l, err := s.fetchRuleSet(ctx, t)
		if err == nil {
			res.Changed, err = s.storeFetchedRuleList(t.key, l)
			res.Kind, res.Rules, res.Skipped = l.Kind, l.Rules, l.Skipped
		}
		if err != nil {
			res.Error = s.noteRuleListFailure(t, err)
			s.event("rules", "rule list %s: update failed: %s", t.key, res.Error)
		} else {
			changed[t.key] = res.Changed
			s.noteRuleListStored(t)
			s.event("rules", "rule list %s updated: %d rules (%s)", t.key, l.Rules, l.Kind)
		}
		results = append(results, res)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Only the rule lists count here: new geo copies wait for the next
	// reload (rulesets.go).
	lists := slices.DeleteFunc(s.ruleSetTargets(s.prof), func(t ruleSetTarget) bool { return t.kind == "geoip" || t.kind == "geosite" })
	_, _, _, err := s.reloadForRuleSetCopies(lists, changed, false)
	return results, err
}

// dueRuleLists are lists to download now: never downloaded, or older than
// their interval; a failed try waits ten minutes.
func (s *Service) dueRuleLists() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var due []string
	now := time.Now()
	for _, rs := range s.prof.DownloadRuleSets() {
		m := s.ruleListMeta(rs.Name)
		every := RuleListEvery
		if d, err := time.ParseDuration(rs.Interval); err == nil && d > 0 {
			every = d
		}
		if now.Sub(m.TriedAt) < 10*time.Minute && m.Error != "" {
			continue
		}
		if m.Format == "" || now.Sub(m.UpdatedAt) >= every {
			due = append(due, rs.Name)
		}
	}
	return due
}

// listName makes a rule list name from its URL: ".../OpenAI.list" -> "OpenAI".
func listName(u string, taken func(string) bool) string {
	base := "List"
	if pu, err := url.Parse(u); err == nil {
		b := path.Base(pu.Path)
		if i := strings.LastIndex(b, "."); i > 0 {
			b = b[:i]
		}
		b = strings.NewReplacer(",", " ", "/", " ", "\\", " ").Replace(b)
		if b = strings.TrimSpace(b); b != "" && b != "." && b != "/" {
			base = b
		}
	}
	name := base
	for i := 2; taken(name); i++ {
		name = fmt.Sprintf("%s %d", base, i)
	}
	return name
}

// AddRuleList subscribes to a rule list: it downloads and checks the list
// first, then adds it with a rule that sends matches through req.Via.
func (s *Service) AddRuleList(ctx context.Context, req api.RuleListAdd) (api.Change, error) {
	u := strings.TrimSpace(req.URL)
	if pu, err := url.Parse(u); err != nil || (pu.Scheme != "http" && pu.Scheme != "https") || pu.Host == "" {
		return api.Change{}, errorf(api.CodeBadRequest, "paste the list's http(s) address", "%q is not a web address", req.URL)
	}
	if req.Interval != "" {
		if d, err := time.ParseDuration(req.Interval); err != nil || d <= 0 {
			return api.Change{}, errorf(api.CodeBadRequest, "use a duration such as 24h", "interval %q", req.Interval)
		}
	}
	body, err := s.downloadAny(ctx, u)
	if err != nil {
		return api.Change{}, reason(errorf(api.CodeUnavailable, "check the address, or turn Linker on so it can download through a line", "download: %s", shortError(err)), api.ReasonRuleListFetch)
	}
	l, err := convertRuleList(u, body)
	if err == nil {
		err = checkRuleList("", nil, "", body, l) // no copy to compare with yet
	}
	if err != nil {
		return api.Change{}, errorf(api.CodeInvalid, "Linker reads Surge lists, Clash rule-providers and sing-box rule sets", "%v", err)
	}
	via := req.Via
	if via == "" {
		via = "proxy"
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.prof.Clone()
	name := strings.TrimSpace(req.Name)
	taken := func(n string) bool {
		return slices.ContainsFunc(p.RuleSets, func(rs profile.RuleSet) bool { return strings.EqualFold(rs.Name, n) })
	}
	if name == "" {
		name = listName(u, taken)
	} else if taken(name) {
		return api.Change{}, reason(actFirst(errorf(api.CodeConflict, "choose another name, or remove the old list", "a rule list named %q exists", name)), api.ReasonRuleListExists, "name", name)
	} else if strings.ContainsAny(name, ",/\\") {
		return api.Change{}, errorf(api.CodeBadRequest, "leave out commas and slashes", "name %q", name)
	}
	var policy, added string
	if !strings.EqualFold(via, "off") {
		var err error
		policy, added, err = s.policyFor(p, via)
		if err != nil {
			return api.Change{}, err
		}
	}
	p.RuleSets = append(p.RuleSets, profile.RuleSet{Name: name, URL: u, Format: profile.RuleSetList, Interval: req.Interval})
	if policy != "" {
		p.Rules = setList(p.Rules, name, policy)
	}
	sm := sum(api.SumRuleListAdded, "rule list %s (%d rules, %s) goes through %s", "name", name, "rules", l.Rules, "kind", l.Kind, "via", policy)
	if l.Rules < 0 {
		sm = sum(api.SumRuleListAddedKind, "rule list %s (%s) goes through %s", "name", name, "kind", l.Kind, "via", policy)
	}
	if policy == "" {
		sm = sum(api.SumRuleListSubscribed, "rule list %s subscribed without adding a routing rule", "name", name)
	}
	sm = sm.newGroup(added)
	sm = sm.warn(s.tailnetRouteWarning(p, policy))
	if !req.DryRun {
		if _, err := s.storeRuleList(name, compactRuleList(name, l)); err != nil {
			return api.Change{}, errorf(api.CodeInternal, "", "%v", err)
		}
		s.noteRuleListSource(name, u)
	}
	ch, err := s.apply(p, req.DryRun, sm)
	if err == nil && ch.Applied {
		s.event("rules", "%s", sm.text)
	}
	return ch, err
}

// RemoveRuleLists drops lists, their rules and their files.
func (s *Service) RemoveRuleLists(req api.NamesRequest) (api.Change, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.prof.Clone()
	var gone []string
	p.RuleSets = slices.DeleteFunc(p.RuleSets, func(rs profile.RuleSet) bool {
		if contains(req.Names, rs.Name) {
			gone = append(gone, rs.Name)
			return true
		}
		return false
	})
	if len(gone) == 0 {
		return api.Change{}, errorf(api.CodeNotFound, "`linker site list` shows rule lists", "no matching rule list")
	}
	p.Rules = slices.DeleteFunc(p.Rules, func(line string) bool {
		r, err := profile.ParseRule(line)
		return err == nil && r.Type == profile.RuleRuleSet && contains(gone, r.Value)
	})
	ch, err := s.apply(p, req.DryRun, sum(api.SumRuleListsRemoved, "rule lists removed: %s", "names", strings.Join(gone, ", ")))
	if err == nil && ch.Applied {
		for _, n := range gone {
			base := s.ruleListBase(n)
			for _, f := range []string{base + ".json", base + ".srs", base + ".meta.json"} {
				_ = os.Remove(f)
			}
		}
	}
	return ch, err
}

// asnPrefixes reads the same validated source data the compiler loads locally.
// Missing or invalid data stays unknown in offline explanations.
func (s *Service) asnPrefixes(p *profile.Profile) map[string][]netip.Prefix {
	out := map[string][]netip.Prefix{}
	for name, file := range s.ruleSetFiles(p) {
		if !profile.IsASNRuleSet(name) {
			continue
		}
		data, err := os.ReadFile(file.Path)
		if err != nil {
			continue
		}
		prefixes, err := ruleset.ASNPrefixes(data)
		if err == nil {
			out[strings.TrimPrefix(name, profile.ASNRuleSetPrefix)] = prefixes
		}
	}
	return out
}

// routeSiteTemp routes a site, category or rule list temporarily: a layer
// over the profile (temp.go). p is the profile with any group the choice
// needed added. Callers hold s.mu.
func (s *Service) routeSiteTemp(req api.SiteRouteRequest, domain, policy, added string, p *profile.Profile, off bool) (api.Change, error) {
	switch {
	case off:
		return api.Change{}, tempSubjectErr("turning a site's own rule off")
	case req.Final:
		return api.Change{}, tempSubjectErr("everything else")
	}
	l := layer{Via: policy, Groups: newGroups(s.prof, p)}
	var sm summary
	switch {
	case req.Category != "":
		i := slices.IndexFunc(SiteCategories, func(c siteCategory) bool { return c.ID == req.Category })
		if i < 0 {
			return api.Change{}, errorf(api.CodeNotFound, "`linker site list` shows categories", "no category %q", req.Category)
		}
		l.Subject, l.Matches = "category:"+req.Category, SiteCategories[i].Rules
		sm = sum(api.SumSiteCategory, "category %s goes through %s", "category", req.Category, "via", policy)
	case domain != "":
		typ := profile.RuleDomainSuffix
		if req.Exact {
			typ = profile.RuleDomain
		}
		l.Subject, l.Matches, l.Hosts = "site:"+domain, []string{typ + "," + domain}, []string{domain}
		sm = sum(api.SumSiteDomain, "%s goes through %s", "domain", domain, "via", policy)
	default:
		if !slices.ContainsFunc(p.RuleSets, func(rs profile.RuleSet) bool { return rs.Name == req.List }) {
			return api.Change{}, errorf(api.CodeNotFound, "`linker site list` shows rule lists", "no rule list %q", req.List)
		}
		l.Subject, l.Matches = "list:"+req.List, []string{profile.RuleRuleSet + "," + req.List}
		sm = sum(api.SumSiteList, "rule list %s goes through %s", "list", req.List, "via", policy)
	}
	return s.addTemp(l, sm.newGroup(added), req.Temporary, req.DryRun)
}

// newGroups are the groups p has that base does not: what a choice such
// as "a US line" added.
func newGroups(base, p *profile.Profile) []profile.Group {
	var out []profile.Group
	for _, g := range p.Groups {
		if !slices.ContainsFunc(base.Groups, func(b profile.Group) bool { return b.Name == g.Name }) {
			out = append(out, g)
		}
	}
	return out
}
