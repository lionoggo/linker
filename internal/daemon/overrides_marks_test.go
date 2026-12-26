package daemon

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
)

// namingCore is tempCore that names each route rule of a checked config
// by its JSON, as a real core names rules by their conditions.
type namingCore struct {
	tempCore
	names []string
}

func (c *namingCore) CheckRules(cfg []byte) ([]string, error) {
	var v struct {
		Route struct {
			Rules []json.RawMessage `json:"rules"`
		} `json:"route"`
	}
	if err := json.Unmarshal(cfg, &v); err != nil {
		return nil, err
	}
	var names []string
	for _, r := range v.Route.Rules {
		names = append(names, string(r))
	}
	c.names = names
	return names, nil
}

// named is the name of the checked config's route rule that contains sub.
func (c *namingCore) named(t *testing.T, sub string) string {
	t.Helper()
	for _, n := range c.names {
		if strings.Contains(n, sub) && strings.Contains(n, `"outbound"`) && !strings.Contains(n, `"logical"`) {
			return n
		}
	}
	t.Fatalf("no route rule with %q in %q", sub, c.names)
	return ""
}

func newNamingService(t *testing.T) (*Service, *namingCore) {
	t.Helper()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(tempProfile), 0o600); err != nil {
		t.Fatal(err)
	}
	c := &namingCore{}
	s, err := New(Config{Home: home, Core: c, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local)
	s.clock = func() time.Time { return now }
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	return s, c
}

// GET /v1/nodes says which override added a node and which changed one,
// with the field names only.
func TestOverrideNodeMarksAPI(t *testing.T) {
	s, _ := newNamingService(t)
	const pw = "Secret-Added-9q"
	if err := putOverrides(t, s, `overrides:
  - name: Fixes
    scope: all
    nodes:
      patch: [{match: "^hk$", via: us}]
      add: [{name: extra, type: trojan, server: e.example.com, port: 443, password: `+pw+`}]
`); err != nil {
		t.Fatal(err)
	}
	list, err := s.Nodes(false)
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]api.NodeInfo{}
	for _, n := range list.Nodes {
		by[n.Name] = n
	}
	if n := by["extra"]; n.AddedBy != "Fixes" || len(n.ChangedBy) != 0 {
		t.Fatalf("extra: %+v", n)
	}
	if n := by["hk"]; n.AddedBy != "" || len(n.ChangedBy) != 1 || n.ChangedBy[0].Override != "Fixes" || !slices.Equal(n.ChangedBy[0].Fields, []string{"via"}) {
		t.Fatalf("hk: %+v", n)
	}
	if n := by["us"]; n.AddedBy != "" || n.ChangedBy != nil {
		t.Fatalf("us: %+v", n)
	}
	b, _ := json.Marshal(list)
	if strings.Contains(string(b), pw) {
		t.Fatal("secret in the node list")
	}
	if !strings.Contains(string(b), `"added_by":"Fixes"`) || !strings.Contains(string(b), `"changed_by":[{"override":"Fixes","fields":["via"]}]`) {
		t.Fatalf("json: %s", b)
	}
	// Nodes no override touched carry neither field (old clients see
	// nothing new).
	ub, _ := json.Marshal(by["us"])
	if strings.Contains(string(ub), "added_by") || strings.Contains(string(ub), "changed_by") {
		t.Fatalf("us json: %s", ub)
	}
}

// GET /v1/rules lists the overrides' rules where they go and marks the
// person's rules an override deletes; the indexes of rules are unchanged.
func TestOverrideRulesList(t *testing.T) {
	s, _ := newNamingService(t)
	before := s.Rules()
	if before.Overrides != nil {
		t.Fatalf("overrides without any: %+v", before.Overrides)
	}
	// tempProfile rules: 0 device, 1 example.org DIRECT, 2 MATCH.
	if err := putOverrides(t, s, `overrides:
  - {name: Mine, scope: all, rules: {prepend: ["DOMAIN-SUFFIX,mine.example,DIRECT", "DOMAIN,two.example,us"], append: ["DOMAIN-SUFFIX,last.example,DIRECT"], delete: ["DOMAIN-SUFFIX,example.org,DIRECT"]}}
`); err != nil {
		t.Fatal(err)
	}
	list := s.Rules()
	if len(list.Rules) != 3 || list.Rules[1].RemovedBy != "Mine" || list.Rules[0].RemovedBy != "" || list.Rules[2].RemovedBy != "" {
		t.Fatalf("rules %+v", list.Rules)
	}
	var got []string
	for _, o := range list.Overrides {
		got = append(got, o.Override+"|"+o.Line+"|"+string(rune('0'+o.Before)))
	}
	// Prepended after the device rule (before rule 1, which the override
	// deletes, so before the next one in force: 2), appended before MATCH.
	want := []string{"Mine|DOMAIN-SUFFIX,mine.example,DIRECT|2", "Mine|DOMAIN,two.example,us|2", "Mine|DOMAIN-SUFFIX,last.example,DIRECT|2"}
	if !slices.Equal(got, want) {
		t.Fatalf("overrides %q", got)
	}
	if list.Overrides[1].Type != "DOMAIN" || list.Overrides[1].Policy != "us" {
		t.Fatalf("parsed %+v", list.Overrides[1])
	}
}

