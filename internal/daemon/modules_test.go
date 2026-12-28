package daemon

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/route"
)

// A made-up Surge module: rules (one with a policy Linker does not have),
// hosts, a per-domain DNS server, and sections Linker never takes.
const sampleSgmodule = `#!name=Block Ads
#!desc=Blocks ad hosts
[General]
dns-server = 1.1.1.1
[Rule]
DOMAIN-SUFFIX,ads.example,REJECT
DOMAIN-SUFFIX,example.org,REJECT-TINYGIF
DOMAIN-SUFFIX,tracker.example,PROXY
USER-AGENT,Foo*,REJECT
[Host]
local.example = 10.1.2.3
*.corp.example = server:10.0.0.53
[MITM]
hostname = %APPEND% *.example
[Script]
x = type=http-request,pattern=^https://a.example,script-path=https://s.example/x.js
[URL Rewrite]
^https://a.example - reject
`

func explainHost(t *testing.T, s *Service, host string) *route.Explanation {
	t.Helper()
	ex, err := s.Explain(t.Context(), api.ExplainRequest{Request: route.Request{Host: host}})
	if err != nil {
		t.Fatal(err)
	}
	return ex
}

func addModule(t *testing.T, s *Service, src api.ModuleSource) api.ModulePreview {
	t.Helper()
	pv, err := s.PreviewModule(t.Context(), src)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApplyModule(api.ModuleApply{PreviewID: pv.PreviewID}); err != nil {
		t.Fatal(err)
	}
	return pv
}

