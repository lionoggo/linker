package daemon

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/core"
)

// On Android the daemon names apps by package (the VPN asks the system who
// owns a connection), lists them all as apps, and a per-app route becomes
// a package_name rule in the phone's config. An app not seen yet can be
// routed by its package.
func TestAndroidAppsAndRoutes(t *testing.T) {
	var on bool
	s, err := New(Config{Home: t.TempDir(), Core: fakeCore{on: &on}, Platform: PlatformAndroid})
	if err != nil {
		t.Fatal(err)
	}
	s.apps.observe([]core.Connection{{Process: "org.telegram.messenger", Host: "api.telegram.org", Chain: []string{"Proxy", "DIRECT"}}}, time.Now())
	got := s.Apps().Apps
	if len(got) != 1 {
		t.Fatalf("apps = %+v", got)
	}
	a := got[0]
	if a.Name != "org.telegram.messenger" || a.Match != "org.telegram.messenger" || a.Background || a.Route != "follow" {
		t.Fatalf("app = %+v", a)
	}

	for _, pkg := range []string{"org.telegram.messenger", "com.openai.chatgpt"} {
		if _, err := s.RouteApp(api.AppRoute{Name: pkg, Via: "direct"}); err != nil {
			t.Fatalf("route %s: %v", pkg, err)
		}
	}
	for _, a := range s.Apps().Apps {
		if a.Name == "org.telegram.messenger" && a.Route != "direct" {
			t.Fatalf("route = %q, want direct", a.Route)
		}
	}
	r, err := s.resolve(s.prof)
	if err != nil {
		t.Fatal(err)
	}
	res, err := compile.SingBox(r, compile.Options{Platform: compile.PlatformAndroid})
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Route struct {
			Rules       []map[string]any `json:"rules"`
			FindProcess bool             `json:"find_process"`
		} `json:"route"`
	}
	if err := json.Unmarshal(res.JSON(), &cfg); err != nil {
		t.Fatal(err)
	}
	found := map[string]string{}
	for _, rule := range cfg.Route.Rules {
		if pkg, ok := rule["package_name"].(string); ok {
			found[pkg], _ = rule["outbound"].(string)
		}
	}
	for _, pkg := range []string{"org.telegram.messenger", "com.openai.chatgpt"} {
		if found[pkg] != "App: "+pkg {
			t.Fatalf("package_name rules = %v, want %s through its group", found, pkg)
		}
	}
	if !cfg.Route.FindProcess || strings.Contains(string(res.JSON()), `"process_name"`) {
		t.Fatalf("find_process %v; config %s", cfg.Route.FindProcess, res.JSON())
	}
}

// closedCore reports one closed connection, as a phone app's short request.
type closedCore struct {
	nopCore
	closed []core.Connection
}

func (c *closedCore) Running() bool { return false }
func (c *closedCore) ClosedConnections(since uint64) ([]core.Connection, uint64, error) {
	if since > 0 {
		return nil, since, nil
	}
	return c.closed, 1, nil
}

// On Android a connection that closed between samples still lists its app;
// a desktop lists only apps with open connections, as before.
func TestAndroidAppsFromClosedConnections(t *testing.T) {
	for _, tc := range []struct {
		platform string
		want     int
	}{{PlatformAndroid, 1}, {"", 0}} {
		cc := &closedCore{closed: []core.Connection{{ID: "1", Process: "com.android.shell", Host: "203.0.113.5"}}}
		s, err := New(Config{Home: t.TempDir(), Core: cc, Platform: tc.platform, SystemProxy: nopProxy{}})
		if err != nil {
			t.Fatal(err)
		}
		s.sampleUsage(time.Now())
		if got := s.Apps().Apps; len(got) != tc.want {
			t.Fatalf("platform %q: apps = %+v", tc.platform, got)
		}
	}
}

// An app's own route survives a restart, and the app shows it before it
// connects again: the phone lists every installed app and takes the
// route from the daemon, which only learns apps from their connections.
func TestAndroidAppRouteListedAfterRestart(t *testing.T) {
	home := t.TempDir()
	var on bool
	s, err := New(Config{Home: home, Core: fakeCore{on: &on}, Platform: PlatformAndroid})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ImportNodes(api.ImportRequest{Text: "ss://YWVzLTI1Ni1nY206cGFzcw@1.2.3.4:8388#JP%2001"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RouteApp(api.AppRoute{Name: "org.telegram.messenger", Via: "node:JP 01"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RouteApp(api.AppRoute{Name: "com.openai.chatgpt", Via: "direct"}); err != nil {
		t.Fatal(err)
	}

	s2, err := New(Config{Home: home, Core: fakeCore{on: &on}, Platform: PlatformAndroid})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, a := range s2.Apps().Apps {
		got[a.Match] = a.Route
	}
	if got["org.telegram.messenger"] != "node:JP 01" || got["com.openai.chatgpt"] != "direct" || len(got) != 2 {
		t.Fatalf("routes after restart = %v", got)
	}

	// Once it connects, it is one row, not two.
	s2.apps.observe([]core.Connection{{Process: "org.telegram.messenger", Host: "api.telegram.org", Chain: []string{"App: org.telegram.messenger", "JP 01"}}}, time.Now())
	n := 0
	for _, a := range s2.Apps().Apps {
		if a.Match == "org.telegram.messenger" {
			n++
			if a.Route != "node:JP 01" || a.LastHost != "api.telegram.org" {
				t.Fatalf("app = %+v", a)
			}
		}
	}
	if n != 1 {
		t.Fatalf("telegram rows = %d", n)
	}

	// Desktop apps still come only from what was seen.
	d, err := New(Config{Home: t.TempDir(), Core: fakeCore{on: &on}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.RouteApp(api.AppRoute{Name: "curl", Via: "direct"}); err != nil {
		t.Fatal(err)
	}
	if apps := d.Apps().Apps; len(apps) != 0 {
		t.Fatalf("desktop apps = %+v", apps)
	}
}
