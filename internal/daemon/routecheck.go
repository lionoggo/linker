package daemon

import (
	"context"
	"math/rand/v2"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/region"
	"github.com/chenhg5/linker/internal/route"
	"github.com/chenhg5/linker/internal/sitecheck"
)

// Pacing of the site check: a few sites at once, the tries to one site
// one after another with a random gap, so no site sees a burst.
const (
	siteTries       = 3
	siteConcurrency = 3
	siteMinGap      = 200 * time.Millisecond
	siteMaxGap      = 600 * time.Millisecond
	siteTimeout     = 6 * time.Second // one try
)

// siteCheckState is the site check's: one at a time, and the last result.
type siteCheckState struct {
	mu      sync.Mutex
	running bool
	last    api.RouteCheck
	// sites and opts replace the fixed list and the TLS settings in tests.
	sites []sitecheck.Site
	opts  sitecheck.Options
}

func siteInfo(s sitecheck.Site) api.RouteCheckSite {
	return api.RouteCheckSite{ID: s.ID, Name: s.Name, Host: s.Host, Category: s.Category}
}

func (s *Service) siteList() []sitecheck.Site {
	s.sitechk.mu.Lock()
	defer s.sitechk.mu.Unlock()
	if s.sitechk.sites != nil {
		return s.sitechk.sites
	}
	return sitecheck.Sites
}

func siteInfos(sites []sitecheck.Site, direct []string) []api.RouteCheckSite {
	out := make([]api.RouteCheckSite, len(sites))
	for i, x := range sites {
		out[i] = siteInfo(x)
		out[i].Usual = x.Usual(direct)
	}
	return out
}

// usualSites are the sites a check visits when none is asked for.
func usualSites(all []sitecheck.Site, direct []string) []sitecheck.Site {
	var out []sitecheck.Site
	for _, x := range all {
		if x.Usual(direct) {
			out = append(out, x)
		}
	}
	return out
}

// LastRouteCheck is GET /v1/route/check: the last result, and the sites.
func (s *Service) LastRouteCheck() api.RouteCheck {
	sites := s.siteList()
	s.mu.Lock()
	direct := localDirect(s.prof)
	s.mu.Unlock()
	s.sitechk.mu.Lock()
	defer s.sitechk.mu.Unlock()
	out := s.sitechk.last
	out.Results = slices.Clone(out.Results)
	if out.Results == nil {
		out.Results = []api.RouteCheckResult{}
	}
	out.Sites = siteInfos(sites, direct)
	return out
}

// CheckRoutes visits the sites through Linker's proxy port as it runs now
// and says, for each, how it went and which rule and line the core used.
func (s *Service) CheckRoutes(ctx context.Context, req api.RouteCheckRequest) (api.RouteCheck, error) {
	all := s.siteList()
	sites, err := pickSites(all, req.Sites)
	if err != nil {
		return api.RouteCheck{}, errorf(api.CodeBadRequest, "GET /v1/route/check (linker route check --help) lists the sites", "%v", err)
	}
	s.mu.Lock()
	running := s.core.Running()
	host, port, lerr := s.listenHostPort()
	mode := s.effectiveMode(s.prof)
	facts := sitecheck.Facts{LocalDirect: localDirect(s.prof)}
	if len(req.Sites) == 0 {
		sites = usualSites(all, facts.LocalDirect)
	}
	s.mu.Unlock()
	if !running {
		return api.RouteCheck{}, errorf(api.CodeUnavailable, "turn Linker on first (`linker core start`): the check goes through it", "Linker is off")
	}
	if lerr != nil {
		return api.RouteCheck{}, errorf(api.CodeInternal, "", "listen address: %v", lerr)
	}
	stats, _ := s.core.(core.Stats)
	s.sitechk.mu.Lock()
	if s.sitechk.running {
		s.sitechk.mu.Unlock()
		return api.RouteCheck{}, errorf(api.CodeConflict, "wait for it to finish (a few seconds)", "a route check is already running")
	}
	s.sitechk.running = true
	opts := s.sitechk.opts
	s.sitechk.mu.Unlock()
	if opts.Timeout == 0 {
		opts.Timeout = siteTimeout
	}
	defer func() {
		s.sitechk.mu.Lock()
		s.sitechk.running = false
		s.sitechk.mu.Unlock()
	}()

	proxy := net.JoinHostPort(host, strconv.Itoa(port))
	out := api.RouteCheck{CheckedAt: time.Now().UTC(), Mode: mode, Results: make([]api.RouteCheckResult, len(sites)), Sites: siteInfos(all, facts.LocalDirect)}
	sem := make(chan struct{}, siteConcurrency)
	var wg sync.WaitGroup
	for i, site := range sites {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			out.Results[i] = s.checkSite(ctx, proxy, site, stats, facts, opts)
		}()
	}
	wg.Wait()
	// What route explain predicts, where it can tell offline (no lookup
	// is made for it): a difference is worth showing.
	groupType := s.groupTypes()
	for i, site := range sites {
		res := &out.Results[i]
		// With no connection to read the real line from (a REJECT rule,
		// or a lookup that failed: the core tracks neither), the host is
		// resolved so rules by address can say something.
		req := api.ExplainRequest{Request: route.Request{Host: site.Host, Port: opts.Port443(), Network: "tcp", Protocol: "tls"}, Resolve: len(res.Chain) == 0}
		ex, err := s.Explain(ctx, req)
		if err != nil || ex.Node == "" {
			continue
		}
		if len(res.Chain) == 0 {
			// Better than nothing, said as unsure when it is.
			res.Predicted, res.PredictedRule, res.PredictedUnsure = ex.Node, ex.Rule, len(ex.Uncertain) > 0
			continue
		}
		if len(ex.Uncertain) > 0 {
			continue // no hint from a guess
		}
		if routeDiffers(res.Rule, res.Chain, ex, groupType) {
			res.Predicted, res.PredictedRule = ex.Node, ex.Rule
			if res.Hint == "" {
				res.Hint = sitecheck.HintDiffers
			}
		}
	}
	if ctx.Err() == nil {
		s.sitechk.mu.Lock()
		s.sitechk.last = out
		s.sitechk.mu.Unlock()
	}
	return out, ctx.Err()
}

