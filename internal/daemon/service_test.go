package daemon

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/sysproxy"
)

type nopProxy struct{}

func (nopProxy) Enable(string, int) error      { return nil }
func (nopProxy) Disable() error                { return nil }
func (nopProxy) Get() (sysproxy.Status, error) { return sysproxy.Status{}, nil }

type nopCore struct{ core.Core }

func (nopCore) Name() string    { return "nop" }
func (nopCore) Version() string { return "0" }
func (nopCore) Running() bool   { return false }

func TestDefaultProfileAvoidsBusyPort(t *testing.T) {
	// Occupy the first default port if we can; if it is already busy (as on
	// many developer machines) the test still holds.
	if l, err := net.Listen("tcp", "127.0.0.1:7890"); err == nil {
		defer l.Close()
	}
	s, err := New(Config{Home: t.TempDir(), Core: nopCore{}, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	if s.prof.Listen == "127.0.0.1:7890" || !strings.HasPrefix(s.prof.Listen, "127.0.0.1:789") {
		t.Fatalf("listen = %s, want a free port in 7891-7899", s.prof.Listen)
	}
}

func TestTrafficSamplingAndReset(t *testing.T) {
	var tr trafficState
	start := time.Now()
	tr.add(start, 0, 0)
	tr.add(start.Add(time.Second), 100, 1000)
	if tr.upBPS != 100 || tr.downBPS != 1000 || len(tr.history) != 2 {
		t.Fatalf("rates = %d/%d history %d", tr.upBPS, tr.downBPS, len(tr.history))
	}
	// Counters going backwards (core restarted) must not give negative rates.
	tr.add(start.Add(2*time.Second), 10, 10)
	if tr.upBPS != 0 || tr.downBPS != 0 {
		t.Fatalf("after restart: %d/%d", tr.upBPS, tr.downBPS)
	}
	for i := 0; i < 2*historyLen; i++ {
		tr.add(start.Add(time.Duration(3+i)*time.Second), 10, 10)
	}
	if len(tr.history) != historyLen {
		t.Fatalf("history = %d", len(tr.history))
	}
	tr.reset() // used to crash: the reset replaced the held mutex
	tr.reset()
	if tr.upTotal != 0 || tr.history != nil {
		t.Fatal("reset did not clear")
	}
}

func TestSamplerWithStoppedCore(t *testing.T) {
	s, err := New(Config{Home: t.TempDir(), Core: nopCore{}, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2500*time.Millisecond)
	defer cancel()
	s.SampleTraffic(ctx) // must survive several ticks with the core stopped
	if tr := s.Traffic(); tr.Running {
		t.Fatalf("traffic = %+v", tr)
	}
}

func TestAppTrackerSkipsLinkerItself(t *testing.T) {
	a := appTracker{self: "/Applications/Linker.app/Contents/MacOS/linker-app"}
	a.observe([]core.Connection{
		{Process: "/Applications/Linker.app/Contents/MacOS/linker-app", Host: "google.com"},
		{Process: "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome", Host: "youtube.com", Chain: []string{"Proxy", "Tokyo"}},
		{Host: "no-process.test"},
	}, time.Now())
	if len(a.apps) != 1 {
		t.Fatalf("apps = %+v", a.apps)
	}
	for _, info := range a.apps {
		if info.Name != "Google Chrome" || info.Via != "Tokyo" || info.Match != "Google Chrome" {
			t.Fatalf("app = %+v", info)
		}
	}
}

func TestParseTraceAndRegionCache(t *testing.T) {
	c, ip := parseTrace([]byte("fl=123\nh=www.cloudflare.com\nip=203.0.113.7\nts=1\nloc=us\nwarp=off\n"))
	if c != "US" || ip != "203.0.113.7" {
		t.Fatalf("got %q %q", c, ip)
	}
	var rc regionCache
	path := t.TempDir() + "/regions.json"
	rc.load(path)
	now := time.Now()
	rc.put("A", api.Region{Country: "JP", CheckedAt: now})
	rc.put("B", api.Region{Error: "timeout", CheckedAt: now})
	if !rc.fresh("A", now) || rc.fresh("B", now) || rc.fresh("A", now.Add(25*time.Hour)) {
		t.Fatal("freshness wrong")
	}
	var again regionCache
	again.load(path)
	if again.get()["A"].Country != "JP" {
		t.Fatal("cache not persisted")
	}
}

func TestParseProbeIPInfo(t *testing.T) {
	r := parseProbe([]byte(`{"ip":"203.0.113.7","city":"Los Angeles","region":"California","country":"US","org":"AS906 DMIT"}`))
	if r.Country != "US" || r.City != "Los Angeles" || r.Area != "California" || r.Org != "AS906 DMIT" || r.IP != "203.0.113.7" {
		t.Fatalf("got %+v", r)
	}
	sb := parseProbe([]byte(`{"organization":"Chunghwa Telecom","city":"Taipei","region":"Taipei City","ip":"36.227.200.107","country":"Taiwan","country_code":"TW"}`))
	if sb.Country != "TW" || sb.City != "Taipei" || sb.Org != "Chunghwa Telecom" {
		t.Fatalf("ip.sb: %+v", sb)
	}
	if r := parseProbe([]byte("ip=1.2.3.4\nloc=TW\n")); r.Country != "TW" || r.City != "" {
		t.Fatalf("trace: %+v", r)
	}
}

// probeCore answers region probes from a table keyed by URL.
type probeCore struct {
	nopCore
	answers map[string]string // url -> body; missing means the fetch fails
}

func (probeCore) Running() bool { return true }
func (c probeCore) Fetch(_ context.Context, _, url string) ([]byte, error) {
	if b, ok := c.answers[url]; ok {
		return []byte(b), nil
	}
	return nil, context.DeadlineExceeded
}

func TestLocateNodesNeverInventsCity(t *testing.T) {
	cases := []struct {
		name    string
		answers map[string]string
		want    api.Region
	}{
		{"ipinfo", map[string]string{DefaultTraceURL: `{"ip":"203.0.113.7","city":"Los Angeles","country":"US"}`},
			api.Region{Country: "US", City: "Los Angeles", IP: "203.0.113.7"}},
		{"ip.sb after ipinfo fails", map[string]string{FallbackTraceURLs[0]: `{"city":"Taipei","country_code":"TW"}`},
			api.Region{Country: "TW", City: "Taipei"}},
		{"country only", map[string]string{DefaultTraceURL: `{"city":"Somewhere"}`, FallbackTraceURLs[1]: "loc=JP\nip=1.2.3.4\n"},
			api.Region{Country: "JP", IP: "1.2.3.4"}},
		{"city but no country anywhere", map[string]string{DefaultTraceURL: `{"city":"Somewhere"}`},
			api.Region{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, err := New(Config{Home: t.TempDir(), Core: probeCore{answers: tc.answers}, SystemProxy: nopProxy{}})
			if err != nil {
				t.Fatal(err)
			}
			got, err := s.LocateNodes(context.Background(), []string{"n"}, true)
			if err != nil {
				t.Fatal(err)
			}
			r := got["n"]
			if r.Country != tc.want.Country || r.City != tc.want.City || r.IP != tc.want.IP {
				t.Fatalf("got %+v, want %+v", r, tc.want)
			}
			if (tc.want.Country == "") != (r.Error != "") {
				t.Fatalf("error = %q", r.Error)
			}
		})
	}
}

func TestAppsMergeHelpersAndIconGuard(t *testing.T) {
	s, err := New(Config{Home: t.TempDir(), Core: nopCore{}, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	main := "/Applications/ChatGPT.app/Contents/MacOS/ChatGPT"
	helper := "/Applications/ChatGPT.app/Contents/Frameworks/Helper.app/Contents/MacOS/ChatGPT Helper"
	s.apps.observe([]core.Connection{{Process: helper, Host: "chatgpt.com", Chain: []string{"Proxy", "TW"}}}, now.Add(time.Second))
	s.apps.observe([]core.Connection{{Process: main, Host: "chat.openai.com", Chain: []string{"Proxy", "US"}}}, now)
	s.apps.observe([]core.Connection{{Process: "/Users/me/.local/bin/myco"}, {Process: "/Applications/myco.app/Contents/MacOS/myco-app"}}, now.Add(-time.Second))
	s.prof.Rules = append([]string{"PROCESS-NAME,ChatGPT Helper,DIRECT"}, s.prof.Rules...)
	got := s.Apps().Apps
	if len(got) != 2 {
		t.Fatalf("got %d rows, want ChatGPT and one myco: %+v", len(got), got)
	}
	a, m := got[0], got[1]
	if a.Name != "ChatGPT" || a.Path != main || a.Match != "ChatGPT" || a.LastHost != "chatgpt.com" || a.Via != "TW" {
		t.Fatalf("merged row = %+v", a)
	}
	if strings.Join(a.Matches, ",") != "ChatGPT,ChatGPT Helper" || a.Rule != "DIRECT" {
		t.Fatalf("matches %v rule %q: a helper's rule is the app's rule", a.Matches, a.Rule)
	}
	if m.Name != "myco" || !strings.Contains(m.Path, "myco.app/") || strings.Join(m.Matches, ",") != "myco,myco-app" {
		t.Fatalf("myco row = %+v (want the .app path, for its icon)", m)
	}
	if _, err := s.AppIcon("/etc/passwd"); err == nil {
		t.Fatal("icon for a path that is not a recent app")
	}
}

// fakeCore starts and stops without running anything.
type fakeCore struct {
	nopCore
	on *bool
}

func (c fakeCore) Check([]byte) error               { return nil }
func (c fakeCore) Start([]byte) error               { *c.on = true; return nil }
func (c fakeCore) Stop() error                      { *c.on = false; return nil }
func (c fakeCore) Running() bool                    { return *c.on }
func (fakeCore) Groups() ([]core.GroupState, error) { return nil, nil }

type countProxy struct {
	nopProxy
	on *bool
}

func (p countProxy) Enable(string, int) error { *p.on = true; return nil }
func (p countProxy) Disable() error           { *p.on = false; return nil }

func TestQuitAndRelaunchKeepsSystemProxy(t *testing.T) {
	home := t.TempDir()
	var coreOn, proxyOn bool
	open := func() *Service {
		s, err := New(Config{Home: home, Core: fakeCore{on: &coreOn}, SystemProxy: countProxy{on: &proxyOn}})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	if _, err := s.Start(api.StartRequest{SystemProxy: true}); err != nil {
		t.Fatal(err)
	}
	s.Shutdown() // quitting the app
	if coreOn || proxyOn {
		t.Fatal("quit should stop the core and restore the OS proxy")
	}
	if err := open().Resume(); err != nil { // launching it again
		t.Fatal(err)
	}
	if !coreOn || !proxyOn {
		t.Fatalf("after relaunch core=%v proxy=%v, want both on", coreOn, proxyOn)
	}

	// Without the system proxy, relaunch must not turn it on.
	s = open()
	if _, err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	s.Shutdown()
	if err := open().Resume(); err != nil {
		t.Fatal(err)
	}
	if !coreOn || proxyOn {
		t.Fatalf("after relaunch core=%v proxy=%v, want core only", coreOn, proxyOn)
	}
}

func TestRouteApp(t *testing.T) {
	var on bool
	s, err := New(Config{Home: t.TempDir(), Core: fakeCore{on: &on}, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	s.apps.observe([]core.Connection{
		{Process: "/Applications/ChatGPT.app/Contents/MacOS/ChatGPT"},
		{Process: "/Applications/ChatGPT.app/Contents/Frameworks/H.app/Contents/MacOS/ChatGPT Helper"},
	}, time.Now())
	route := func(via string) api.AppInfo {
		t.Helper()
		if _, err := s.RouteApp(api.AppRoute{Name: "ChatGPT", Via: via}); err != nil {
			t.Fatalf("via %s: %v", via, err)
		}
		return s.Apps().Apps[0]
	}
	countRules := func() (n int) {
		for _, l := range s.prof.Rules {
			if strings.HasPrefix(l, "PROCESS-NAME,ChatGPT") {
				n++
			}
		}
		return n
	}
	if a := route("us"); a.Route != "US" || a.Rule != "App: ChatGPT" || countRules() != 2 {
		t.Fatalf("US: route %q rule %q, %d rules", a.Route, a.Rule, countRules())
	}
	if a := route("auto"); a.Route != "auto" || countRules() != 2 {
		t.Fatalf("auto: route %q, %d rules", a.Route, countRules())
	}
	if a := route("US"); a.Route != "US" || s.st.Selected["App: ChatGPT"] != "Auto US" {
		t.Fatalf("second US choice: route %q, app group on %q", a.Route, s.st.Selected["App: ChatGPT"])
	}
	if a := route("direct"); a.Route != "direct" {
		t.Fatalf("direct: %q", a.Route)
	}
	if a := route("follow"); a.Route != "follow" || countRules() != 0 {
		t.Fatalf("follow: route %q, %d rules", a.Route, countRules())
	}
	groups := 0
	for _, g := range s.prof.Groups {
		if strings.HasPrefix(g.Name, "Auto") {
			groups++
		}
	}
	if groups != 2 {
		t.Fatalf("%d Auto groups, want 2 (all nodes, US)", groups)
	}
	// Both are smart groups: they choose per destination by themselves.
	for _, g := range s.prof.Groups {
		if strings.HasPrefix(g.Name, "Auto") && (g.Type != profile.GroupSmart || g.Pick != "" || (g.Name == "Auto US") != (g.Country == "US") || (g.Name == "Auto") != g.IncludeAll) {
			t.Fatalf("automatic group %+v", g)
		}
	}
	if _, err := s.RouteApp(api.AppRoute{Name: "ChatGPT", Via: "moon"}); err == nil {
		t.Fatal("bad route accepted")
	}
	if _, err := s.RouteApp(api.AppRoute{Name: "ChatGPT", Via: "node:nope"}); err == nil {
		t.Fatal("unknown node accepted")
	}
}

func TestBackgroundAndOrder(t *testing.T) {
	for path, want := range map[string]bool{
		"/Applications/Slack.app/Contents/MacOS/Slack":          false,
		"/opt/homebrew/bin/python3.12":                          true,
		"/usr/libexec/syspolicyd":                               true,
		`C:\Program Files\Google\Chrome\Application\chrome.exe`: false,
		`C:\Windows\System32\svchost.exe`:                       true,
	} {
		if got := isBackground(path); got != want {
			t.Errorf("isBackground(%q) = %v", path, got)
		}
	}
	s, err := New(Config{Home: t.TempDir(), Core: nopCore{}, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	s.apps.observe([]core.Connection{{Process: "/Applications/Zoom.app/Contents/MacOS/zoom"}}, now)
	s.apps.observe([]core.Connection{{Process: "/Applications/arc.app/Contents/MacOS/Arc"}}, now.Add(-time.Minute))
	s.apps.observe([]core.Connection{{Process: "/Applications/Dia.app/Contents/MacOS/Dia"}}, now.Add(time.Minute))
	var names []string
	for _, a := range s.Apps().Apps {
		names = append(names, a.Name)
	}
	if strings.Join(names, ",") != "arc,Dia,Zoom" {
		t.Fatalf("order %v, want by name regardless of last use", names)
	}
}

func TestNickname(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(home+"/profile.yaml", []byte("mode: rule\nlisten: 127.0.0.1:27999\nproxies:\n  - {name: tw-hinet-01, type: socks, server: 10.0.0.1, port: 1080}\ngroups:\n  - {name: Proxy, type: select, proxies: [tw-hinet-01]}\nrules:\n  - MATCH,Proxy\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	starts := 0
	var on bool
	s, err := New(Config{Home: home, Core: countingCore{fakeCore{on: &on}, &starts}, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	before := starts
	if _, err := s.SetNickname(api.Nickname{Name: "tw-hinet-01", Nickname: "  家里  台湾 "}); err != nil {
		t.Fatal(err)
	}
	if got := s.Status().Nicknames["tw-hinet-01"]; got != "家里 台湾" {
		t.Fatalf("nickname %q", got)
	}
	if starts != before {
		t.Fatal("a nickname reloaded the core")
	}
	again, _ := New(Config{Home: home, Core: nopCore{}, SystemProxy: nopProxy{}})
	if again.Status().Nicknames["tw-hinet-01"] != "家里 台湾" {
		t.Fatal("nickname not saved")
	}
	if _, err := s.SetNickname(api.Nickname{Name: "tw-hinet-01"}); err != nil || len(s.Status().Nicknames) != 0 {
		t.Fatalf("remove: %v %v", err, s.Status().Nicknames)
	}
	if _, err := s.SetNickname(api.Nickname{Name: "nope", Nickname: "x"}); err == nil {
		t.Fatal("nickname for an unknown node")
	}
}

type countingCore struct {
	fakeCore
	n *int
}

func (c countingCore) Start(b []byte) error { *c.n++; return c.fakeCore.Start(b) }

func TestRouteAppToNode(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(home+"/profile.yaml", []byte("mode: rule\nlisten: 127.0.0.1:27998\nproxies:\n  - {name: la-dmit, type: socks, server: 10.0.0.1, port: 1080}\ngroups:\n  - {name: Proxy, type: select, proxies: [la-dmit]}\nrules:\n  - MATCH,Proxy\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var on bool
	s, err := New(Config{Home: home, Core: fakeCore{on: &on}, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	s.apps.observe([]core.Connection{{Process: "/Applications/ChatGPT.app/Contents/MacOS/ChatGPT"}}, time.Now())
	for _, via := range []string{"node:la-dmit", "la-dmit"} {
		if _, err := s.RouteApp(api.AppRoute{Name: "ChatGPT", Via: via}); err != nil {
			t.Fatalf("%s: %v", via, err)
		}
		if a := s.Apps().Apps[0]; a.Route != "node:la-dmit" || s.st.Selected["App: ChatGPT"] != "la-dmit" {
			t.Fatalf("%s: route %q rule %q", via, a.Route, a.Rule)
		}
	}
}

// lineCore answers latency tests with a fixed series.
type lineCore struct {
	fakeCore
	ms []int // 0 means a failed sample
	i  *int
}

func (c lineCore) Groups() ([]core.GroupState, error) {
	return []core.GroupState{{Name: "Proxy", Type: "select", Members: []string{"tw"}, Selected: "tw", Now: "tw"}}, nil
}

func (c lineCore) Test(_ context.Context, names []string, _ string, _ time.Duration) ([]core.Delay, error) {
	v := c.ms[*c.i%len(c.ms)]
	*c.i++
	if v == 0 {
		return []core.Delay{{Name: names[0], Error: "timeout"}}, nil
	}
	return []core.Delay{{Name: names[0], MS: v}}, nil
}

func TestDiagnose(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	old := LocalTargets
	defer func() { LocalTargets = old }()

	run := func(targets []string, on bool, ms ...int) api.Diagnosis {
		t.Helper()
		LocalTargets = targets
		i := 0
		s, err := New(Config{Home: t.TempDir(), Core: lineCore{fakeCore: fakeCore{on: &on}, ms: ms, i: &i}, SystemProxy: nopProxy{}})
		if err != nil {
			t.Fatal(err)
		}
		d, err := s.Diagnose(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	good := []string{l.Addr().String()}
	if d := run(good, true, 120, 130, 125, 118, 122, 127); d.Verdict != "ok" || d.Node != "tw" || d.Line.AvgMS < 100 {
		t.Fatalf("steady line: %+v %+v", d, d.Line)
	}
	if d := run(good, true, 120, 0, 900, 0, 150, 0); d.Verdict != "line" || !d.Line.Bad {
		t.Fatalf("flaky line: %+v %+v", d, d.Line)
	}
	if d := run(good, false); d.Verdict != "off" || d.Line != nil {
		t.Fatalf("Linker off: %+v", d)
	}
	// A port nothing listens on: the local network looks down.
	l2, _ := net.Listen("tcp", "127.0.0.1:0")
	dead := l2.Addr().String()
	l2.Close()
	if d := run([]string{dead}, true, 120); d.Verdict != "offline" {
		t.Fatalf("no network: %+v", d)
	}
}

// speedCore: latency and download speed per node; records selections.
type speedCore struct {
	fakeCore
	ms       map[string]int
	bps      map[string]int64
	selected map[string]string
}

func (c speedCore) Test(_ context.Context, names []string, _ string, _ time.Duration) ([]core.Delay, error) {
	var out []core.Delay
	for _, n := range names {
		if ms, ok := c.ms[n]; ok {
			out = append(out, core.Delay{Name: n, MS: ms})
		} else {
			out = append(out, core.Delay{Name: n, Error: "timeout"})
		}
	}
	return out, nil
}

func (c speedCore) Download(_ context.Context, node, _ string, max int64) (int64, time.Duration, error) {
	return max, time.Duration(float64(max) / float64(c.bps[node]) * float64(time.Second)), nil
}

func (c speedCore) Select(group, member string) error { c.selected[group] = member; return nil }

func TestPickBySpeedPrefersBandwidthOverLatency(t *testing.T) {
	home := t.TempDir()
	// An old latency-only Auto group, as earlier versions made it.
	if err := os.WriteFile(home+"/profile.yaml", []byte(`mode: rule
listen: 127.0.0.1:27997
proxies:
  - {name: tw-test, type: socks, server: 10.0.0.1, port: 1080}
  - {name: la-fast, type: socks, server: 10.0.0.2, port: 1080}
  - {name: jp, type: socks, server: 10.0.0.3, port: 1080}
  - {name: dead, type: socks, server: 10.0.0.4, port: 1080}
groups:
  - {name: Proxy, type: select, proxies: [tw-test, la-fast, jp, dead]}
  - {name: Auto, type: url-test, include_all: true}
  - {name: Fastest, type: select, pick: speed, proxies: [tw-test, la-fast, jp, dead]}
rules:
  - MATCH,Proxy
`), 0o600); err != nil {
		t.Fatal(err)
	}
	on := true
	c := speedCore{
		fakeCore: fakeCore{on: &on},
		ms:       map[string]int{"tw-test": 60, "la-fast": 180, "jp": 120},                  // dead never answers
		bps:      map[string]int64{"tw-test": 200 << 10, "la-fast": 8 << 20, "jp": 2 << 20}, // bytes/s
		selected: map[string]string{},
	}
	s, err := New(Config{Home: home, Core: c, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	// The old Auto group becomes a smart one (it chooses per destination
	// by itself); a speed-picked group of the user's stays one.
	for _, g := range s.prof.Groups {
		if g.Name == "Auto" && (g.Type != "smart" || g.Pick != "") {
			t.Fatalf("old Auto group not migrated: %+v", g)
		}
		if g.Name == "Fastest" && (g.Type != "select" || g.Pick != "speed") {
			t.Fatalf("user's speed group changed: %+v", g)
		}
	}
	res, err := s.PickBySpeed(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := res.Groups["Auto"]; ok {
		t.Fatalf("speed picking moved the smart Auto group: %+v", res.Groups)
	}
	if res.Groups["Fastest"] != "la-fast" || c.selected["Fastest"] != "la-fast" {
		t.Fatalf("picked %q (selected %q), want la-fast: fastest download, not lowest latency", res.Groups["Fastest"], c.selected["Fastest"])
	}
	if _, ok := res.Speeds["dead"]; ok {
		t.Fatal("a node that does not answer was downloaded from")
	}
	if sp := res.Speeds["la-fast"]; sp.BPS < 7<<20 || sp.MS != 180 {
		t.Fatalf("la-fast speed %+v", sp)
	}
}

// connCore has open connections and records which get closed.
type connCore struct {
	fakeCore
	conns  []core.Connection
	closed *[]string
}

func (c connCore) Groups() ([]core.GroupState, error) { return nil, nil }
func (c connCore) Select(string, string) error        { return nil }
func (c connCore) Totals() (int64, int64, error)      { return 0, 0, nil }
func (c connCore) Connections() ([]core.Connection, error) {
	return c.conns, nil
}
func (c connCore) CloseConnection(id string) error {
	*c.closed = append(*c.closed, id)
	return nil
}

func TestRouteChangesMoveOpenConnections(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(home+"/profile.yaml", []byte("mode: rule\nlisten: 127.0.0.1:27996\nproxies:\n  - {name: tw, type: socks, server: 10.0.0.1, port: 1080}\n  - {name: la, type: socks, server: 10.0.0.2, port: 1080}\ngroups:\n  - {name: Proxy, type: select, proxies: [tw, la]}\nrules:\n  - MATCH,Proxy\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	on := true
	var closed []string
	c := connCore{fakeCore: fakeCore{on: &on}, closed: &closed, conns: []core.Connection{
		{ID: "myco-ws", Process: "/Applications/myco.app/Contents/MacOS/myco-app", Chain: []string{"Proxy", "tw"}},
		{ID: "chrome-la", Process: "/Applications/Chrome.app/Contents/MacOS/Chrome", Chain: []string{"Proxy", "la"}},
		{ID: "lark-direct", Process: "/Applications/Lark.app/Contents/MacOS/Lark", Chain: []string{"DIRECT"}},
	}}
	s, err := New(Config{Home: home, Core: c, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Select(api.SelectRequest{Group: "Proxy", Member: "la"}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(closed, ",") != "myco-ws" {
		t.Fatalf("switching Proxy to la closed %v, want only the connection still on tw", closed)
	}
	closed = closed[:0]
	if _, err := s.RouteApp(api.AppRoute{Name: "myco", Matches: []string{"myco-app"}, Via: "direct"}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(closed, ",") != "myco-ws" {
		t.Fatalf("routing myco closed %v, want only myco's connection", closed)
	}
}

func TestSpeedGroupNeverStartsOnFirstMember(t *testing.T) {
	home := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(home+"/"+name, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("profile.yaml", `mode: rule
listen: 127.0.0.1:27995
proxies:
  - {name: tw-test, type: socks, server: 10.0.0.1, port: 1080}
  - {name: sub/la-fast, type: socks, server: 10.0.0.2, port: 1080}
groups:
  - {name: Proxy, type: select, proxies: [tw-test, sub/la-fast]}
  - {name: Auto, type: select, pick: speed, proxies: [tw-test, sub/la-fast]}
rules:
  - MATCH,Proxy
`)
	// The saved choice was renamed by a subscription update; speeds from
	// an earlier run are on disk.
	write("state.json", `{"selected": {"Auto": "la-fast"}}`)
	write("speeds.json", `{"tw-test": {"bps": 300000}, "sub/la-fast": {"bps": 900000}}`)
	on := false
	s, err := New(Config{Home: home, Core: fakeCore{on: &on}, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	_, _, cfg, err := s.build(s.prof)
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Outbounds []struct {
			Tag     string `json:"tag"`
			Default string `json:"default"`
		} `json:"outbounds"`
	}
	if err := json.Unmarshal(cfg, &out); err != nil {
		t.Fatal(err)
	}
	for _, o := range out.Outbounds {
		if o.Tag == "Auto" && o.Default != "sub/la-fast" {
			t.Fatalf("Auto starts on %q, want the fastest known (sub/la-fast), not the first member", o.Default)
		}
	}
	ev := s.Events(0).Events
	if len(ev) == 0 || !strings.Contains(ev[len(ev)-1].Text, "Auto starts on sub/la-fast") {
		t.Fatalf("no event explaining the start choice: %+v", ev)
	}
}

func TestAppsSummarizeRoutes(t *testing.T) {
	on := true
	var closed []string
	c := connCore{fakeCore: fakeCore{on: &on}, closed: &closed, conns: []core.Connection{
		{ID: "1", Process: "/Applications/myco.app/Contents/MacOS/myco-app", Host: "hub.example", Chain: []string{"Proxy", "la"}},
		{ID: "2", Process: "/usr/local/bin/myco", Host: "hub.example", Chain: []string{"Proxy", "la"}},
		{ID: "3", Process: "/usr/local/bin/myco", Host: "open.feishu.cn", Chain: []string{"DIRECT"}},
	}}
	s, err := New(Config{Home: t.TempDir(), Core: c, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	apps := s.Apps().Apps
	if len(apps) != 1 {
		t.Fatalf("apps %+v", apps)
	}
	r := apps[0].Routes
	if len(r) != 2 || r[0].Via != "la" || r[0].Count != 2 || r[1].Via != "DIRECT" || r[1].Hosts[0] != "open.feishu.cn" {
		t.Fatalf("routes %+v", r)
	}
}

func TestAppRouteSwitchesWithoutReload(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(home+"/profile.yaml", []byte("mode: rule\nlisten: 127.0.0.1:27994\nproxies:\n  - {name: tw, type: socks, server: 10.0.0.1, port: 1080}\n  - {name: la, type: socks, server: 10.0.0.2, port: 1080}\ngroups:\n  - {name: Proxy, type: select, proxies: [tw, la]}\nrules:\n  - MATCH,Proxy\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	starts := 0
	on := false
	s, err := New(Config{Home: home, Core: countingCore{fakeCore{on: &on}, &starts}, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	s.apps.observe([]core.Connection{{Process: "/Applications/myco.app/Contents/MacOS/myco-app"}}, time.Now())
	route := func(via string) string {
		t.Helper()
		if _, err := s.RouteApp(api.AppRoute{Name: "myco", Via: via}); err != nil {
			t.Fatalf("%s: %v", via, err)
		}
		return s.Apps().Apps[0].Route
	}
	before := starts
	if r := route("auto"); r != "auto" || starts != before+1 {
		t.Fatalf("first choice: route %q, %d reloads (want 1: the app's group is new)", r, starts-before)
	}
	before = starts
	for _, via := range []string{"direct", "node:la", "proxy", "auto"} {
		want := via
		if r := route(via); r != want {
			t.Fatalf("%s: route %q", via, r)
		}
	}
	if starts != before {
		t.Fatalf("%d reloads switching between direct, a node, the home choice and auto; want none", starts-before)
	}
	if r := route("follow"); r != "follow" || starts != before+1 {
		t.Fatalf("follow: route %q, %d reloads (want 1: the rules go away)", r, starts-before)
	}
	for _, g := range s.prof.Groups {
		if g.Name == "App: myco" {
			t.Fatal("app group left behind after follow")
		}
	}
}

func (countingCore) Select(string, string) error { return nil }

// stoppingCore stops (as when enhanced mode switches cores) during the
// download checks.
type stoppingCore struct{ speedCore }

func (c stoppingCore) Download(context.Context, string, string, int64) (int64, time.Duration, error) {
	*c.on = false
	return 0, 0, core.ErrNotRunning
}

func TestPickBySpeedDiscardsResultsWhenCoreStops(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(home+"/profile.yaml", []byte(`mode: rule
listen: 127.0.0.1:27996
proxies:
  - {name: a, type: socks, server: 10.0.0.1, port: 1080}
  - {name: b, type: socks, server: 10.0.0.2, port: 1080}
groups:
  - {name: Proxy, type: select, proxies: [a, b]}
  - {name: Auto, type: select, pick: speed, include_all: true}
rules:
  - MATCH,Proxy
`), 0o600); err != nil {
		t.Fatal(err)
	}
	on := true
	c := stoppingCore{speedCore{fakeCore: fakeCore{on: &on}, ms: map[string]int{"a": 50, "b": 60}, bps: map[string]int64{}, selected: map[string]string{}}}
	s, err := New(Config{Home: home, Core: c, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	s.st.Selected = map[string]string{"Auto": "b"}
	if _, err := s.PickBySpeed(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := s.Speeds().Speeds; len(got) != 0 {
		t.Fatalf("failures from a stopped core were saved: %+v", got)
	}
	if s.st.Selected["Auto"] != "b" || c.selected["Auto"] != "" {
		t.Fatalf("a stopped core's check moved the group: state %q, core %q", s.st.Selected["Auto"], c.selected["Auto"])
	}
}

// stuckCore is a running core whose Groups call hangs until released, as
// a stalled Linker Helper's would.
type stuckCore struct {
	fakeCore
	asked   chan struct{}
	release chan struct{}
}

func (c stuckCore) Groups() ([]core.GroupState, error) {
	c.asked <- struct{}{}
	<-c.release
	return nil, nil
}

// TestStatusAsksCoreOutsideLock: while the core (the helper, in enhanced
// mode) is slow to answer Status, other requests are not held up.
func TestStatusAsksCoreOutsideLock(t *testing.T) {
	home := t.TempDir()
	prof := "mode: rule\nlisten: 127.0.0.1:27997\nproxies:\n  - {name: us-1, type: socks, server: 10.0.0.1, port: 1080}\nrules:\n  - MATCH,us-1\n"
	if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(prof), 0o600); err != nil {
		t.Fatal(err)
	}
	on := true
	c := stuckCore{fakeCore{on: &on}, make(chan struct{}), make(chan struct{})}
	s, err := New(Config{Home: home, Core: c, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan api.Status)
	go func() { done <- s.Status() }()
	<-c.asked // Status is waiting for the core
	got := make(chan struct{})
	go func() { s.GetProfile(false); close(got) }()
	select {
	case <-got:
	case <-time.After(5 * time.Second):
		t.Fatal("a request waited for the core behind Status")
	}
	close(c.release)
	if st := <-done; !st.Running {
		t.Fatalf("status %+v", st)
	}
}
