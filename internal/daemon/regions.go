package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/profile"
)

// Probe URLs answer with the caller's IP and location. Fetched through a
// node they tell where that node's traffic exits: the node's name or its
// server address often says nothing about it. ipinfo gives the city too;
// Cloudflare's trace (country only) is the fallback.
const (
	DefaultTraceURL = "https://ipinfo.io/json"
)

// FallbackTraceURLs are tried in order when the default fails: some exits
// (e.g. a Taiwan HiNet node) cannot reach ipinfo but reach ip.sb.
var FallbackTraceURLs = []string{"https://api.ip.sb/geoip", "https://www.cloudflare.com/cdn-cgi/trace"}

// regionTTL is how long a measured region is trusted.
const regionTTL = 24 * time.Hour

// maxRegions bounds the region cache, which is saved by node name: a
// subscription that renames its nodes at each update would otherwise
// add a set of names every time. Past it, the regions measured longest
// ago are forgotten.
const maxRegions = 4096

type regionCache struct {
	mu   sync.Mutex
	path string
	m    map[string]api.Region // by node name
}

func (c *regionCache) load(path string) {
	c.path = path
	c.m = map[string]api.Region{}
	if b, err := os.ReadFile(path); err == nil {
		_ = json.Unmarshal(b, &c.m)
	}
	c.trim()
}

// trim forgets the regions measured longest ago past maxRegions.
func (c *regionCache) trim() {
	if len(c.m) <= maxRegions {
		return
	}
	names := make([]string, 0, len(c.m))
	for n := range c.m {
		names = append(names, n)
	}
	sort.Slice(names, func(i, j int) bool { return c.m[names[i]].CheckedAt.Before(c.m[names[j]].CheckedAt) })
	for _, n := range names[:len(names)-maxRegions] {
		delete(c.m, n)
	}
}

func (c *regionCache) get() map[string]api.Region {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]api.Region, len(c.m))
	for k, v := range c.m {
		out[k] = v
	}
	return out
}

func (c *regionCache) fresh(name string, now time.Time) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	r, ok := c.m[name]
	return ok && r.Country != "" && now.Sub(r.CheckedAt) < regionTTL
}

func (c *regionCache) put(name string, r api.Region) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.m[name] = r
	c.trim()
	if c.path == "" {
		return
	}
	b, _ := json.MarshalIndent(c.m, "", "  ")
	_ = os.MkdirAll(filepath.Dir(c.path), 0o700)
	_ = os.WriteFile(c.path, b, 0o600)
}

// parseProbe reads either ipinfo JSON or Cloudflare trace lines.
func parseProbe(body []byte) api.Region {
	var r api.Region
	if b := strings.TrimSpace(string(body)); strings.HasPrefix(b, "{") {
		// ipinfo: country, region, org; ip.sb: country_code, region, organization.
		var j struct {
			IP           string `json:"ip"`
			City         string `json:"city"`
			Region       string `json:"region"`
			Country      string `json:"country"`
			CountryCode  string `json:"country_code"`
			Org          string `json:"org"`
			Organization string `json:"organization"`
		}
		if json.Unmarshal(body, &j) == nil {
			r.IP, r.City, r.Area = j.IP, j.City, j.Region
			r.Country = strings.ToUpper(j.CountryCode)
			if len(j.Country) == 2 {
				r.Country = strings.ToUpper(j.Country)
			}
			r.Org = j.Org
			if r.Org == "" {
				r.Org = j.Organization
			}
		}
		return r
	}
	r.Country, r.IP = parseTrace(body)
	return r
}

// parseTrace reads "key=value" lines from the trace endpoint.
func parseTrace(body []byte) (country, ip string) {
	for _, line := range strings.Split(string(body), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		switch k {
		case "loc":
			country = strings.ToUpper(v)
		case "ip":
			ip = v
		}
	}
	return country, ip
}

// SetTraceURL points region probes at another endpoint (tests).
func (s *Service) SetTraceURL(u string) { s.traceURL.Store(u) }

// Regions returns measured exit regions by node name.
func (s *Service) Regions() map[string]api.Region { return s.regions.get() }

// LocateNodes measures where each named node's traffic exits (every node
// when names is empty), skipping recent results unless force.
func (s *Service) LocateNodes(ctx context.Context, names []string, force bool) (map[string]api.Region, error) {
	f, ok := s.core.(core.Fetcher)
	if !ok {
		return nil, errorf(api.CodeUnsupported, "", "this core cannot fetch through a node")
	}
	if !s.core.Running() {
		return nil, actFirst(errorf(api.CodeUnavailable, "turn Linker on first", "Linker is off"))
	}
	if len(names) == 0 {
		s.mu.Lock()
		r, err := s.resolve(s.prof)
		s.mu.Unlock()
		if err != nil {
			return nil, errorf(api.CodeInvalid, "", "%v", err)
		}
		for _, n := range r.Nodes {
			names = append(names, n.Name)
		}
	}
	before := s.regions.get()
	now := time.Now()
	sem := make(chan struct{}, 6)
	var wg sync.WaitGroup
	for _, name := range names {
		if !force && s.regions.fresh(name, now) {
			continue
		}
		wg.Add(1)
		go func(name string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			pctx, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			var r api.Region
			var err error
			for _, u := range append([]string{s.traceURL.Load().(string)}, FallbackTraceURLs...) {
				var body []byte
				if body, err = f.Fetch(pctx, name, u); err == nil {
					if r = parseProbe(body); r.Country != "" {
						break
					}
					err = errors.New("no location in answer")
				}
			}
			if err != nil {
				// No country measured: drop anything a probe half-answered
				// (a city without a country is not a measurement).
				r = api.Region{Error: shortError(err), CheckedAt: time.Now().UTC()}
				// Keep a previous good answer rather than forgetting it.
				if old, ok := s.regions.get()[name]; ok && old.Country != "" {
					old.Error = r.Error
					r = old
				}
			} else {
				r.CheckedAt = time.Now().UTC()
			}
			s.regions.put(name, r)
		}(name)
	}
	wg.Wait()
	after := s.regions.get()
	s.reloadIfCountriesMoved(before, after)
	return after, nil
}

// reloadIfCountriesMoved reloads a running core when a node's exit country
// changed and the profile has country groups, whose members depend on it.
func (s *Service) reloadIfCountriesMoved(before, after map[string]api.Region) {
	moved := false
	for n, r := range after {
		if r.Country != "" && r.Country != before[n].Country {
			moved = true
			break
		}
	}
	if !moved {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// A protected Helper core that does not answer is not stopped: apply
	// queues the reload.
	if running, known := s.autoRunStateLocked(); known && !running || !slices.ContainsFunc(s.prof.Groups, func(g profile.Group) bool { return g.Country != "" }) {
		return
	}
	if _, err := s.apply(s.prof, false, sum(api.SumNodesLocated, "node locations changed")); err != nil {
		s.lastErr = err.Error()
	}
}

// locateInBackground runs after the core starts, so locations fill in by themselves.
func (s *Service) locateInBackground() {
	s.goBackground(context.Background(), func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		_, _ = s.LocateNodes(ctx, nil, false)
	})
}

// resolve expands p with the measured exit countries, for country groups.
func (s *Service) resolve(p *profile.Profile) (*profile.Resolved, error) {
	regions := s.regions.get()
	return p.ResolveWith(s.subNodes, func(n string) string { return regions[n].Country })
}