// pickSites are the sites with these ids, in list order; none: all.
func pickSites(all []sitecheck.Site, ids []string) ([]sitecheck.Site, error) {
	if len(ids) == 0 {
		return all, nil
	}
	for _, id := range ids {
		if !slices.ContainsFunc(all, func(x sitecheck.Site) bool { return x.ID == id }) {
			var known []string
			for _, x := range all {
				known = append(known, x.ID)
			}
			return nil, &unknownSite{id, known}
		}
	}
	var out []sitecheck.Site
	for _, x := range all {
		if slices.Contains(ids, x.ID) {
			out = append(out, x)
		}
	}
	return out, nil
}

type unknownSite struct {
	id    string
	known []string
}

func (e *unknownSite) Error() string {
	return "unknown site " + strconv.Quote(e.id) + " (sites: " + strings.Join(e.known, ", ") + ")"
}

// checkSite makes the tries to one site.
func (s *Service) checkSite(ctx context.Context, proxy string, site sitecheck.Site, stats core.Stats, facts sitecheck.Facts, opts sitecheck.Options) api.RouteCheckResult {
	res := api.RouteCheckResult{RouteCheckSite: siteInfo(site)}
	var lats []time.Duration
	for t := 0; t < siteTries && ctx.Err() == nil; t++ {
		if t > 0 {
			gap := siteMinGap + time.Duration(rand.Int64N(int64(siteMaxGap-siteMinGap)))
			select {
			case <-ctx.Done():
			case <-time.After(gap):
			}
		}
		var conn *core.Connection
		v := sitecheck.Do(ctx, proxy, site.Host, opts, func(lp int) { conn = openConn(stats, lp) })
		if conn == nil && v.LocalPort != 0 {
			conn = s.closedConn(v.LocalPort)
		}
		res.Tries++
		if conn != nil && len(res.Chain) == 0 && len(conn.Chain) > 0 {
			res.Chain = slices.Clone(conn.Chain)
			res.Rule, res.Layer = s.lineOfRule(conn.Rule), s.layerOfRule(conn.Rule)
		}
		if v.Fail == "" {
			res.Reached, res.Status = true, v.Status
			lats = append(lats, v.Latency)
			continue
		}
		res.Failed++
		res.Fail, res.FailText = v.Fail, ""
		if conn != nil && conn.Error != "" {
			res.FailText = conn.Error
		}
		if v.Fail == sitecheck.FailTimeout || v.Fail == sitecheck.FailProxy {
			// Another try would only wait as long again.
			break
		}
	}
	if m := sitecheck.Median(lats); m > 0 {
		res.LatencyMS = max(1, int(m/time.Millisecond))
	}
	direct := len(res.Chain) > 0 && res.Chain[len(res.Chain)-1] == profile.PolicyDirect
	res.Hint = sitecheck.Hint(site, facts, direct, res.Reached, res.Fail)
	return res
}

