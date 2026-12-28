package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/backup"
	"github.com/chenhg5/linker/internal/profile"
)

// A module is a set of rules, hosts entries and per-domain DNS servers
// that can be turned on and off as a whole: Linker's own YAML or a Surge
// .sgmodule, pasted or from an https address that is checked now and then.
// It is laid over the profile like a temporary rule (layers.go), after the
// temporary rules and before the person's own, in list order. A newer
// version of a remote module is never used before someone looks at what
// changes and applies it; scripts, MITM and rewrites are never taken.
//
// What each module is (name, address, switch) is in state.json; what it
// holds is in modules/<name>.json, and a newer version waiting to be
// applied in modules/<name>.next.json.

const (
	moduleMaxBody         = 1 << 20
	moduleDefaultInterval = 24 * time.Hour
	moduleMinInterval     = time.Hour
	modulePreviewTTL      = 24 * time.Hour
	moduleCheckEvery      = 10 * time.Minute
	moduleSitesShown      = 30
	moduleSourceText      = "text"
)

// moduleMeta is one module in state.json. URL is a secret (it may carry a
// token): it is masked everywhere unless asked for.
type moduleMeta struct {
	Name        string               `json:"name"`
	Description string               `json:"description,omitempty"`
	URL         string               `json:"url,omitempty"`
	Interval    string               `json:"interval,omitempty"`
	Enabled     bool                 `json:"enabled"`
	Via         string               `json:"via,omitempty"`
	Skipped     []profile.ModuleSkip `json:"skipped,omitempty"`
	Added       time.Time            `json:"added"`
	Updated     time.Time            `json:"updated"`
	Checked     time.Time            `json:"checked,omitempty"`
	LastError   string               `json:"last_error,omitempty"`
	// Next: a newer version waits in <name>.next.json; NextHash says which
	// (to tell people about each version once).
	Next     bool   `json:"next,omitempty"`
	NextHash string `json:"next_hash,omitempty"`
}

// moduleFile is what modules/<name>.json and .next.json hold.
type moduleFile struct {
	Module  profile.Module       `json:"module"`
	Skipped []profile.ModuleSkip `json:"skipped,omitempty"`
}

// modPreview is an add waiting to be confirmed (POST /v1/modules/apply).
type modPreview struct {
	meta    moduleMeta
	mod     *profile.Module
	expires time.Time
}

// modView is how a module was used in the last build: its rules as used
// and those left out.
type modView struct {
	lines   []string
	leftOut []string
}

func (s *Service) moduleDir() string { return filepath.Join(s.home, "modules") }
func (s *Service) modulePath(name string) string {
	return filepath.Join(s.moduleDir(), safeName(name)+".json")
}
func (s *Service) moduleNextPath(name string) string {
	return filepath.Join(s.moduleDir(), safeName(name)+".next.json")
}

func writeModuleFile(path string, f moduleFile) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o600)
}

func readModuleFile(path string) (*moduleFile, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f moduleFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, err
	}
	return &f, nil
}

// module is a module's content, read once. Callers hold s.mu.
func (s *Service) module(name string) *profile.Module {
	if m, ok := s.mods[name]; ok {
		return m
	}
	if s.mods == nil {
		s.mods = map[string]*profile.Module{}
	}
	f, err := readModuleFile(s.modulePath(name))
	if err != nil {
		s.mods[name] = nil
		return nil
	}
	s.mods[name] = &f.Module
	return &f.Module
}

// findModule is the index of a module in state. Callers hold s.mu.
func (s *Service) findModule(name string) (int, error) {
	i := slices.IndexFunc(s.st.Modules, func(m moduleMeta) bool { return m.Name == name })
	if i < 0 {
		return -1, errorf(api.CodeNotFound, "`linker module list` shows modules", "no module %q", name)
	}
	return i, nil
}

// moduleLayers are the enabled modules as layers over p, in list order.
// Each rule is checked on its own: one naming a rule list that is not
// subscribed is left out; one naming a policy p does not have goes where
// the module's Via says. Callers hold s.mu.
func (s *Service) moduleLayers(p *profile.Profile) []layer {
	view := map[string]modView{}
	var out []layer
	for _, m := range s.st.Modules {
		mod := s.module(m.Name)
		if !m.Enabled || mod == nil {
			continue
		}
		l, v := s.moduleLayer(p, m, mod)
		view[m.Name] = v
		out = append(out, l)
	}
	s.modView = view
	return out
}

