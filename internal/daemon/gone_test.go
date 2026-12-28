package daemon

import (
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/node"
	"github.com/chenhg5/linker/internal/profile"
)

// dropJP makes the provider of subProfile drop 【A】jp-01, which a rule, a
// via and a network policy name, and reloads.
func dropJP(t *testing.T, s *Service) {
	t.Helper()
	s.mu.Lock()
	err := s.saveSub("air", &subCache{Nodes: []node.Node{{Name: "【A】hk-01", Type: "socks", Server: "10.0.0.1", Port: 1080}}})
	if err == nil {
		err = s.reloadLocked("test", true)
	}
	s.mu.Unlock()
	if err != nil {
		t.Fatalf("reload with the line gone: %v", err)
	}
}

// With a line gone, the profile still checks, starts and is written back
// as it is; what a write brings in that does not exist is still refused.
func TestGoneLineWrites(t *testing.T) {
	s, _ := newSubService(t)
	dropJP(t, s)
	ch, err := s.CheckProfile("")
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	w := strings.Join(ch.Warnings, "\n")
	for _, want := range []string{`rule "DOMAIN-SUFFIX,openai.com,【A】jp-01"`, `via "【A】hk-01"`, `network policy "Office"`} {
		if !strings.Contains(w, want) {
			t.Errorf("check warnings lack %s: %q", want, ch.Warnings)
		}
	}
	if _, err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatalf("start with the line gone: %v", err)
	}

	// profile set: the profile as it is goes back (a fetch-edit-put
	// round trip, here with a new rule that is fine).
	cur := s.GetProfile(true)
	p, err := profile.Parse([]byte(cur.YAML))
	if err != nil {
		t.Fatal(err)
	}
	p.Rules = append([]string{"DOMAIN,ok.example,DIRECT"}, p.Rules...)
	b, _ := p.Marshal()
	if _, err := s.PutProfile(api.Profile{YAML: string(b), Revision: cur.Revision}); err != nil {
		t.Fatalf("profile set with a gone line it already named: %v", err)
	}
	// A name the profile did not have before, in each kind of place, is
	// refused as a typo; so is a new rule naming the gone line.
	for name, edit := range map[string]func(*profile.Profile){
		"rule":          func(p *profile.Profile) { p.Rules = append([]string{"DOMAIN,new.example,Typo"}, p.Rules...) },
		"rule gone":     func(p *profile.Profile) { p.Rules = append([]string{"DOMAIN,new.example,【A】jp-01"}, p.Rules...) },
		"global":        func(p *profile.Profile) { p.Global = "Typo" },
		"group member":  func(p *profile.Profile) { p.Groups[0].Proxies = []string{"Typo"} },
		"via":           func(p *profile.Profile) { p.Via = map[string]string{"【A】hk-01": "Typo"} },
		"network pick":  func(p *profile.Profile) { p.NetworkPolicies[0].Select = map[string]string{"Proxy": "Typo"} },
		"sub-rule rule": func(p *profile.Profile) { p.SubRules = map[string][]string{"t": {"DOMAIN,x.example,Typo"}} },
	} {
		cur := s.GetProfile(true)
		p, _ := profile.Parse([]byte(cur.YAML))
		edit(p)
		b, _ := p.Marshal()
		if _, err := s.PutProfile(api.Profile{YAML: string(b), DryRun: true}); err == nil || !strings.Contains(err.Error(), "Typo") && !strings.Contains(err.Error(), "jp-01") {
			t.Errorf("%s: profile set accepted it: %v", name, err)
		}
		if _, err := s.CheckProfile(string(b)); err == nil {
			t.Errorf("%s: profile check --file accepted it", name)
		}
	}
	// An override that names a line that does not exist is refused too.
	o := profile.Override{Name: "O", Scope: "all", Rules: &profile.OverrideRules{Prepend: []string{"DOMAIN,o.example,Typo"}}}
	if _, err := s.SetOverride(api.OverrideSet{Override: o}); err == nil {
		t.Error("override naming a line that does not exist was accepted")
	}
	// A rule written through the rules API is checked as before.
	if _, err := s.AddRule(api.RuleAdd{Rule: "DOMAIN,r.example,【A】jp-01"}); err == nil {
		t.Error("rule add naming a gone line was accepted")
	}
}

// Pages show the person's choice and that its line is gone.
func TestGoneLinePages(t *testing.T) {
	s, _ := newSubService(t)
	if _, err := s.RouteSite(api.SiteRouteRequest{Domain: "jp.example", Via: "node:【A】jp-01"}); err != nil {
		t.Fatal(err)
	}
	dropJP(t, s)
	sites := s.Sites()
	found := false
	for _, x := range sites.Sites {
		if x.Domain == "jp.example" {
			found = true
			if x.Route != "node:【A】jp-01" || x.Gone == nil || x.Gone.Line != "【A】jp-01" || x.Gone.Using != "Proxy" {
				t.Fatalf("site: %+v", x)
			}
		}
	}
	if !found {
		t.Fatalf("site not listed: %+v", sites.Sites)
	}
	var gone int
	for _, r := range s.Rules().Rules {
		if r.Gone != nil {
			gone++
		}
	}
	if gone != 2 { // openai.com and jp.example
		t.Fatalf("rules with a gone line: %d", gone)
	}
}
