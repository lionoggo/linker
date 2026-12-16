package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/route"
)

// tempCore is liveCore with open connections, recording which it closed.
type tempCore struct {
	liveCore
	conns  []core.Connection
	closed []string
}

func (c *tempCore) Connections() ([]core.Connection, error) { return c.conns, nil }
func (c *tempCore) CloseConnection(id string) error {
	c.closed = append(c.closed, id)
	return nil
}

const tempProfile = `mode: rule
listen: 127.0.0.1:27992
proxies:
  - {name: hk, type: socks, server: 10.0.0.1, port: 1080}
  - {name: us, type: socks, server: 10.0.0.3, port: 1080}
groups:
  - {name: Proxy, type: select, proxies: [hk, us]}
rules:
  - SRC-IP-CIDR,192.168.1.20/32,DIRECT
  - DOMAIN-SUFFIX,example.org,DIRECT
  - MATCH,Proxy
`

// newTempService is a running service whose clock the test moves.
func newTempService(t *testing.T) (*Service, *tempCore, *time.Time) {
	t.Helper()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(tempProfile), 0o600); err != nil {
		t.Fatal(err)
	}
	c := &tempCore{}
	s, err := New(Config{Home: home, Core: c, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local)
	s.clock = func() time.Time { return now }
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	return s, c, &now
}

func builtRules(t *testing.T, s *Service) []string {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.withOverlay(s.prof).Rules
}

func TestLayOverOrder(t *testing.T) {
	p, err := profile.Parse([]byte(tempProfile))
	if err != nil {
		t.Fatal(err)
	}
	newer := layer{ID: "b", Matches: []string{"DOMAIN-SUFFIX,a.example"}, Via: "us"}
	older := layer{ID: "a", Matches: []string{"PROCESS-NAME,Mail", "AND,((DOMAIN,x.example),(NETWORK,udp)),no-resolve"}, Via: "DIRECT",
		Groups: []profile.Group{{Name: "Proxy", Type: profile.GroupSelect, Proxies: []string{"us"}}, {Name: "Extra", Type: profile.GroupSelect, Proxies: []string{"hk"}}}}
	out, owners, at := layOver(p, []layer{newer, older}, map[string]string{"b": "Proxy"})
	want := []string{
		"SRC-IP-CIDR,192.168.1.20/32,DIRECT", // device rules still first
		"DOMAIN-SUFFIX,a.example,⏱ b",        // newest layer, through its own group
		"PROCESS-NAME,Mail,DIRECT",
		"AND,((DOMAIN,x.example),(NETWORK,udp)),DIRECT,no-resolve",
		"DOMAIN-SUFFIX,example.org,DIRECT", // then the person's rules
		"MATCH,Proxy",
	}
	if !slices.Equal(out.Rules, want) || at != 1 || !slices.Equal(owners, []string{"b", "a", "a"}) {
		t.Fatalf("rules %q owners %v at %d", out.Rules, owners, at)
	}
	// The profile's own Proxy group wins over a layer's; new ones are added.
	if g := out.Groups; len(g) != 3 || g[0].Name != "Proxy" || len(g[0].Proxies) != 2 || g[1].Name != "⏱ b" || !slices.Equal(g[1].Proxies, []string{"us", "Proxy"}) || g[2].Name != "Extra" {
		t.Fatalf("groups %+v", g)
	}
	if !slices.Equal(p.Rules, []string{"SRC-IP-CIDR,192.168.1.20/32,DIRECT", "DOMAIN-SUFFIX,example.org,DIRECT", "MATCH,Proxy"}) {
		t.Fatal("layOver changed the profile")
	}
	v := layerView{owners: owners, at: at}
	for i, want := range []struct {
		id  string
		idx int
	}{{"", 0}, {"b", -1}, {"a", -1}, {"a", -1}, {"", 1}, {"", 2}} {
		if id, idx := v.layerOf(i, profile.OverrideOwner{}); id != want.id || idx != want.idx {
			t.Fatalf("layerOf(%d) = %q %d", i, id, idx)
		}
	}
}

