package daemon

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/appblock"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/region"
)

// DefaultSites are what an everyday user wants to know they can open;
// everydaySites adds one of the country's own.
var DefaultSites = []api.Site{
	{ID: "google", Name: "Google", URL: "https://www.google.com/generate_204"},
	{ID: "youtube", Name: "YouTube", URL: "https://www.youtube.com/"},
	{ID: "chatgpt", Name: "ChatGPT", URL: "https://chatgpt.com/"},
	{ID: "github", Name: "GitHub", URL: "https://github.com/"},
	{ID: "netflix", Name: "Netflix", URL: "https://www.netflix.com/"},
}

// everydaySites is DefaultSites and one site of each country whose sites
// go directly (Baidu when there is none).
func everydaySites(direct []string) []api.Site {
	out := slices.Clone(DefaultSites)
	if len(direct) == 0 {
		direct = []string{region.China}
	}
	for _, id := range direct {
		switch id {
		case region.China:
			out = append(out, api.Site{ID: "baidu", Name: "百度", URL: "https://www.baidu.com/"})
		case region.Russia:
			out = append(out, api.Site{ID: "yandex", Name: "Yandex", URL: "https://ya.ru/"})
		case region.Iran:
			out = append(out, api.Site{ID: "digikala", Name: "Digikala", URL: "https://www.digikala.com/"})
		}
	}
	return out
}

// CheckSites opens each site through Linker's local proxy and reports
// whether it answered and how long the first response took.
func (s *Service) CheckSites(ctx context.Context, sites []api.Site) ([]api.SiteResult, error) {
	if !s.core.Running() {
		return nil, actFirst(errorf(api.CodeUnavailable, "turn Linker on first", "Linker is off"))
	}
	s.mu.Lock()
	if len(sites) == 0 {
		sites = everydaySites(localDirect(s.prof))
	}
	host, port, err := s.listenHostPort()
	s.mu.Unlock()
	if err != nil {
		return nil, errorf(api.CodeInvalid, "", "%v", err)
	}
	proxy := &url.URL{Scheme: "http", Host: net.JoinHostPort(host, strconv.Itoa(port))}
	client := &http.Client{
		Timeout:   8 * time.Second,
		Transport: &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true},
		// A redirect is an answer: do not follow it.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	out := make([]api.SiteResult, len(sites))
	var wg sync.WaitGroup
	for i, site := range sites {
		wg.Add(1)
		go func(i int, site api.Site) {
			defer wg.Done()
			res := api.SiteResult{Site: site}
			start := time.Now()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, site.URL, nil)
			if err == nil {
				req.Header.Set("User-Agent", "Mozilla/5.0 Linker-check")
				var resp *http.Response
				if resp, err = client.Do(req); err == nil {
					_, _ = io.CopyN(io.Discard, resp.Body, 4096)
					resp.Body.Close()
					res.OK = resp.StatusCode < 500
					res.Status = resp.StatusCode
					res.MS = int(time.Since(start).Milliseconds())
				}
			}
			if err != nil {
				res.Error = shortError(err)
			}
			if ex, err := s.Explain(ctx, api.ExplainRequest{}.WithHost(hostOf(site.URL))); err == nil {
				res.Via = ex.Node
			}
			out[i] = res
		}(i, site)
	}
	wg.Wait()
	return out, nil
}

func hostOf(u string) string {
	if p, err := url.Parse(u); err == nil {
		return p.Hostname()
	}
	return u
}

func shortError(err error) string {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "Client.Timeout"), strings.Contains(msg, "deadline exceeded"):
		return "timeout"
	case strings.Contains(msg, "connection refused"):
		return "refused"
	case strings.Contains(msg, "no such host"):
		return "dns"
	}
	if i := strings.LastIndex(msg, ": "); i >= 0 {
		return msg[i+2:]
	}
	return msg
}

// maxApps bounds appTracker: a daemon that runs for weeks sees programs
// whose path changes with each version (browser helpers, Homebrew
// kegs, `go run` builds in a temp directory). Past it, the apps seen
// longest ago are forgotten.
const maxApps = 1000

// appTracker remembers which apps used the network recently.
type appTracker struct {
	mu   sync.Mutex
	apps map[string]*api.AppInfo // by process path
	self string                  // Linker's own executable: its checks are not "apps"
}

func (a *appTracker) observe(conns []core.Connection, now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.apps == nil {
		a.apps = map[string]*api.AppInfo{}
	}
	for _, c := range conns {
		if c.Process == "" || (a.self != "" && c.Process == a.self) {
			continue
		}
		info, ok := a.apps[c.Process]
		if !ok {
			info = &api.AppInfo{Path: c.Process, Name: displayName(c.Process), Match: filepath.Base(c.Process)}
			a.apps[c.Process] = info
		}
		info.LastSeen = now
		if len(c.Chain) > 0 {
			info.Via = c.Chain[len(c.Chain)-1]
		}
		if c.Host != "" {
			info.LastHost = c.Host
		}
	}
	if len(a.apps) > maxApps {
		a.forgetOldest(len(a.apps) - maxApps)
	}
}