// GET /v1/requests says which layer the rule a connection matched comes
// from: an override's, a temporary rule's, or none for the person's own.
func TestOverrideRequestLayer(t *testing.T) {
	s, c := newNamingService(t)
	if err := putOverrides(t, s, `overrides:
  - {name: Mine, scope: all, rules: {prepend: ["DOMAIN-SUFFIX,mine.example,DIRECT"]}}
`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RouteSite(api.SiteRouteRequest{Domain: "chatgpt.com", Via: "node:us", Temporary: api.Temporary{For: "2h"}}); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	c.conns = []core.Connection{
		{ID: "1", Host: "www.mine.example", Rule: c.named(t, "mine.example"), Chain: []string{"DIRECT"}, Start: start},
		{ID: "2", Host: "example.org", Rule: c.named(t, `"example.org"`), Chain: []string{"DIRECT"}, Start: start.Add(-time.Second)},
		{ID: "3", Host: "chatgpt.com", Rule: c.named(t, "chatgpt.com"), Chain: []string{"us"}, Start: start.Add(-2 * time.Second)},
		{ID: "4", Host: "other.example", Rule: "final", Chain: []string{"Proxy", "hk"}, Start: start.Add(-3 * time.Second)},
	}
	list, err := s.Requests(url.Values{})
	if err != nil {
		t.Fatal(err)
	}
	layers := map[string]string{}
	for _, r := range list.Requests {
		layers[r.ID] = r.Layer
	}
	if layers["1"] != "override:Mine" || layers["2"] != "" || layers["3"] == "" || strings.HasPrefix(layers["3"], "override:") || layers["4"] != "" {
		t.Fatalf("layers %v", layers)
	}
	// A dry run builds another config but does not change what runs.
	if err := putOverridesDry(t, s); err != nil {
		t.Fatal(err)
	}
	list, _ = s.Requests(url.Values{})
	for _, r := range list.Requests {
		if r.ID == "1" && r.Layer != "override:Mine" {
			t.Fatalf("after a dry run: %q", r.Layer)
		}
	}
}

// putOverridesDry checks a change that drops the overrides without saving it.
func putOverridesDry(t *testing.T, s *Service) error {
	t.Helper()
	cur := s.GetProfile(true)
	y := cur.YAML[:strings.Index(cur.YAML, "overrides:")]
	_, err := s.PutProfile(api.Profile{YAML: y, Revision: cur.Revision, DryRun: true})
	return err
}

// Names and origins that do not line up pair nothing, rather than the
// wrong rules.
func TestRuleLayersCountMismatch(t *testing.T) {
	layer := func(i int) string { return "override:O" }
	if m := ruleLayers([]string{"a", "b"}, []int{0}, nil, layer); len(m) != 0 {
		t.Fatalf("mismatch paired %v", m)
	}
	if m := ruleLayers([]string{"a", "b"}, []int{0, -1}, nil, layer); m["a"] != "override:O" || len(m) != 1 {
		t.Fatalf("map %v", m)
	}
}

// A closed connection keeps the layer it had when it was recorded, even
// after the configuration that routed it is gone.
func TestClosedRequestKeepsItsLayer(t *testing.T) {
	s, c := newNamingService(t)
	if err := putOverrides(t, s, `overrides:
  - {name: Mine, scope: all, rules: {prepend: ["DOMAIN-SUFFIX,mine.example,DIRECT"]}}
`); err != nil {
		t.Fatal(err)
	}
	closed := core.Connection{ID: "c1", Host: "www.mine.example", Rule: c.named(t, "mine.example"), Chain: []string{"DIRECT"}, Start: time.Now()}
	s.reqs.add([]core.Connection{closed}, s.layerOfRule)
	// The override goes: the running config no longer has that rule.
	cur := s.GetProfile(true)
	if _, err := s.PutProfile(api.Profile{YAML: cur.YAML[:strings.Index(cur.YAML, "overrides:")], Revision: cur.Revision}); err != nil {
		t.Fatal(err)
	}
	if got := s.layerOfRule(closed.Rule); got != "" {
		t.Fatalf("the running config still knows the rule: %q", got)
	}
	list, err := s.Requests(url.Values{})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range list.Requests {
		if r.ID == "c1" && r.Layer != "override:Mine" {
			t.Fatalf("closed connection relabelled: %q", r.Layer)
		}
	}
}

// Sub-rule tables' rules get their table as the layer, whatever the
// profile rule (a SUB-RULE) they come from.
func TestRuleLayersSubRules(t *testing.T) {
	layer := func(i int) string { return "module:M" }
	m := ruleLayers([]string{"a", "b", "c"}, []int{-1, 0, 1}, []string{"sub_rules:work", "sub_rules:inner", ""}, layer)
	if m["a"] != "sub_rules:work" || m["b"] != "sub_rules:inner" || m["c"] != "module:M" {
		t.Fatalf("map %v", m)
	}
}