func TestTempSiteRouteLiveSwitch(t *testing.T) {
	s, c, now := newTempService(t)
	before, _ := s.prof.Marshal()
	starts := c.starts
	ch, err := s.RouteSite(api.SiteRouteRequest{Domain: "chatgpt.com", Via: "node:us", Temporary: api.Temporary{For: "2h"}})
	if err != nil {
		t.Fatal(err)
	}
	tr := ch.TemporaryRule
	if tr == nil || !tr.SwitchesLive || tr.Fallback != "Proxy" || !tr.Expires.Equal(now.Add(2*time.Hour)) || ch.SummaryArgs[api.SumArgUntil] == "" ||
		!strings.HasPrefix(ch.Summary, "chatgpt.com goes through us until ") || ch.SummaryCode != api.SumSiteDomain {
		t.Fatalf("change %+v / %+v", ch, tr)
	}
	if after, _ := s.prof.Marshal(); string(after) != string(before) {
		t.Fatal("a temporary route changed the profile")
	}
	if c.starts != starts+1 {
		t.Fatal("making it did not reload the core")
	}
	// It goes after the device rule, before the person's rules.
	if r := builtRules(t, s); r[1] != "DOMAIN-SUFFIX,chatgpt.com,⏱ "+tr.ID {
		t.Fatalf("built rules %q", r)
	}
	ex, err := s.Explain(t.Context(), api.ExplainRequest{Request: route.Request{Host: "api.chatgpt.com"}})
	if err != nil || ex.Layer != tr.ID || ex.RuleIndex != nil {
		t.Fatalf("explain %+v %v", ex, err)
	}
	ex, _ = s.Explain(t.Context(), api.ExplainRequest{Request: route.Request{Host: "example.org"}})
	if ex.RuleIndex == nil || *ex.RuleIndex != 1 || ex.Layer != "" {
		t.Fatalf("explain of a person's rule %+v", ex)
	}

	// It ends: the group switches to Proxy, only its connections close,
	// no reload.
	group := "⏱ " + tr.ID
	c.conns = []core.Connection{{ID: "1", Chain: []string{group, "us"}}, {ID: "2", Chain: []string{"Proxy", "hk"}}}
	starts = c.starts
	*now = now.Add(2*time.Hour + time.Second)
	s.expireTemp()
	if c.sel[group] != "Proxy" || !slices.Equal(c.closed, []string{"1"}) || c.starts != starts {
		t.Fatalf("select %v closed %v starts %d->%d", c.sel, c.closed, starts, c.starts)
	}
	if len(s.TempRules().Rules) != 0 {
		t.Fatal("still listed after it ended")
	}
	var ended bool
	for _, e := range s.Events(0).Events {
		ended = ended || (e.Code == api.EvTempExpired && e.Args["subject"] == "chatgpt.com")
	}
	if !ended {
		t.Fatal("no temp.expired event")
	}
	// The next build leaves it out.
	if slices.ContainsFunc(builtRules(t, s), func(r string) bool { return strings.Contains(r, "chatgpt.com") }) {
		t.Fatal("ended layer still built")
	}
}

func TestTempAppRouteReloadsAndBatches(t *testing.T) {
	s, c, now := newTempService(t)
	if _, err := s.RouteApp(api.AppRoute{Name: "Telegram", Via: "node:us", Temporary: api.Temporary{For: "30m"}}); err != nil {
		t.Fatal(err)
	}
	// A second one ending 20 s later goes with it.
	if _, err := s.AddRule(api.RuleAdd{Rule: "IP-CIDR,10.9.0.0/16,DIRECT", Temporary: api.Temporary{For: "30m"}}); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.st.Layers[1].Expires = s.st.Layers[1].Expires.Add(20 * time.Second)
	s.mu.Unlock()
	if r := builtRules(t, s); r[1] != "IP-CIDR,10.9.0.0/16,DIRECT" || r[2] != "PROCESS-NAME,Telegram,us" {
		t.Fatalf("built %q", r)
	}
	starts := c.starts
	*now = now.Add(30 * time.Minute)
	s.expireTemp()
	if c.starts != starts+1 {
		t.Fatalf("starts %d -> %d: want one reload", starts, c.starts)
	}
	if len(s.TempRules().Rules) != 0 || slices.ContainsFunc(builtRules(t, s), func(r string) bool { return strings.Contains(r, "Telegram") || strings.Contains(r, "10.9.0.0") }) {
		t.Fatal("not both ended")
	}
}