// forgetOldest drops the n apps seen longest ago. a.mu is held.
func (a *appTracker) forgetOldest(n int) {
	paths := make([]string, 0, len(a.apps))
	for p := range a.apps {
		paths = append(paths, p)
	}
	sort.Slice(paths, func(i, j int) bool { return a.apps[paths[i]].LastSeen.Before(a.apps[paths[j]].LastSeen) })
	for _, p := range paths[:n] {
		delete(a.apps, p)
	}
}

// displayName turns /Applications/Foo Bar.app/Contents/MacOS/foo into "Foo Bar".
func displayName(path string) string {
	if i := strings.Index(path, ".app/"); i >= 0 {
		return filepath.Base(path[:i])
	}
	return strings.TrimSuffix(filepath.Base(path), ".exe")
}

// isBackground tells programs people do not open as apps: on macOS
// anything outside an .app bundle (python, curl, daemons), on Windows
// programs under the Windows directory.
func isBackground(path string) bool {
	if strings.Contains(path, ".app/") {
		return false
	}
	if strings.Contains(path, `\`) || (len(path) > 1 && path[1] == ':') {
		p := strings.ToLower(path)
		return strings.Contains(p, `\windows\`)
	}
	return true
}

// mainExe reports whether a is a better path to show for an app than b:
// an app bundle beats a bare tool (it has an icon), and within a bundle the
// main executable (shortest path) beats its helpers.
func mainExe(a, b string) bool {
	ab, bb := strings.Contains(a, ".app/"), strings.Contains(b, ".app/")
	if ab != bb {
		return ab
	}
	return len(a) < len(b)
}

// AppIcon returns the PNG icon of an app seen recently (only those, so the
// API cannot be used to probe arbitrary files).
func (s *Service) AppIcon(path string) ([]byte, error) {
	s.apps.mu.Lock()
	_, ok := s.apps.apps[path]
	s.apps.mu.Unlock()
	if !ok {
		return nil, errorf(api.CodeNotFound, "list apps first: linker app list", "no recent app at %q", path)
	}
	b, err := s.icons.Get(path)
	if err != nil {
		return nil, errorf(api.CodeNotFound, "", "this app has no icon")
	}
	return b, nil
}

// TrackApps samples connections every few seconds until ctx ends.
func (s *Service) TrackApps(ctx context.Context) {
	tick := time.NewTicker(10 * time.Second) // the Apps page asks for fresh data itself
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			if st, ok := s.core.(core.Stats); ok && s.core.Running() {
				if conns, err := st.Connections(); err == nil {
					s.apps.observe(conns, now)
				}
			}
		}
	}
}

// Apps lists apps seen recently, newest first, with any per-app rule.
func (s *Service) Apps() api.AppList {
	var live []core.Connection
	if st, ok := s.core.(core.Stats); ok && s.core.Running() {
		if conns, err := st.Connections(); err == nil {
			s.apps.observe(conns, time.Now())
			live = conns
		}
	}
	s.apps.mu.Lock()
	// One row per app: helpers inside a .app (ChatGPT, browsers) and a
	// command-line tool of the same name (myco.app and myco) are one app.
	byApp := map[string]*api.AppInfo{}
	for _, a := range s.apps.apps {
		key := strings.ToLower(a.Name)
		cur, ok := byApp[key]
		if !ok {
			c := *a
			c.Matches = []string{a.Match}
			byApp[key] = &c
			continue
		}
		if !slices.Contains(cur.Matches, a.Match) {
			cur.Matches = append(cur.Matches, a.Match)
		}
		if mainExe(a.Path, cur.Path) {
			cur.Path, cur.Match = a.Path, a.Match
		}
		if a.LastSeen.After(cur.LastSeen) {
			cur.LastSeen, cur.LastHost, cur.Via = a.LastSeen, a.LastHost, a.Via
		}
	}
	s.apps.mu.Unlock()
	for _, a := range byApp {
		sort.Strings(a.Matches)
	}
	out := make([]api.AppInfo, 0, len(byApp))
	for _, a := range byApp {
		out = append(out, *a)
	}
	s.mu.Lock()
	isNode := s.nodeLookup()
	// The first PROCESS-NAME rule for each name, parsed once for all apps
	// rather than once per app (#206).
	type procRule struct {
		at     int
		policy string
		value  string
	}
	gone := s.goneLines()
	procs := map[string]procRule{}
	var procOrder []string
	for i, line := range s.prof.Rules {
		if r, err := profile.ParseRule(line); err == nil && r.Type == profile.RuleProcessName {
			k := strings.ToLower(r.Value)
			if _, seen := procs[k]; !seen {
				procs[k] = procRule{i, r.Policy, r.Value}
				procOrder = append(procOrder, k)
			}
		}
	}
	if s.platform == PlatformAndroid {
		// Apps are only known once they connect, and that list starts
		// empty on every start. On Android the phone lists every installed
		// app itself and takes its route from here, so an app with a
		// choice of its own but no connection yet since Linker started
		// would show "Home choice" while its rule still applies (V2EX).
		// List it by its package, with that rule.
		listed := map[string]bool{}
		for _, a := range out {
			for _, m := range a.Matches {
				listed[strings.ToLower(m)] = true
			}
		}
		for _, k := range procOrder {
			if !listed[k] {
				v := procs[k].value
				out = append(out, api.AppInfo{Name: v, Match: v, Matches: []string{v}})
			}
		}
	}
	for i := range out {
		first := -1
		for _, m := range out[i].Matches {
			if r, ok := procs[strings.ToLower(m)]; ok && (first < 0 || r.at < first) {
				first, out[i].Rule = r.at, r.policy
			}
		}
		policy := out[i].Rule
		if strings.HasPrefix(policy, "App: ") {
			// The app's own group: its route is the group's member.
			policy = s.st.Selected[policy]
		}
		out[i].Route = routeOf(s.prof, policy, withGone(isNode, gone))
		out[i].Gone = goneInfo(gone, policy)
		// On Android every app is a package; the app tells apps people
		// open from the rest itself (it knows the launcher's list).
		out[i].Background = s.platform != PlatformAndroid && isBackground(out[i].Path)
		out[i].Blocked = s.blockedApp(out[i].Name, out[i].Matches)
		out[i].Self = s.appExe != "" && strings.EqualFold(appblock.Folder(out[i].Path), appblock.Folder(s.appExe))
	}
	// A blocked app that ignores the system proxy never reaches Linker
	// (that is the block working): list it anyway, so it can be turned off.
	for _, b := range s.prof.AppBlock {
		if !slices.ContainsFunc(out, func(a api.AppInfo) bool {
			return a.Blocked && s.blockedApp(b.Name, a.Matches) && strings.EqualFold(a.Name, b.Name)
		}) {
			base := b.Path[strings.LastIndexAny(b.Path, `/\`)+1:]
			out = append(out, api.AppInfo{Name: b.Name, Path: b.Path, Match: base, Matches: []string{base}, Route: "follow", Blocked: true})
		}
	}
	s.mu.Unlock()
	// Where each app's open connections go right now: one app often talks
	// to a few places by different routes (its server through a line, a
	// mainland service direct), and its last connection alone misleads.
	names := map[string]string{} // process path -> app name
	s.apps.mu.Lock()
	for p, a := range s.apps.apps {
		names[p] = strings.ToLower(a.Name)
	}
	s.apps.mu.Unlock()
	type agg struct {
		n     int
		hosts []string
	}
	routes := map[string]map[string]*agg{}
	for _, c := range live {
		app, ok := names[c.Process]
		if !ok || len(c.Chain) == 0 {
			continue
		}
		via := c.Chain[len(c.Chain)-1]
		if routes[app] == nil {
			routes[app] = map[string]*agg{}
		}
		a := routes[app][via]
		if a == nil {
			a = &agg{}
			routes[app][via] = a
		}
		a.n++
		if c.Host != "" && !slices.Contains(a.hosts, c.Host) && len(a.hosts) < 3 {
			a.hosts = append(a.hosts, c.Host)
		}
	}
	for i := range out {
		for via, a := range routes[strings.ToLower(out[i].Name)] {
			out[i].Routes = append(out[i].Routes, api.AppRoutes{Via: via, Count: a.n, Hosts: a.hosts})
		}
		sort.Slice(out[i].Routes, func(x, y int) bool { return out[i].Routes[x].Count > out[i].Routes[y].Count })
	}
	// A fixed order (by name), so rows do not jump while people adjust them.
	sort.Slice(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if a != b {
			return a < b
		}
		return out[i].Path < out[j].Path
	})
	_, seen := byApp["magpie"]
	return api.AppList{Apps: out, Magpie: s.magpie(seen)}
}

// closeConns closes open connections that match, so the apps behind them
// reconnect and take the new route: a route change only applies to new
// connections, and an app with one long-lived connection (a chat app, a
// WebSocket) would otherwise stay on the old line indefinitely.
func (s *Service) closeConns(match func(core.Connection) bool) int {
	st, ok := s.core.(core.Stats)
	if !ok || !s.core.Running() {
		return 0
	}
	conns, err := st.Connections()
	if err != nil {
		return 0
	}
	n := 0
	for _, c := range conns {
		if match(c) && st.CloseConnection(c.ID) == nil {
			n++
		}
	}
	return n
}

// through reports whether a connection's route passes through name.
func through(name string) func(core.Connection) bool {
	return func(c core.Connection) bool { return slices.Contains(c.Chain, name) }
}