// openConn finds the core's open connection that came from localPort on
// this computer.
func openConn(stats core.Stats, localPort int) *core.Connection {
	if stats == nil || localPort == 0 {
		return nil
	}
	conns, err := stats.Connections()
	if err != nil {
		return nil
	}
	return findBySource(conns, localPort)
}

// closedConn finds it among the connections the core closed (a try that
// failed fast), waiting briefly for the core to report it.
func (s *Service) closedConn(localPort int) *core.Connection {
	for i := 0; i < 5; i++ {
		s.pollClosed()
		if c := findBySource(s.reqs.closed(), localPort); c != nil {
			return c
		}
		time.Sleep(100 * time.Millisecond)
	}
	return nil
}

func findBySource(conns []core.Connection, localPort int) *core.Connection {
	port := strconv.Itoa(localPort)
	for i := len(conns) - 1; i >= 0; i-- {
		c := conns[i]
		if c.SourcePort != port {
			continue
		}
		if ip := net.ParseIP(c.SourceIP); ip != nil && !ip.IsLoopback() {
			continue
		}
		return &c
	}
	return nil
}

// localDirect lists the countries (region ids) whose sites the profile
// sends directly: a rule of the region's (GEOSITE,cn or GEOIP,ru, also
// inside AND/OR) with DIRECT.
func localDirect(p *profile.Profile) []string {
	of := map[string]string{} // rule key -> region
	for _, r := range region.All {
		for _, spec := range r.Rules {
			typ, value, _ := catSpec(spec)
			of[ruleKey(typ, value)] = r.ID
		}
	}
	found := map[string]bool{}
	for _, line := range p.Rules {
		r, err := profile.ParseRule(line)
		if err != nil || r.Policy != profile.PolicyDirect {
			continue
		}
		r.Walk(func(x profile.Rule) {
			if id, ok := of[ruleKey(x.Type, x.Value)]; ok {
				found[id] = true
			}
		})
	}
	var out []string
	for _, r := range region.All {
		if found[r.ID] {
			out = append(out, r.ID)
		}
	}
	return out
}

// SetRouteCheckSites replaces the route check's sites and TLS settings:
// for tests, which visit a local server.
func (s *Service) SetRouteCheckSites(sites []sitecheck.Site, opts sitecheck.Options) {
	s.sitechk.mu.Lock()
	defer s.sitechk.mu.Unlock()
	s.sitechk.sites, s.sitechk.opts = sites, opts
}

// groupTypes gives a policy group's type (select, url-test, ...), "" for
// what is not a group.
func (s *Service) groupTypes() func(string) string {
	s.mu.Lock()
	groups, _ := s.groupsLocked()
	s.mu.Unlock()
	types := make(map[string]string, len(groups))
	for _, g := range groups {
		types[g.Name] = g.Type
	}
	return func(name string) string { return types[name] }
}

// routeDiffers says whether the real route (the rule line and chain the
// core reported) differs from route explain's prediction in a way worth
// a hint: the matched rule, or the policy the rule names. The last line
// counts only when every group on explain's way is a select group: a
// load-balance group picks per connection (and the core's chain ends at
// the group), smart per destination, and url-test or fallback may have
// moved since; there a different line is no sign of anything wrong.
func routeDiffers(realRule string, realChain []string, ex *route.Explanation, groupType func(string) string) bool {
	norm := func(s string) string { return strings.ToLower(strings.ReplaceAll(s, " ", "")) }
	if realRule != "" && ex.Rule != "" && norm(realRule) != norm(ex.Rule) {
		return true
	}
	if len(realChain) == 0 {
		return false
	}
	first := ex.Policy
	if len(ex.Chain) > 0 {
		first = ex.Chain[0]
	}
	if first != "" && first != realChain[0] {
		return true
	}
	for _, p := range ex.Chain {
		if t := groupType(p); t != "" && t != profile.GroupSelect {
			return false
		}
	}
	if groupType(realChain[len(realChain)-1]) != "" {
		// The core's chain can stop at a group: compare the steps it gives.
		return len(realChain) > len(ex.Chain) || !slices.Equal(realChain, ex.Chain[:len(realChain)])
	}
	return ex.Node != realChain[len(realChain)-1]
}
