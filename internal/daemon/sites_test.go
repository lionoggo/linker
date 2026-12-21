package daemon

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/ruleset"
)

func siteService(t *testing.T) *Service {
	t.Helper()
	home := t.TempDir()
	prof := "mode: rule\nlisten: 127.0.0.1:27997\nproxies:\n  - {name: us-1, type: socks, server: 10.0.0.1, port: 1080}\ngroups:\n  - {name: Proxy, type: select, proxies: [us-1]}\nrules:\n  - PROCESS-NAME,Slack,DIRECT\n  - IP-CIDR,192.168.0.0/16,DIRECT\n  - GEOSITE,cn,DIRECT\n  - GEOIP,cn,DIRECT\n  - MATCH,Proxy\n"
	if err := os.WriteFile(home+"/profile.yaml", []byte(prof), 0o600); err != nil {
		t.Fatal(err)
	}
	var on bool
	s, err := New(Config{Home: home, Core: fakeCore{on: &on}, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func category(s *Service, id string) api.SiteCategory {
	for _, c := range s.Sites().Categories {
		if c.ID == id {
			return c
		}
	}
	return api.SiteCategory{}
}

func TestSiteCategories(t *testing.T) {
	s := siteService(t)
	if c := category(s, "cn"); c.Route != "direct" {
		t.Fatalf("cn starts direct, got %+v", c)
	}
	if c := category(s, "ai"); c.Route != "off" {
		t.Fatalf("ai starts off, got %+v", c)
	}
	route := func(req api.SiteRouteRequest) {
		t.Helper()
		if _, err := s.RouteSite(req); err != nil {
			t.Fatalf("%+v: %v", req, err)
		}
	}
	route(api.SiteRouteRequest{Category: "ai", Via: "US"})
	route(api.SiteRouteRequest{Category: "ads", Via: "reject"})
	route(api.SiteRouteRequest{Category: "streaming", Via: "proxy"})
	if c := category(s, "ai"); c.Route != "US" || c.Policy != "Auto US" {
		t.Fatalf("ai: %+v", c)
	}
	if c := category(s, "ads"); c.Route != "reject" {
		t.Fatalf("ads: %+v", c)
	}
	if c := category(s, "streaming"); c.Route != "proxy" {
		t.Fatalf("streaming: %+v", c)
	}
	// Existing app/LAN/mainland rules keep their positions; new categories
	// follow creation order before MATCH rather than silently re-ranking them.
	idx := func(prefix string) int {
		return slices.IndexFunc(s.prof.Rules, func(l string) bool { return strings.HasPrefix(l, prefix) })
	}
	order := []int{idx("PROCESS-NAME,Slack"), idx("GEOSITE,cn"), idx("GEOSITE,category-ai-!cn"), idx("GEOSITE,category-ads-all"), idx("GEOSITE,youtube"), idx("MATCH")}
	if !slices.IsSorted(order) || slices.Contains(order, -1) {
		t.Fatalf("rule order %v:\n%s", order, strings.Join(s.prof.Rules, "\n"))
	}
	// Changing a category rewrites its lines in place.
	before := idx("GEOSITE,youtube")
	route(api.SiteRouteRequest{Category: "streaming", Via: "direct"})
	if idx("GEOSITE,youtube,DIRECT") != before {
		t.Fatalf("streaming moved: %v", s.prof.Rules)
	}
	route(api.SiteRouteRequest{Category: "streaming", Via: "off"})
	if c := category(s, "streaming"); c.Route != "off" || idx("GEOSITE,netflix") >= 0 {
		t.Fatalf("streaming off: %+v %v", c, s.prof.Rules)
	}
	route(api.SiteRouteRequest{Category: "telegram", Via: "proxy"})
	if !slices.Contains(s.prof.Rules, "IP-CIDR,91.108.0.0/16,Proxy,no-resolve") {
		t.Fatalf("telegram IPs: %v", s.prof.Rules)
	}
	// A hand-edited line makes the category custom.
	s.prof.Rules = slices.DeleteFunc(s.prof.Rules, func(l string) bool { return strings.HasPrefix(l, "GEOIP,cn") })
	if c := category(s, "cn"); c.Route != "custom" {
		t.Fatalf("cn with a line gone: %+v", c)
	}
	route(api.SiteRouteRequest{Final: true, Via: "direct"})
	if f := s.Sites().Final; f.Route != "direct" || s.prof.Rules[len(s.prof.Rules)-1] != "MATCH,DIRECT" {
		t.Fatalf("final: %+v", f)
	}
	if _, err := s.RouteSite(api.SiteRouteRequest{Final: true, Via: "off"}); err == nil {
		t.Fatal("final off should fail")
	}
	if _, err := s.RouteSite(api.SiteRouteRequest{Category: "nope", Via: "proxy"}); err == nil {
		t.Fatal("unknown category should fail")
	}
}

func TestSiteRoutes(t *testing.T) {
	s := siteService(t)
	for _, in := range []string{"https://www.OpenAI.com/chat?x=1", "*.openai.com", "openai.com"} {
		if _, err := s.RouteSite(api.SiteRouteRequest{Domain: in, Via: "proxy"}); err != nil {
			t.Fatal(err)
		}
	}
	sites := s.Sites().Sites
	if len(sites) != 1 || sites[0].Domain != "openai.com" || sites[0].Route != "proxy" {
		t.Fatalf("sites %+v", sites)
	}
	// New sites append before MATCH without crossing existing conditions.
	if s.prof.Rules[len(s.prof.Rules)-2] != "DOMAIN-SUFFIX,openai.com,Proxy" {
		t.Fatalf("rules %v", s.prof.Rules)
	}
	if _, err := s.RouteSite(api.SiteRouteRequest{Domain: "openai.com", Via: "off"}); err != nil {
		t.Fatal(err)
	}
	if len(s.Sites().Sites) != 0 {
		t.Fatal("site not removed")
	}
	for _, bad := range []string{"localhost", "1.2.3.4", "a b.com", ""} {
		if _, err := NormalizeDomain(bad); err == nil {
			t.Fatalf("%q should be refused", bad)
		}
	}
}

func TestRuleLists(t *testing.T) {
	body := "DOMAIN-SUFFIX,openai.com\nDOMAIN-SUFFIX,anthropic.com\nUSER-AGENT,x\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bad.list" {
			w.Write([]byte("<html>not a list</html>"))
			return
		}
		w.Write([]byte(body))
	}))
	defer srv.Close()
	s := siteService(t)
	ctx := context.Background()
	if _, err := s.AddRuleList(ctx, api.RuleListAdd{URL: srv.URL + "/bad.list"}); err == nil {
		t.Fatal("an HTML page is not a list")
	}
	if _, err := s.AddRuleList(ctx, api.RuleListAdd{URL: srv.URL + "/rules/OpenAI.list", Via: "US"}); err != nil {
		t.Fatal(err)
	}
	lists := s.Sites().Lists
	if len(lists) != 1 || lists[0].Name != "OpenAI" || lists[0].Route != "US" || lists[0].Rules != 2 || lists[0].Skipped != 1 || lists[0].Kind != "surge" {
		t.Fatalf("lists %+v", lists)
	}
	if !slices.Contains(s.prof.Rules, "RULE-SET,OpenAI,Auto US") {
		t.Fatalf("rules %v", s.prof.Rules)
	}
	// The compiled config loads Linker's copy from disk.
	files := s.ruleSetFiles(s.prof)
	f, ok := files["OpenAI"]
	// Binary when the sing-box core is linked in (the darwin acceptance
	// test does that), JSON source otherwise.
	want := "source"
	if ruleset.CompileBinary != nil {
		want = "binary"
	}
	if !ok || f.Format != want {
		t.Fatalf("files %+v", files)
	}
	r, err := s.resolve(s.prof)
	if err != nil {
		t.Fatal(err)
	}
	res, err := compile.SingBox(r, compile.Options{RuleSetFiles: files})
	if err != nil || !strings.Contains(string(res.JSON()), `"path": "`+strings.ReplaceAll(f.Path, `\`, `\\`)+`"`) {
		t.Fatalf("compiled: %v\n%s", err, res.JSON())
	}
	// An update that changes the list rewrites the file.
	body = "DOMAIN-SUFFIX,openai.com\n"
	got, err := s.UpdateRuleLists(ctx, nil)
	if err != nil || len(got) != 1 || !got[0].Changed || got[0].Rules != 1 {
		t.Fatalf("update %+v %v", got, err)
	}
	if _, err := s.RouteSite(api.SiteRouteRequest{List: "OpenAI", Via: "direct"}); err != nil {
		t.Fatal(err)
	}
	if l := s.Sites().Lists[0]; l.Route != "direct" {
		t.Fatalf("list route %+v", l)
	}
	if _, err := s.RemoveRuleLists(api.NamesRequest{Names: []string{"OpenAI"}}); err != nil {
		t.Fatal(err)
	}
	if len(s.prof.RuleSets) != 0 || slices.ContainsFunc(s.prof.Rules, func(l string) bool { return strings.HasPrefix(l, "RULE-SET") }) {
		t.Fatalf("not removed: %v", s.prof.Rules)
	}
	if _, err := os.Stat(f.Path); !os.IsNotExist(err) {
		t.Fatal("file left behind")
	}
}

func TestListPlaceholderBeforeDownload(t *testing.T) {
	p := profile.Default()
	p.RuleSets = []profile.RuleSet{{Name: "Ads", URL: "https://example.com/ads.list", Format: profile.RuleSetList}}
	p.Rules = append([]string{"RULE-SET,Ads,REJECT"}, p.Rules...)
	r, err := p.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := compile.SingBox(r, compile.Options{})
	if err != nil || !strings.Contains(string(res.JSON()), `"type": "inline"`) {
		t.Fatalf("%v\n%s", err, res.JSON())
	}
}