func TestModuleImportAndToggle(t *testing.T) {
	s, c, _ := newTempService(t)
	before, _ := s.prof.Marshal()
	pv, err := s.PreviewModule(t.Context(), api.ModuleSource{Text: sampleSgmodule})
	if err != nil {
		t.Fatal(err)
	}
	if pv.Kind != "add" || pv.Name != "Block Ads" || pv.Rules != 3 || pv.Hosts != 1 || pv.DNSPolicy != 1 || pv.PreviewID == "" ||
		!slices.Equal(pv.Sites, []string{"ads.example", "example.org", "tracker.example"}) ||
		!slices.Equal(pv.Overrides, []string{"example.org"}) {
		t.Fatalf("preview %+v", pv)
	}
	// Every skipped part is listed with a reason.
	sections := map[string]bool{}
	for _, sk := range pv.Skipped {
		if sk.Reason == "" {
			t.Fatalf("skip without a reason: %+v", sk)
		}
		sections[sk.Section] = true
	}
	for _, want := range []string{"General", "Rule", "MITM", "Script", "URL Rewrite"} {
		if !sections[want] {
			t.Fatalf("%s not listed as skipped: %+v", want, pv.Skipped)
		}
	}
	// A preview changes nothing.
	if len(s.Modules(false).Modules) != 0 || slices.Contains(builtRules(t, s), "DOMAIN-SUFFIX,ads.example,REJECT") {
		t.Fatal("preview added the module")
	}
	starts := c.starts
	ch, err := s.ApplyModule(api.ModuleApply{PreviewID: pv.PreviewID})
	if err != nil || ch.SummaryCode != api.SumModuleAdded || !ch.Applied || !ch.Reloaded || c.starts != starts+1 {
		t.Fatalf("apply %+v %v", ch, err)
	}
	if after, _ := s.prof.Marshal(); string(after) != string(before) {
		t.Fatal("a module changed the profile")
	}
	// Module rules come after the device rules and before the person's;
	// PROXY (not in the profile) goes to the home page choice.
	want := []string{"SRC-IP-CIDR,192.168.1.20/32,DIRECT", "DOMAIN-SUFFIX,ads.example,REJECT", "DOMAIN-SUFFIX,example.org,REJECT",
		"DOMAIN-SUFFIX,tracker.example,Proxy", "DOMAIN-SUFFIX,example.org,DIRECT", "MATCH,Proxy"}
	if r := builtRules(t, s); !slices.Equal(r, want) {
		t.Fatalf("built rules %q", r)
	}
	s.mu.Lock()
	built := s.withOverlay(s.prof)
	s.mu.Unlock()
	if v := built.DNS.Hosts["local.example"]; len(v) != 1 || v[0] != "10.1.2.3" || len(built.DNS.Policy) != 1 || built.DNS.Policy[0].Server != "10.0.0.53" {
		t.Fatalf("dns %+v", built.DNS)
	}
	if ex := explainHost(t, s, "www.example.org"); ex.Layer != "module:Block Ads" || ex.RuleIndex != nil || ex.Policy != "REJECT" {
		t.Fatalf("explain %+v", ex)
	}
	if ex := explainHost(t, s, "x.tracker.example"); ex.Layer != "module:Block Ads" || ex.Policy != "Proxy" {
		t.Fatalf("explain %+v", ex)
	}
	// The Sites page says the module decides example.org now.
	if sites := s.Sites().Sites; len(sites) != 1 || sites[0].OverriddenBy != "Block Ads" {
		t.Fatalf("sites %+v", sites)
	}
	list := s.Modules(false).Modules
	if len(list) != 1 || !list[0].Enabled || list[0].Source != "text" || list[0].Via != "proxy" || len(list[0].Rules) != 3 || list[0].Rules[2] != "DOMAIN-SUFFIX,tracker.example,Proxy" {
		t.Fatalf("list %+v", list)
	}
	if _, err := s.PreviewModule(t.Context(), api.ModuleSource{Text: sampleSgmodule}); err == nil {
		t.Fatal("a second module of the same name was accepted")
	}

	// Off: the person's rules decide again.
	if _, err := s.SetModuleEnabled(api.ModuleRef{Name: "Block Ads", DryRun: true}, false); err != nil {
		t.Fatal(err)
	}
	if ex := explainHost(t, s, "example.org"); ex.Layer != "module:Block Ads" {
		t.Fatal("a dry run turned the module off")
	}
	if ch, err := s.SetModuleEnabled(api.ModuleRef{Name: "Block Ads"}, false); err != nil || ch.SummaryCode != api.SumModuleDisabled {
		t.Fatalf("disable %+v %v", ch, err)
	}
	if ex := explainHost(t, s, "example.org"); ex.Layer != "" || ex.RuleIndex == nil || *ex.RuleIndex != 1 {
		t.Fatalf("explain after disable %+v", ex)
	}
	if sites := s.Sites().Sites; sites[0].OverriddenBy != "" {
		t.Fatalf("a disabled module still decides: %+v", sites)
	}
	// Off, its rules are still shown as they would be used.
	if l := s.Modules(false).Modules[0]; l.Enabled || len(l.Rules) != 3 || l.Rules[2] != "DOMAIN-SUFFIX,tracker.example,Proxy" {
		t.Fatalf("list of a disabled module %+v", l)
	}
	if _, err := s.SetModuleEnabled(api.ModuleRef{Name: "Block Ads"}, true); err != nil {
		t.Fatal(err)
	}
	if ex := explainHost(t, s, "example.org"); ex.Layer != "module:Block Ads" {
		t.Fatal("enable did not bring it back")
	}

	// Unknown policies can go somewhere else.
	if _, err := s.SetModule(api.ModuleSet{Name: "Block Ads", Via: "direct"}); err != nil {
		t.Fatal(err)
	}
	if ex := explainHost(t, s, "tracker.example"); ex.Policy != "DIRECT" {
		t.Fatalf("via direct: %+v", ex)
	}

	// It survives a restart: state and file.
	s2, err := New(Config{Home: s.home, Core: &tempCore{}, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	if ex := explainHost(t, s2, "ads.example"); ex.Layer != "module:Block Ads" {
		t.Fatalf("after restart %+v", ex)
	}

	if ch, err := s.RemoveModule(api.ModuleRef{Name: "Block Ads"}); err != nil || ch.SummaryCode != api.SumModuleRemoved {
		t.Fatalf("remove %+v %v", ch, err)
	}
	if r := builtRules(t, s); !slices.Equal(r, []string{"SRC-IP-CIDR,192.168.1.20/32,DIRECT", "DOMAIN-SUFFIX,example.org,DIRECT", "MATCH,Proxy"}) {
		t.Fatalf("rules after remove %q", r)
	}
}

func TestModuleOrderAndLeftOut(t *testing.T) {
	s, _, _ := newTempService(t)
	addModule(t, s, api.ModuleSource{Text: "name: First\nrules:\n  - DOMAIN-SUFFIX,both.example,DIRECT\n  - RULE-SET,Missing,REJECT\n"})
	addModule(t, s, api.ModuleSource{Text: "name: Second\nrules:\n  - DOMAIN-SUFFIX,both.example,REJECT\n"})
	if ex := explainHost(t, s, "both.example"); ex.Layer != "module:First" {
		t.Fatalf("first module should win: %+v", ex)
	}
	pos := 0
	if _, err := s.SetModule(api.ModuleSet{Name: "Second", Position: &pos}); err != nil {
		t.Fatal(err)
	}
	if ex := explainHost(t, s, "both.example"); ex.Layer != "module:Second" {
		t.Fatalf("moved module should win: %+v", ex)
	}
	list := s.Modules(false).Modules
	if list[0].Name != "Second" || !slices.Equal(list[1].LeftOut, []string{"RULE-SET,Missing,REJECT"}) {
		t.Fatalf("list %+v", list)
	}
	// A temporary rule still comes first.
	if _, err := s.RouteSite(api.SiteRouteRequest{Domain: "both.example", Via: "node:us", Temporary: api.Temporary{For: "1h"}}); err != nil {
		t.Fatal(err)
	}
	if ex := explainHost(t, s, "both.example"); strings.HasPrefix(ex.Layer, "module:") || ex.Policy != "us" {
		t.Fatalf("temporary rule should win: %+v", ex)
	}
}

// moduleServer serves a module over TLS; body can change between reads.
type moduleServer struct {
	mu   sync.Mutex
	body string
}

func (m *moduleServer) set(b string) {
	m.mu.Lock()
	m.body = b
	m.mu.Unlock()
}

func TestModuleRemoteUpdate(t *testing.T) {
	ms := &moduleServer{body: "#!name=Remote\n[Rule]\nDOMAIN-SUFFIX,one.example,REJECT\nDOMAIN-SUFFIX,two.example,DIRECT\n[Host]\nh.example = 10.0.0.1\n"}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/big":
			w.Write([]byte("#!name=Big\n[Rule]\n" + strings.Repeat("DOMAIN,a.example,REJECT\n", 50000)))
		case "/plain":
			http.Redirect(w, r, "http://"+r.Host+"/m", http.StatusFound)
		default:
			ms.mu.Lock()
			defer ms.mu.Unlock()
			w.Write([]byte(ms.body))
		}
	}))
	defer srv.Close()
	s, _, _ := newTempService(t)
	s.http = srv.Client()
	const token = "s3cr3t-token-value"
	addr := srv.URL + "/m?token=" + token

	pv := addModule(t, s, api.ModuleSource{URL: addr})
	if pv.Name != "Remote" || pv.Rules != 2 {
		t.Fatalf("preview %+v", pv)
	}
	list := s.Modules(false).Modules
	if len(list) != 1 || !list[0].Remote || strings.Contains(list[0].Source, token) || list[0].Interval != "24h0m0s" {
		t.Fatalf("list %+v", list)
	}
	if s.Modules(true).Modules[0].Source != addr {
		t.Fatal("secrets=true should show the address")
	}
	// Nothing new.
	same, err := s.CheckModule(t.Context(), api.ModuleRef{Name: "Remote"})
	if err != nil || !same.Unchanged || same.PreviewID != "" {
		t.Fatalf("check %+v %v", same, err)
	}

	// A new version waits; the old one stays in use.
	ms.set("#!name=Remote renamed\n[Rule]\nDOMAIN-SUFFIX,one.example,REJECT\nDOMAIN-SUFFIX,three.example,REJECT\n[Host]\nh.example = 10.0.0.2\n[Script]\nx = type=cron\n")
	up, err := s.CheckModule(t.Context(), api.ModuleRef{Name: "Remote"})
	if err != nil {
		t.Fatal(err)
	}
	if up.Kind != "update" || up.Unchanged || !strings.HasPrefix(up.PreviewID, "u-") ||
		!slices.Equal(up.RulesAdded, []string{"DOMAIN-SUFFIX,three.example,REJECT"}) ||
		!slices.Equal(up.RulesRemoved, []string{"DOMAIN-SUFFIX,two.example,DIRECT"}) ||
		!slices.Equal(up.HostsChanged, []string{"h.example"}) || len(up.Skipped) != 1 || up.Skipped[0].Section != "Script" {
		t.Fatalf("update preview %+v", up)
	}
	if ex := explainHost(t, s, "two.example"); ex.Layer != "module:Remote" {
		t.Fatal("the update was used before it was applied")
	}
	if l := s.Modules(false).Modules[0]; l.Update == nil || l.Update.PreviewID != up.PreviewID {
		t.Fatalf("list does not show the waiting update: %+v", l.Update)
	}
	// One notice per version, however often it is checked.
	if _, err := s.CheckModule(t.Context(), api.ModuleRef{Name: "Remote"}); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range s.Events(0).Events {
		if e.Code == api.EvModuleUpdate {
			n++
			if e.Args["name"] != "Remote" {
				t.Fatalf("event %+v", e)
			}
		}
	}
	if n != 1 {
		t.Fatalf("%d update events", n)
	}
	if note := s.Notifications(0).Recent; len(note) == 0 || note[len(note)-1].Category != api.NoteModules {
		t.Fatalf("notifications %+v", note)
	}

	ch, err := s.ApplyModule(api.ModuleApply{PreviewID: up.PreviewID})
	if err != nil || ch.SummaryCode != api.SumModuleUpdated {
		t.Fatalf("apply update %+v %v", ch, err)
	}
	if ex := explainHost(t, s, "two.example"); ex.Layer != "" {
		t.Fatal("a removed rule is still used")
	}
	if ex := explainHost(t, s, "three.example"); ex.Layer != "module:Remote" {
		t.Fatal("an added rule is not used")
	}
	l := s.Modules(false).Modules[0]
	if l.Name != "Remote" || l.Update != nil || len(l.Skipped) != 1 {
		t.Fatalf("after update %+v", l)
	}
	if _, err := s.ApplyModule(api.ModuleApply{PreviewID: up.PreviewID}); err == nil {
		t.Fatal("an update applied twice")
	}

	// Failures say why, never with the token.
	for _, bad := range []string{
		strings.Replace(addr, "https://", "http://", 1), // not https
		srv.URL + "/plain?token=" + token,               // redirected to http
		srv.URL + "/big?token=" + token,                 // over 1 MB
	} {
		_, err := s.PreviewModule(t.Context(), api.ModuleSource{URL: bad})
		if err == nil {
			t.Fatalf("%s accepted", bad)
		}
		if strings.Contains(err.Error(), token) {
			t.Fatalf("error carries the token: %v", err)
		}
		if e, ok := err.(*api.Error); !ok || (e.ReasonCode != api.ReasonModuleFetch && e.ReasonCode != api.ReasonModuleInvalid) {
			t.Fatalf("error without a reason: %#v", err)
		}
	}
	ms.set("not a module")
	if _, err := s.CheckModule(t.Context(), api.ModuleRef{Name: "Remote"}); err == nil {
		t.Fatal("a broken update was accepted")
	}
	if l := s.Modules(false).Modules[0]; l.LastError == "" || strings.Contains(l.LastError, token) {
		t.Fatalf("last error %q", l.LastError)
	}
	for _, e := range s.Events(0).Events {
		if strings.Contains(e.Text, token) {
			t.Fatalf("event carries the token: %q", e.Text)
		}
	}
}