// moduleLayer is one module as a layer over p.
func (s *Service) moduleLayer(p *profile.Profile, m moduleMeta, mod *profile.Module) (layer, modView) {
	cp := p.Clone()
	groups := map[string]bool{profile.PolicyDirect: true, profile.PolicyReject: true}
	for _, g := range p.Groups {
		groups[g.Name] = true
	}
	lists := map[string]bool{}
	for _, rs := range p.RuleSets {
		lists[rs.Name] = true
	}
	isNode := s.nodeLookup()
	var (
		v              modView
		viaPolicy      string
		viaErr         error
		viaInitialised bool
	)
	for _, line := range mod.Rules {
		r, err := profile.ParseRule(line)
		if err != nil {
			v.leftOut = append(v.leftOut, line)
			continue
		}
		missing := ""
		r.Walk(func(c profile.Rule) {
			if c.Type == profile.RuleRuleSet && !lists[c.Value] && missing == "" {
				missing = c.Value
			}
		})
		if missing != "" {
			v.leftOut = append(v.leftOut, line)
			continue
		}
		policy := r.Policy
		switch {
		case strings.EqualFold(policy, profile.PolicyDirect):
			policy = profile.PolicyDirect
		case strings.EqualFold(policy, profile.PolicyReject):
			policy = profile.PolicyReject
		case groups[policy] || isNode(policy):
		default:
			if !viaInitialised {
				viaInitialised = true
				via := m.Via
				if via == "" {
					via = "proxy"
				}
				viaPolicy, _, viaErr = s.policyFor(cp, via)
			}
			if viaErr != nil {
				v.leftOut = append(v.leftOut, line)
				continue
			}
			policy = viaPolicy
		}
		if policy != r.Policy {
			line = layerLine(matchOf(r), policy)
		} else {
			line = r.Line
		}
		v.lines = append(v.lines, line)
	}
	l := layer{ID: moduleLayerID(m.Name), Source: "module", Subject: moduleLayerID(m.Name), Lines: v.lines,
		Groups: newGroups(p, cp), DNSHosts: mod.Hosts, DNSPolicy: mod.DNSPolicy,
		Code: api.SumModuleEnabled, Args: map[string]string{"name": m.Name}, Text: "module " + m.Name}
	return l, v
}

func moduleLayerID(name string) string { return "module:" + name }

// moduleInterval reads a remote module's interval (default 24h).
func moduleInterval(s string) (time.Duration, error) {
	if s == "" {
		return moduleDefaultInterval, nil
	}
	d, err := tempDuration(s)
	if err != nil {
		return 0, errorf(api.CodeBadRequest, "use a duration such as 12h or 1d", "interval %q: %v", s, err)
	}
	if d < moduleMinInterval {
		return 0, errorf(api.CodeBadRequest, "check at most once an hour", "interval %s is too short", d)
	}
	return d, nil
}

// checkModuleName refuses names that cannot be shown or kept.
func checkModuleName(name string) error {
	if strings.TrimSpace(name) == "" {
		return errorf(api.CodeBadRequest, "give it a name (--name)", "the module has no name")
	}
	if len(name) > 64 || strings.ContainsAny(name, "\r\n\t") {
		return errorf(api.CodeBadRequest, "use a short name on one line", "module name %q is not usable", name)
	}
	return nil
}

// checkModuleVia checks where unknown policies go.
func (s *Service) checkModuleVia(via string) error {
	if via == "" {
		return nil
	}
	_, _, err := s.policyFor(s.prof.Clone(), via)
	return err
}

// fetchModule reads a module from an https address: at most 1 MB, and
// never by way of a plain http redirect. Errors never carry the address.
func (s *Service) fetchModule(ctx context.Context, raw string) ([]byte, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, reason(errorf(api.CodeBadRequest, "a module's address starts with https://", "not an https address"), api.ReasonModuleFetch)
	}
	client := *s.http
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" {
			return errors.New("redirected to an address that is not https")
		}
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		return nil
	}
	fail := func(err error) error {
		return reason(errorf(api.CodeUnavailable, "check the address, or try again later", "could not read the module: %s", subError(err, raw)), api.ReasonModuleFetch)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, fail(err)
	}
	req.Header.Set("User-Agent", subscriptionUA)
	resp, err := client.Do(req)
	if err != nil {
		return nil, fail(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fail(httpStatusError{resp.StatusCode, resp.Status})
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, moduleMaxBody+1))
	if err != nil {
		return nil, fail(err)
	}
	if len(b) > moduleMaxBody {
		return nil, reason(errorf(api.CodeInvalid, "a module is at most 1 MB", "the module is larger than 1 MB"), api.ReasonModuleInvalid)
	}
	return b, nil
}

// parseModule is profile.ParseModule with the error marked.
func parseModule(body []byte) (*profile.Module, []profile.ModuleSkip, error) {
	m, skips, err := profile.ParseModule(body)
	if err != nil {
		return nil, nil, reason(errorf(api.CodeInvalid, "a module is Linker's YAML (name, rules, hosts, dns_policy) or a Surge .sgmodule", "%v", err), api.ReasonModuleInvalid)
	}
	return m, skips, nil
}