func TestTempFallbackFollowsLaterEdits(t *testing.T) {
	s, c, now := newTempService(t)
	ch, err := s.RouteSite(api.SiteRouteRequest{Domain: "news.example", Via: "node:us", Temporary: api.Temporary{For: "1h"}})
	if err != nil || ch.TemporaryRule.Fallback != "Proxy" {
		t.Fatalf("%+v %v", ch.TemporaryRule, err)
	}
	// The person adds their own rule for the site meanwhile.
	if _, err := s.AddRule(api.RuleAdd{Rule: "DOMAIN-SUFFIX,news.example,DIRECT", Position: -1}); err != nil {
		t.Fatal(err)
	}
	if got := s.TempRules().Rules[0].Fallback; got != "DIRECT" {
		t.Fatalf("fallback after the edit %q", got)
	}
	*now = now.Add(time.Hour)
	s.expireTemp()
	if c.sel["⏱ "+ch.TemporaryRule.ID] != "DIRECT" {
		t.Fatalf("ended to %v, want the new rule's DIRECT", c.sel)
	}
}

func TestTempWithNetworkPolicy(t *testing.T) {
	s, c, _ := newPolicyService(t)
	if _, err := s.RouteSite(api.SiteRouteRequest{Domain: "chatgpt.com", Via: "node:hk", Temporary: api.Temporary{For: "1h"}}); err != nil {
		t.Fatal(err)
	}
	// The office network's policy picks jp for Proxy (live); the temporary
	// rule still sends chatgpt.com to hk. Neither undoes the other.
	s.setNetwork(officeNet)
	if st := s.Status(); st.NetworkPolicy != "Office" || c.sel["Proxy"] != "jp" {
		t.Fatalf("network policy: %q, Proxy=%q", st.NetworkPolicy, c.sel["Proxy"])
	}
	if r := builtRules(t, s); !strings.HasPrefix(r[0], "DOMAIN-SUFFIX,chatgpt.com,") {
		t.Fatalf("temporary rule lost: %q", r)
	}
	ex, err := s.Explain(t.Context(), api.ExplainRequest{Request: route.Request{Host: "chatgpt.com"}})
	if err != nil || ex.Layer == "" || ex.Node != "hk" {
		t.Fatalf("chatgpt.com: %+v %v", ex, err)
	}
	ex, _ = s.Explain(t.Context(), api.ExplainRequest{Request: route.Request{Host: "other.example"}})
	if ex.Node != "jp" {
		t.Fatalf("other sites should follow the policy's jp: %+v", ex)
	}
	// Home switches to direct mode: rules (temporary ones too) are set
	// aside, as the person's are.
	s.setNetwork(homeNet)
	ex, _ = s.Explain(t.Context(), api.ExplainRequest{Request: route.Request{Host: "chatgpt.com"}})
	if ex.Mode != "direct" {
		t.Fatalf("home: %+v", ex)
	}
}