func TestModuleRuleCap(t *testing.T) {
	s, _, _ := newTempService(t)
	_, err := s.PreviewModule(t.Context(), api.ModuleSource{Text: "#!name=Big\n[Rule]\n" + strings.Repeat("DOMAIN,a.example,REJECT\n", 5001)})
	if err == nil || !strings.Contains(err.Error(), "at most 5000") {
		t.Fatalf("cap: %v", err)
	}
}

// TestCoverIndexMatchesModuleCovers: the index Sites uses gives the same
// first list as trying moduleCovers on each rule in order.
func TestCoverIndexMatchesModuleCovers(t *testing.T) {
	lists := [][]string{
		{"DOMAIN-SUFFIX,Example.org,REJECT", "DOMAIN,exact.test,DIRECT", "GEOSITE,cn,DIRECT"},
		{"DOMAIN-KEYWORD,track,REJECT", "DOMAIN-SUFFIX,org,REJECT", "RULE-SET,ads,REJECT"},
		{"DOMAIN,www.example.org,DIRECT", "DOMAIN-SUFFIX,b.c.d,REJECT", "IP-CIDR,10.0.0.0/8,DIRECT"},
	}
	var idx coverIndex
	parsed := make([][]profile.Rule, len(lists))
	for i, l := range lists {
		for _, line := range l {
			r, err := profile.ParseRule(line)
			if err != nil {
				t.Fatal(err)
			}
			parsed[i] = append(parsed[i], r)
			idx.add(i, r)
		}
	}
	slow := func(typ, value string) int {
		for i, rs := range parsed {
			if slices.ContainsFunc(rs, func(r profile.Rule) bool { return moduleCovers(r, typ, value) }) {
				return i
			}
		}
		return -1
	}
	cases := [][2]string{
		{"DOMAIN-SUFFIX", "example.org"}, {"DOMAIN-SUFFIX", "WWW.Example.ORG"}, {"DOMAIN", "www.example.org"},
		{"DOMAIN", "exact.test"}, {"DOMAIN-SUFFIX", "exact.test"}, {"DOMAIN", "a.exact.test"},
		{"DOMAIN-SUFFIX", "tracker.net"}, {"DOMAIN", "x.org"}, {"DOMAIN-SUFFIX", "a.b.c.d"}, {"DOMAIN-SUFFIX", "c.d"},
		{"DOMAIN-SUFFIX", "notexample.org"}, {"DOMAIN-SUFFIX", "example.com"}, {"GEOSITE", "CN"}, {"GEOSITE", "us"},
		{"RULE-SET", "ads"}, {"RULE-SET", "other"}, {"IP-CIDR", "10.0.0.0/8"}, {"DOMAIN-KEYWORD", "track"}, {"DOMAIN", ""},
	}
	for _, c := range cases {
		if got, want := idx.find(c[0], c[1]), slow(c[0], c[1]); got != want {
			t.Errorf("%s,%s: index says %d, rule by rule %d", c[0], c[1], got, want)
		}
	}
}