func moduleHash(m *profile.Module) string {
	b, _ := json.Marshal(m)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:6])
}

// PreviewModule reads a module to add and says what it would do. Nothing
// changes until ApplyModule with the preview's id.
func (s *Service) PreviewModule(ctx context.Context, req api.ModuleSource) (api.ModulePreview, error) {
	var body []byte
	switch {
	case req.URL != "" && req.Text != "":
		return api.ModulePreview{}, errorf(api.CodeBadRequest, "pass url or text, not both", "two sources given")
	case req.URL != "":
		b, err := s.fetchModule(ctx, strings.TrimSpace(req.URL))
		if err != nil {
			return api.ModulePreview{}, err
		}
		body = b
	case req.Text != "":
		if len(req.Text) > moduleMaxBody {
			return api.ModulePreview{}, reason(errorf(api.CodeInvalid, "a module is at most 1 MB", "the module is larger than 1 MB"), api.ReasonModuleInvalid)
		}
		body = []byte(req.Text)
	default:
		return api.ModulePreview{}, errorf(api.CodeBadRequest, "pass the module's https address or its text", "no module given")
	}
	mod, skips, err := parseModule(body)
	if err != nil {
		return api.ModulePreview{}, err
	}
	if req.Name != "" {
		mod.Name = strings.TrimSpace(req.Name)
	}
	if err := checkModuleName(mod.Name); err != nil {
		return api.ModulePreview{}, err
	}
	if _, err := moduleInterval(req.Interval); err != nil {
		return api.ModulePreview{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.findModule(mod.Name); err == nil {
		return api.ModulePreview{}, actFirst(errorf(api.CodeConflict, "pick another name (--name), or remove the module first", "a module named %q exists", mod.Name))
	}
	if err := s.checkModuleVia(req.Via); err != nil {
		return api.ModulePreview{}, err
	}
	now := s.now()
	meta := moduleMeta{Name: mod.Name, Description: mod.Description, URL: strings.TrimSpace(req.URL), Interval: req.Interval,
		Enabled: true, Via: req.Via, Skipped: skips}
	if meta.URL != "" && meta.Interval == "" {
		meta.Interval = moduleDefaultInterval.String()
	}
	if meta.URL == "" {
		meta.Interval = ""
	}
	if err := s.moduleWorks(meta, mod); err != nil {
		return api.ModulePreview{}, err
	}
	for id, p := range s.modPreviews {
		if now.After(p.expires) {
			delete(s.modPreviews, id)
		}
	}
	if s.modPreviews == nil {
		s.modPreviews = map[string]*modPreview{}
	}
	id := "a-" + newLayerID() + newLayerID()
	s.modPreviews[id] = &modPreview{meta: meta, mod: mod, expires: now.Add(modulePreviewTTL)}
	pv := s.modulePreview(nil, mod, skips)
	pv.PreviewID, pv.Kind, pv.Expires = id, "add", now.Add(modulePreviewTTL)
	return pv, nil
}

// moduleWorks says whether a module, laid alone over the profile, makes a
// profile Linker can use. Callers hold s.mu.
func (s *Service) moduleWorks(meta moduleMeta, mod *profile.Module) error {
	base := s.withOverlayMode(s.prof)
	l, _ := s.moduleLayer(base, meta, mod)
	trial, _, _ := layOver(base, []layer{l}, nil)
	if _, err := s.resolve(trial); err != nil {
		return reason(errorf(api.CodeInvalid, "", "the module does not work with this profile: %v", err), api.ReasonModuleInvalid)
	}
	return nil
}

// modulePreview describes mod: counts, what it routes and which of the
// person's site routes it would decide instead; with old, what changes.
// Callers hold s.mu.
func (s *Service) modulePreview(old, mod *profile.Module, skips []profile.ModuleSkip) api.ModulePreview {
	pv := api.ModulePreview{Name: mod.Name, Description: mod.Description, Rules: len(mod.Rules), Hosts: len(mod.Hosts), DNSPolicy: len(mod.DNSPolicy),
		Sites: []string{}, Skipped: skips}
	seen := map[string]bool{}
	for _, line := range mod.Rules {
		r, err := profile.ParseRule(line)
		if err != nil {
			continue
		}
		var site string
		switch r.Type {
		case profile.RuleDomain, profile.RuleDomainSuffix:
			site = r.Value
		case profile.RuleDomainKeyword:
			site = "*" + r.Value + "*"
		case profile.RuleGeoSite:
			site = "geosite:" + r.Value
		case profile.RuleRuleSet:
			site = "list:" + r.Value
		default:
			continue
		}
		if seen[site] {
			continue
		}
		seen[site] = true
		if len(pv.Sites) < moduleSitesShown {
			pv.Sites = append(pv.Sites, site)
		} else {
			pv.SitesMore++
		}
	}
	pv.Overrides = s.moduleOverrides(mod.Rules)
	if old == nil {
		return pv
	}
	pv.RulesAdded, pv.RulesRemoved = listDiff(old.Rules, mod.Rules)
	pv.HostsChanged = mapDiff(old.Hosts, mod.Hosts, func(a, b profile.HostValue) bool { return slices.Equal(a, b) })
	oldDNS, newDNS := map[string]string{}, map[string]string{}
	for _, p := range old.DNSPolicy {
		oldDNS[p.Match] = p.Server
	}
	for _, p := range mod.DNSPolicy {
		newDNS[p.Match] = p.Server
	}
	pv.DNSChanged = mapDiff(oldDNS, newDNS, func(a, b string) bool { return a == b })
	pv.Unchanged = moduleHash(old) == moduleHash(mod)
	return pv
}

// listDiff: lines in b not in a, and in a not in b, each in its order.
func listDiff(a, b []string) (added, removed []string) {
	inA, inB := map[string]bool{}, map[string]bool{}
	for _, x := range a {
		inA[x] = true
	}
	for _, x := range b {
		inB[x] = true
		if !inA[x] {
			added = append(added, x)
		}
	}
	for _, x := range a {
		if !inB[x] {
			removed = append(removed, x)
		}
	}
	return added, removed
}

// mapDiff: keys added, removed or changed, sorted.
func mapDiff[V any](a, b map[string]V, eq func(V, V) bool) []string {
	var out []string
	for k, v := range a {
		if w, ok := b[k]; !ok || !eq(v, w) {
			out = append(out, k)
		}
	}
	for k := range b {
		if _, ok := a[k]; !ok {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// moduleCovers says whether a module rule decides what the person's rule
// (type, value) would: the same rule, or a domain rule that takes in the
// person's domain.
func moduleCovers(m profile.Rule, typ, value string) bool {
	if strings.EqualFold(m.Type, typ) && strings.EqualFold(m.Value, value) {
		return true
	}
	if typ != profile.RuleDomain && typ != profile.RuleDomainSuffix {
		return false
	}
	d, v := strings.ToLower(value), strings.ToLower(m.Value)
	switch m.Type {
	case profile.RuleDomainSuffix:
		return d == v || strings.HasSuffix(d, "."+v)
	case profile.RuleDomain:
		return d == v
	case profile.RuleDomainKeyword:
		return strings.Contains(d, v)
	}
	return false
}

// moduleOverrides are the person's site, category and list routes that
// rules decide instead (the module's come first). Callers hold s.mu.
func (s *Service) moduleOverrides(rules []string) []string {
	var mine coverIndex
	for _, line := range rules {
		if r, err := profile.ParseRule(line); err == nil {
			mine.add(0, r)
		}
	}
	cats := categoryOf()
	var out []string
	seen := map[string]bool{}
	for _, line := range s.prof.Rules {
		r, err := profile.ParseRule(line)
		if err != nil {
			continue
		}
		name := ""
		if id, ok := cats[ruleKey(r.Type, r.Value)]; ok {
			name = "category:" + id
		} else {
			switch r.Type {
			case profile.RuleDomain, profile.RuleDomainSuffix:
				name = r.Value
			case profile.RuleRuleSet:
				name = "list:" + r.Value
			default:
				continue
			}
		}
		if seen[name] {
			continue
		}
		if mine.find(r.Type, r.Value) >= 0 {
			seen[name] = true
			out = append(out, name)
		}
	}
	return out
}

// moduleDecider answers "which enabled module's rules decide the person's
// rule (type, value) instead?" ("" for none), for many rules: the modules'
// rules are parsed and indexed once, not once per rule asked about (#206:
// Sites asked for every site rule). Callers hold s.mu, after a build
// (s.modView).
func (s *Service) moduleDecider() func(typ, value string) string {
	var names []string
	var idx coverIndex
	for _, m := range s.st.Modules {
		v, ok := s.modView[m.Name]
		if !m.Enabled || !ok {
			continue
		}
		for _, line := range v.lines {
			if r, err := profile.ParseRule(line); err == nil {
				idx.add(len(names), r)
			}
		}
		names = append(names, m.Name)
	}
	return func(typ, value string) string {
		if i := idx.find(typ, value); i >= 0 {
			return names[i]
		}
		return ""
	}
}

// coverIndex finds, among numbered lists of rules, the first list with a
// rule that covers (typ, value) as moduleCovers says, without trying each
// rule. Add the lists in order.
type coverIndex struct {
	exact    map[string]int // lowered "TYPE,value"
	domain   map[string]int // DOMAIN values, lowered
	suffix   map[string]int // DOMAIN-SUFFIX values, lowered
	keywords []coverKeyword
}

type coverKeyword struct {
	kw string
	i  int
}

func (x *coverIndex) add(i int, r profile.Rule) {
	put := func(m *map[string]int, k string) {
		if *m == nil {
			*m = map[string]int{}
		}
		if _, ok := (*m)[k]; !ok {
			(*m)[k] = i
		}
	}
	put(&x.exact, strings.ToLower(r.Type)+","+strings.ToLower(r.Value))
	v := strings.ToLower(r.Value)
	switch r.Type {
	case profile.RuleDomainSuffix:
		put(&x.suffix, v)
	case profile.RuleDomain:
		put(&x.domain, v)
	case profile.RuleDomainKeyword:
		x.keywords = append(x.keywords, coverKeyword{v, i})
	}
}

// find is the first list covering (typ, value), or -1.
func (x *coverIndex) find(typ, value string) int {
	best := -1
	see := func(i int, ok bool) {
		if ok && (best < 0 || i < best) {
			best = i
		}
	}
	i, ok := x.exact[strings.ToLower(typ)+","+strings.ToLower(value)]
	see(i, ok)
	if typ != profile.RuleDomain && typ != profile.RuleDomainSuffix {
		return best
	}
	d := strings.ToLower(value)
	i, ok = x.domain[d]
	see(i, ok)
	// A suffix rule covers d itself and every name under it.
	for rest := d; ; {
		i, ok = x.suffix[rest]
		see(i, ok)
		dot := strings.IndexByte(rest, '.')
		if dot < 0 {
			break
		}
		rest = rest[dot+1:]
	}
	for _, k := range x.keywords {
		see(k.i, strings.Contains(d, k.kw))
	}
	return best
}

// ApplyModule adds or updates a module as previewed, and reloads a
// running core.
func (s *Service) ApplyModule(req api.ModuleApply) (api.Change, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if strings.HasPrefix(req.PreviewID, "u-") {
		return s.applyModuleUpdate(req)
	}
	p, ok := s.modPreviews[req.PreviewID]
	if !ok || s.now().After(p.expires) {
		return api.Change{}, errorf(api.CodeNotFound, "preview the module again", "no preview %q (previews last a day)", req.PreviewID)
	}
	if _, err := s.findModule(p.meta.Name); err == nil {
		return api.Change{}, actFirst(errorf(api.CodeConflict, "pick another name, or remove the module first", "a module named %q exists", p.meta.Name))
	}
	if err := s.moduleWorks(p.meta, p.mod); err != nil {
		return api.Change{}, err
	}
	meta := p.meta
	now := s.now()
	meta.Added, meta.Updated = now, now
	if meta.URL != "" {
		meta.Checked = now
	}
	sm := sum(api.SumModuleAdded, "module %s added (%d rules)", "name", meta.Name, "rules", len(p.mod.Rules))
	prev := s.st.Modules
	s.st.Modules = append(slices.Clone(prev), meta)
	s.setModule(meta.Name, p.mod)
	ch, err := s.applyLayers(sm, req.DryRun)
	if err != nil || req.DryRun {
		s.st.Modules = prev
		delete(s.mods, meta.Name)
		s.layerFixup()
		return ch, err
	}
	if err := writeModuleFile(s.modulePath(meta.Name), moduleFile{Module: *p.mod, Skipped: meta.Skipped}); err != nil {
		return ch, errorf(api.CodeUnavailable, "", "save the module: %v", err)
	}
	delete(s.modPreviews, req.PreviewID)
	s.event("rules", "%s", sm.text)
	return ch, nil
}

func (s *Service) setModule(name string, m *profile.Module) {
	if s.mods == nil {
		s.mods = map[string]*profile.Module{}
	}
	s.mods[name] = m
}

// nextModule is a remote module's newer version, if one waits. Callers
// hold s.mu.
func (s *Service) nextModule(m moduleMeta) *moduleFile {
	if !m.Next {
		return nil
	}
	f, err := readModuleFile(s.moduleNextPath(m.Name))
	if err != nil {
		return nil
	}
	return f
}

// moduleUpdatePreview is the waiting update of m, its preview id
// u-<hash> naming the version. Callers hold s.mu.
func (s *Service) moduleUpdatePreview(m moduleMeta) *api.ModulePreview {
	f := s.nextModule(m)
	if f == nil {
		return nil
	}
	pv := s.modulePreview(s.module(m.Name), &f.Module, f.Skipped)
	pv.Kind = "update"
	pv.PreviewID = "u-" + moduleHash(&f.Module)
	return &pv
}

// applyModuleUpdate uses the waiting newer version of a remote module.
// Callers hold s.mu.
func (s *Service) applyModuleUpdate(req api.ModuleApply) (api.Change, error) {
	idx := -1
	var f *moduleFile
	for i, m := range s.st.Modules {
		if n := s.nextModule(m); n != nil && "u-"+moduleHash(&n.Module) == req.PreviewID {
			idx, f = i, n
			break
		}
	}
	if idx < 0 {
		return api.Change{}, errorf(api.CodeNotFound, "`linker module list` shows waiting updates; `linker module update <name>` checks again", "no waiting update %q", req.PreviewID)
	}
	meta := s.st.Modules[idx]
	// The update keeps the person's name for the module.
	f.Module.Name = meta.Name
	if err := s.moduleWorks(meta, &f.Module); err != nil {
		return api.Change{}, err
	}
	sm := sum(api.SumModuleUpdated, "module %s updated (%d rules)", "name", meta.Name, "rules", len(f.Module.Rules))
	old := s.module(meta.Name)
	prev := meta
	meta.Description, meta.Skipped, meta.Updated = f.Module.Description, f.Skipped, s.now()
	meta.Next, meta.NextHash, meta.LastError = false, "", ""
	s.st.Modules[idx] = meta
	s.setModule(meta.Name, &f.Module)
	ch, err := s.applyLayers(sm, req.DryRun)
	if err != nil || req.DryRun {
		s.st.Modules[idx] = prev
		s.setModule(meta.Name, old)
		s.layerFixup()
		return ch, err
	}
	if err := writeModuleFile(s.modulePath(meta.Name), *f); err != nil {
		return ch, errorf(api.CodeUnavailable, "", "save the module: %v", err)
	}
	_ = os.Remove(s.moduleNextPath(meta.Name))
	s.event("rules", "%s", sm.text)
	return ch, nil
}

// CheckModule reads a remote module's address now. A version that differs
// from the one in use waits (returned as a preview) until it is applied.
func (s *Service) CheckModule(ctx context.Context, req api.ModuleRef) (api.ModulePreview, error) {
	s.mu.Lock()
	i, err := s.findModule(req.Name)
	if err != nil {
		s.mu.Unlock()
		return api.ModulePreview{}, err
	}
	raw := s.st.Modules[i].URL
	s.mu.Unlock()
	if raw == "" {
		return api.ModulePreview{}, errorf(api.CodeBadRequest, "a pasted module changes by removing it and adding the new text", "module %q has no address to check", req.Name)
	}
	body, ferr := s.fetchModule(ctx, raw)
	var (
		mod   *profile.Module
		skips []profile.ModuleSkip
	)
	if ferr == nil {
		mod, skips, ferr = parseModule(body)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	pv, err := s.foundModule(req.Name, mod, skips, ferr, req.DryRun)
	if err != nil {
		return api.ModulePreview{}, err
	}
	return pv, nil
}

// foundModule records the result of reading a remote module: the error,
// or a newer version to wait for applying (noted once per version).
// Callers hold s.mu.
func (s *Service) foundModule(name string, mod *profile.Module, skips []profile.ModuleSkip, ferr error, dry bool) (api.ModulePreview, error) {
	i, err := s.findModule(name)
	if err != nil {
		return api.ModulePreview{}, err // removed meanwhile
	}
	m := &s.st.Modules[i]
	if ferr != nil {
		if !dry {
			m.Checked, m.LastError = s.now(), ferr.Error()
			s.saveState()
			s.event("rules", "module %s: %s", name, ferr.Error())
		}
		return api.ModulePreview{}, ferr
	}
	mod.Name = name
	cur := s.module(name)
	pv := s.modulePreview(cur, mod, skips)
	pv.Kind = "update"
	if cur != nil && pv.Unchanged {
		if !dry {
			m.Checked, m.LastError = s.now(), ""
			if m.Next {
				m.Next, m.NextHash = false, ""
				_ = os.Remove(s.moduleNextPath(name))
			}
			s.saveState()
		}
		return pv, nil
	}
	if cur == nil {
		pv = s.modulePreview(nil, mod, skips)
		pv.Kind = "update"
	}
	hash := moduleHash(mod)
	pv.PreviewID = "u-" + hash
	if dry {
		return pv, nil
	}
	if err := writeModuleFile(s.moduleNextPath(name), moduleFile{Module: *mod, Skipped: skips}); err != nil {
		return api.ModulePreview{}, errorf(api.CodeUnavailable, "", "save the update: %v", err)
	}
	m.Checked, m.LastError, m.Next = s.now(), "", true
	if m.NextHash != hash {
		m.NextHash = hash
		s.eventCode("rules", sum(api.EvModuleUpdate, "module %s has a newer version to look at", "name", name))
	}
	s.saveState()
	return pv, nil
}

// SetModuleEnabled turns a module on or off.
func (s *Service) SetModuleEnabled(req api.ModuleRef, enabled bool) (api.Change, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, err := s.findModule(req.Name)
	if err != nil {
		return api.Change{}, err
	}
	sm := sum(api.SumModuleDisabled, "module %s turned off", "name", req.Name)
	if enabled {
		sm = sum(api.SumModuleEnabled, "module %s turned on", "name", req.Name)
		if mod := s.module(req.Name); mod != nil {
			if err := s.moduleWorks(s.st.Modules[i], mod); err != nil {
				return api.Change{}, err
			}
		}
	}
	if s.st.Modules[i].Enabled == enabled {
		return unchanged(sm.change(api.Change{DryRun: req.DryRun, Revision: s.rev})), nil
	}
	return s.changeModules(sm, req.DryRun, func() { s.st.Modules[i].Enabled = enabled })
}

// changeModules makes a change to the module list and applies it, or puts
// the list back (dry run, or the change did not work). Callers hold s.mu.
func (s *Service) changeModules(sm summary, dry bool, change func()) (api.Change, error) {
	prev := slices.Clone(s.st.Modules)
	change()
	ch, err := s.applyLayers(sm, dry)
	if err != nil || dry {
		s.st.Modules = prev
		s.layerFixup()
		return ch, err
	}
	s.event("rules", "%s", sm.text)
	return ch, nil
}

// RemoveModule removes a module and what it holds.
func (s *Service) RemoveModule(req api.ModuleRef) (api.Change, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, err := s.findModule(req.Name)
	if err != nil {
		return api.Change{}, err
	}
	sm := sum(api.SumModuleRemoved, "module %s removed", "name", req.Name)
	ch, err := s.changeModules(sm, req.DryRun, func() { s.st.Modules = slices.Delete(s.st.Modules, i, i+1) })
	if err != nil || req.DryRun {
		return ch, err
	}
	_ = os.Remove(s.modulePath(req.Name))
	_ = os.Remove(s.moduleNextPath(req.Name))
	delete(s.mods, req.Name)
	return ch, nil
}

// SetModule changes where a module's unknown policies go, how often it is
// checked and its place in the list.
func (s *Service) SetModule(req api.ModuleSet) (api.Change, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i, err := s.findModule(req.Name)
	if err != nil {
		return api.Change{}, err
	}
	m := s.st.Modules[i]
	if req.Via != "" {
		if err := s.checkModuleVia(req.Via); err != nil {
			return api.Change{}, err
		}
		m.Via = req.Via
	}
	if req.Interval != "" {
		if m.URL == "" {
			return api.Change{}, errorf(api.CodeBadRequest, "only a module with an address is checked", "module %q has no address", req.Name)
		}
		if _, err := moduleInterval(req.Interval); err != nil {
			return api.Change{}, err
		}
		m.Interval = req.Interval
	}
	pos := i
	if req.Position != nil {
		pos = *req.Position
		if pos < 0 || pos >= len(s.st.Modules) {
			return api.Change{}, errorf(api.CodeBadRequest, fmt.Sprintf("a position from 0 to %d", len(s.st.Modules)-1), "position %d is out of range", pos)
		}
	}
	if mod := s.module(m.Name); mod != nil && m.Enabled {
		if err := s.moduleWorks(m, mod); err != nil {
			return api.Change{}, err
		}
	}
	sm := sum(api.SumModuleSet, "module %s changed", "name", req.Name)
	return s.changeModules(sm, req.DryRun, func() {
		list := slices.Delete(s.st.Modules, i, i+1)
		s.st.Modules = slices.Insert(list, pos, m)
	})
}

// Modules lists the modules; addresses are masked unless secrets.
func (s *Service) Modules(secrets bool) api.ModuleList {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.layerFixup() // the rules as used now
	out := api.ModuleList{Modules: []api.ModuleInfo{}}
	for _, m := range s.st.Modules {
		mod := s.module(m.Name)
		info := api.ModuleInfo{Name: m.Name, Description: m.Description, Source: moduleSourceText, Remote: m.URL != "", Interval: m.Interval,
			Enabled: m.Enabled, Via: m.Via, Rules: []string{}, Skipped: m.Skipped, Added: m.Added, Updated: m.Updated, Checked: m.Checked,
			LastError: m.LastError, Update: s.moduleUpdatePreview(m)}
		if info.Via == "" {
			info.Via = "proxy"
		}
		if m.URL != "" {
			info.Source = MaskURL(m.URL)
			if secrets {
				info.Source = m.URL
			}
		}
		if mod == nil {
			info.LastError = "the module's file is missing; remove it and add it again"
		} else {
			info.Hosts, info.DNSPolicy = len(mod.Hosts), len(mod.DNSPolicy)
			v, ok := s.modView[m.Name]
			if !ok { // off: how its rules would be used
				_, v = s.moduleLayer(s.withOverlayMode(s.prof), m, mod)
			}
			info.Rules, info.LeftOut = v.lines, v.leftOut
			if info.Rules == nil {
				info.Rules = []string{}
			}
		}
		out.Modules = append(out.Modules, info)
	}
	return out
}

// checkModules reads the remote modules that are due.
func (s *Service) checkModules(ctx context.Context) {
	s.mu.Lock()
	now := s.now()
	var due []string
	for _, m := range s.st.Modules {
		if m.URL == "" {
			continue
		}
		every, err := moduleInterval(m.Interval)
		if err != nil {
			every = moduleDefaultInterval
		}
		if m.Checked.IsZero() || now.Sub(m.Checked) >= every {
			due = append(due, m.Name)
		}
	}
	s.mu.Unlock()
	for _, name := range due {
		_, _ = s.CheckModule(ctx, api.ModuleRef{Name: name})
	}
}

// ModuleLoop checks remote modules for newer versions. A newer version is
// never used by itself: it waits to be looked at and applied.
func (s *Service) ModuleLoop(ctx context.Context) {
	t := time.NewTicker(moduleCheckEvery)
	defer t.Stop()
	for {
		s.checkModules(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// backupModulesLocked are the modules as a backup keeps them, in list
// order (never nil). Callers hold s.mu.
func (s *Service) backupModulesLocked() []backup.Module {
	out := []backup.Module{}
	for _, m := range s.st.Modules {
		mod := s.module(m.Name)
		if mod == nil {
			continue
		}
		out = append(out, backup.Module{Name: m.Name, URL: m.URL, Interval: m.Interval, Enabled: m.Enabled, Via: m.Via,
			Content: *mod, Skipped: slices.Clone(m.Skipped)})
	}
	return out
}

// restoredModules turns a backup's modules into the module list and
// contents, keeping what the current ones know (when added, checked) where
// a module is unchanged. Callers hold s.mu.
func (s *Service) restoredModules(mods []backup.Module) ([]moduleMeta, map[string]*profile.Module) {
	now := s.now()
	metas := []moduleMeta{}
	contents := map[string]*profile.Module{}
	for _, b := range mods {
		content := b.Content
		m := moduleMeta{Name: b.Name, Description: content.Description, URL: b.URL, Interval: b.Interval, Enabled: b.Enabled, Via: b.Via,
			Skipped: slices.Clone(b.Skipped), Added: now, Updated: now}
		if m.URL == "" {
			m.Interval = ""
		} else if m.Interval == "" {
			m.Interval = moduleDefaultInterval.String()
		}
		if i := slices.IndexFunc(s.st.Modules, func(x moduleMeta) bool { return x.Name == b.Name }); i >= 0 {
			cur := s.st.Modules[i]
			m.Added = cur.Added
			if old := s.module(b.Name); old != nil && moduleHash(old) == moduleHash(&content) {
				m.Updated = cur.Updated
			}
			if cur.URL == m.URL {
				m.Checked, m.LastError = cur.Checked, cur.LastError
			}
		}
		metas = append(metas, m)
		contents[b.Name] = &content
	}
	return metas, contents
}

// swapModules puts in another module list and its contents, returning
// what was there. Callers hold s.mu.
func (s *Service) swapModules(metas []moduleMeta, contents map[string]*profile.Module) ([]moduleMeta, map[string]*profile.Module) {
	prevMetas, prevMods := s.st.Modules, s.mods
	s.st.Modules, s.mods = metas, contents
	return prevMetas, prevMods
}

// saveRestoredModules writes the restored modules' files and removes the
// files of modules that are gone and of waiting updates. Callers hold s.mu.
func (s *Service) saveRestoredModules(old []moduleMeta) error {
	keep := map[string]bool{}
	for _, m := range s.st.Modules {
		keep[m.Name] = true
		if err := writeModuleFile(s.modulePath(m.Name), moduleFile{Module: *s.mods[m.Name], Skipped: m.Skipped}); err != nil {
			return err
		}
		_ = os.Remove(s.moduleNextPath(m.Name))
	}
	for _, m := range old {
		if !keep[m.Name] {
			_ = os.Remove(s.modulePath(m.Name))
			_ = os.Remove(s.moduleNextPath(m.Name))
		}
	}
	return nil
}