func TestTempRestartExtendRemoveAndErrors(t *testing.T) {
	s, c, now := newTempService(t)
	keep, err := s.RouteSite(api.SiteRouteRequest{Domain: "keep.example", Via: "DIRECT", Temporary: api.Temporary{For: "3h"}})
	if err != nil {
		t.Fatal(err)
	}
	gone, err := s.RouteSite(api.SiteRouteRequest{Domain: "gone.example", Via: "DIRECT", Temporary: api.Temporary{For: "1h"}})
	if err != nil {
		t.Fatal(err)
	}
	// The same site again replaces it.
	if _, err := s.RouteSite(api.SiteRouteRequest{Domain: "keep.example", Via: "node:hk", Temporary: api.Temporary{For: "3h"}}); err != nil {
		t.Fatal(err)
	}
	if n := len(s.TempRules().Rules); n != 2 {
		t.Fatalf("%d temporary rules", n)
	}
	_ = keep
	// Restart two hours later: the one that ran out meanwhile is gone.
	later := now.Add(2 * time.Hour)
	s2, err := New(Config{Home: s.home, Core: &tempCore{}, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	s2.clock = func() time.Time { return later }
	rs := s2.TempRules().Rules
	if len(rs) != 1 || rs[0].Subject != "site:keep.example" || rs[0].Via != "hk" {
		t.Fatalf("after restart %+v", rs)
	}
	// Extend, dry run first.
	if ch, err := s2.ExtendTemp(api.TempChange{ID: rs[0].ID, DryRun: true, Temporary: api.Temporary{For: "4h"}}); err != nil || ch.Applied {
		t.Fatalf("dry extend %+v %v", ch, err)
	}
	ch, err := s2.ExtendTemp(api.TempChange{ID: rs[0].ID, Temporary: api.Temporary{For: "4h"}})
	if err != nil || ch.SummaryCode != api.SumTempExtended || !s2.TempRules().Rules[0].Expires.Equal(later.Add(4*time.Hour)) {
		t.Fatalf("extend %+v %v", ch, err)
	}
	if _, err := s2.RemoveTemp(api.TempChange{ID: rs[0].ID}); err != nil || len(s2.TempRules().Rules) != 0 {
		t.Fatalf("remove: %v", err)
	}
	if _, err := s2.RemoveTemp(api.TempChange{ID: gone.TemporaryRule.ID}); err == nil {
		t.Fatal("removed one that already ran out")
	}
	// What cannot be temporary, and bounds.
	for _, bad := range []error{
		func() error {
			_, e := s.RouteSite(api.SiteRouteRequest{Final: true, Via: "DIRECT", Temporary: api.Temporary{For: "1h"}})
			return e
		}(),
		func() error {
			_, e := s.RouteSite(api.SiteRouteRequest{Domain: "a.example", Via: "off", Temporary: api.Temporary{For: "1h"}})
			return e
		}(),
		func() error {
			_, e := s.AddRule(api.RuleAdd{Rule: "MATCH,DIRECT", Temporary: api.Temporary{For: "1h"}})
			return e
		}(),
		func() error {
			_, e := s.RouteSite(api.SiteRouteRequest{Domain: "a.example", Via: "DIRECT", Temporary: api.Temporary{For: "30s"}})
			return e
		}(),
		func() error {
			_, e := s.RouteSite(api.SiteRouteRequest{Domain: "a.example", Via: "DIRECT", Temporary: api.Temporary{For: "8d"}})
			return e
		}(),
		func() error {
			_, e := s.RouteSite(api.SiteRouteRequest{Domain: "a.example", Via: "DIRECT", Temporary: api.Temporary{For: "1h", Until: "x"}})
			return e
		}(),
	} {
		var e *api.Error
		if !errors.As(bad, &e) || e.Code != api.CodeBadRequest {
			t.Fatalf("want bad_request, got %v", bad)
		}
	}
	// Until: tonight 23:59 local.
	tonight := time.Date(now.Year(), now.Month(), now.Day(), 23, 59, 0, 0, time.Local)
	ch, err = s.RouteSite(api.SiteRouteRequest{Domain: "late.example", Via: "DIRECT", Temporary: api.Temporary{Until: tonight.Format(time.RFC3339)}})
	if err != nil || !ch.TemporaryRule.Expires.Equal(tonight) {
		t.Fatalf("until: %+v %v", ch.TemporaryRule, err)
	}
	_ = c
}

func TestTempLayerLeftOutWhenItStopsWorking(t *testing.T) {
	s, _, _ := newTempService(t)
	ch, err := s.RouteSite(api.SiteRouteRequest{Domain: "x.example", Via: "node:us", Temporary: api.Temporary{For: "1h"}})
	if err != nil {
		t.Fatal(err)
	}
	// The node it uses goes away: the rest still builds; noted once.
	if _, err := s.SetGroup(api.GroupSet{Group: profile.Group{Name: "Proxy", Type: profile.GroupSelect, Proxies: []string{"hk"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RemoveNodes(api.NamesRequest{Names: []string{"us"}}); err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(builtRules(t, s), func(r string) bool { return strings.Contains(r, "x.example") }) {
		t.Fatal("broken layer built")
	}
	n := 0
	for _, e := range s.Events(0).Events {
		if strings.Contains(e.Text, "left out") && strings.Contains(e.Text, "x.example") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("noted %d times", n)
	}
	_ = ch
}

func TestNetworkAuditKeepsEndedLayers(t *testing.T) {
	s, _, now := newTempService(t)
	if _, err := s.AddRule(api.RuleAdd{Rule: "IP-CIDR,10.9.0.0/16,DIRECT", Temporary: api.Temporary{For: "30m"}}); err != nil {
		t.Fatal(err)
	}
	// It ran out, and expireTemp has not run yet: an audit's build must
	// leave it for expireTemp, which also reloads the core.
	*now = now.Add(time.Hour)
	s.tailnetInboundProtection(nil)
	s.mu.Lock()
	n := len(s.st.Layers)
	s.mu.Unlock()
	if n != 1 {
		t.Fatalf("the audit pruned the ended layer: %d left", n)
	}
}