// TestSitesLargeModule: Sites with a large module enabled and thousands of
// site rules parses the module once and does not lay the layers over the
// profile again on every call (#206).
func TestSitesLargeModule(t *testing.T) {
	home := t.TempDir()
	var b strings.Builder
	b.WriteString("mode: rule\nlisten: 127.0.0.1:27997\nproxies:\n  - {name: us-1, type: socks, server: 10.0.0.1, port: 1080}\ngroups:\n  - {name: Proxy, type: select, proxies: [us-1]}\nrules:\n")
	const n = 4000
	for i := range n {
		fmt.Fprintf(&b, "  - DOMAIN-SUFFIX,site%d.example,Proxy\n", i)
	}
	b.WriteString("  - MATCH,Proxy\n")
	if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := New(Config{Home: home, Core: &tempCore{}, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	var mod strings.Builder
	mod.WriteString("#!name=Big\n[Rule]\n")
	for i := range 2000 {
		fmt.Fprintf(&mod, "DOMAIN-SUFFIX,ad%d.test,REJECT\n", i)
	}
	mod.WriteString("DOMAIN-SUFFIX,site7.example,REJECT\n")
	addModule(t, s, api.ModuleSource{Text: mod.String()})
	s.Sites() // the first call may lay the layers over the profile
	start := time.Now()
	sites := s.Sites().Sites
	took := time.Since(start)
	t.Logf("Sites with %d rules and a 2,001-line module: %v", n, took)
	if len(sites) != n {
		t.Fatalf("%d sites", len(sites))
	}
	for _, x := range sites {
		if want := map[bool]string{true: "Big"}[x.Domain == "site7.example"]; x.OverriddenBy != want {
			t.Fatalf("%s overridden by %q, want %q", x.Domain, x.OverriddenBy, want)
		}
	}
	if took > 2*time.Second {
		t.Fatalf("Sites took %v", took)
	}
	// Turning the module off is seen at once.
	if _, err := s.SetModuleEnabled(api.ModuleRef{Name: "Big"}, false); err != nil {
		t.Fatal(err)
	}
	for _, x := range s.Sites().Sites {
		if x.OverriddenBy != "" {
			t.Fatalf("%s still overridden by %q", x.Domain, x.OverriddenBy)
		}
	}
}
