package daemon

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/node"
	"github.com/chenhg5/linker/internal/profile"
)

const subProfile = `mode: rule
listen: 127.0.0.1:27993
subscriptions:
  - {name: air, url: "https://sub.example.com/x?token=abcdef123456"}
groups:
  - {name: Proxy, type: select, use: [air]}
rules:
  - DOMAIN-SUFFIX,openai.com,【A】jp-01
  - MATCH,Proxy
nicknames:
  "【A】jp-01": 东京
via:
  "【A】hk-01": "【A】jp-01"
network_policies:
  - {name: Office, match: {cidr: [10.20.0.0/16]}, select: {Proxy: "【A】jp-01"}}
`

func newSubService(t *testing.T) (*Service, *liveCore) {
	t.Helper()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(subProfile), 0o600); err != nil {
		t.Fatal(err)
	}
	c := &liveCore{}
	s, err := New(Config{Home: home, Core: c, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	err = s.saveSub("air", &subCache{Nodes: []node.Node{
		{Name: "【A】hk-01", Type: "socks", Server: "10.0.0.1", Port: 1080},
		{Name: "【A】jp-01", Type: "socks", Server: "10.0.0.2", Port: 1080},
	}})
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Select(api.SelectRequest{Group: "Proxy", Member: "【A】hk-01"}); err != nil {
		t.Fatal(err)
	}
	return s, c
}

func ptr[T any](v T) *T { return &v }

func TestSetSubscriptionRenameFollows(t *testing.T) {
	s, c := newSubService(t)
	strip := ptr([]profile.RenameRule{{Pattern: `^【.*?】`}})

	pre, err := s.PreviewSubscription(api.SubscriptionSet{Name: "air", Rename: strip})
	if err != nil {
		t.Fatal(err)
	}
	if pre.Total != 2 || pre.Kept != 2 || pre.Renamed != 2 || pre.Nodes[0].Name != "hk-01" || len(pre.Follow) != 2 || len(pre.Lost) != 0 {
		t.Fatalf("preview = %+v", pre)
	}
	if !strings.Contains(strings.Join(pre.Follow[0].Where, ";"), "selected in Proxy") {
		t.Fatalf("follow = %+v", pre.Follow)
	}
	if s.prof.Subscriptions[0].Rename != nil {
		t.Fatal("preview saved the edit")
	}

	if _, err := s.SetSubscription(api.SubscriptionSet{Name: "air", Rename: strip, Interval: ptr("12h")}); err != nil {
		t.Fatal(err)
	}
	p := s.prof
	if p.Via["hk-01"] != "jp-01" || len(p.Via) != 1 {
		t.Fatalf("via after rename = %v", p.Via)
	}
	if p.Rules[0] != "DOMAIN-SUFFIX,openai.com,jp-01" || p.Nicknames["jp-01"] != "东京" || p.NetworkPolicies[0].Select["Proxy"] != "jp-01" || p.Subscriptions[0].Interval != "12h0m0s" {
		t.Fatalf("profile after rename: rules %v nicknames %v policy %v interval %q", p.Rules, p.Nicknames, p.NetworkPolicies[0].Select, p.Subscriptions[0].Interval)
	}
	if s.st.Selected["Proxy"] != "hk-01" || c.sel["Proxy"] != "hk-01" {
		t.Fatalf("selection state %q core %q", s.st.Selected["Proxy"], c.sel["Proxy"])
	}
	r, _ := s.resolve(s.prof)
	g, _ := r.Group("Proxy")
	if strings.Join(g.Members, ",") != "hk-01,jp-01" {
		t.Fatalf("members = %v", g.Members)
	}
}

func TestSetSubscriptionDropWarns(t *testing.T) {
	s, _ := newSubService(t)
	pre, err := s.PreviewSubscription(api.SubscriptionSet{Name: "air", Exclude: ptr("jp")})
	if err != nil {
		t.Fatal(err)
	}
	if pre.Kept != 1 || len(pre.Lost) != 1 || pre.Lost[0].Name != "【A】jp-01" || !strings.Contains(strings.Join(pre.Lost[0].Where, ";"), "via of 【A】hk-01") {
		t.Fatalf("preview = %+v", pre)
	}
	// The rule still names the dropped node, so the profile no longer
	// resolves: the edit is refused with the reason, nothing saved.
	if _, err := s.SetSubscription(api.SubscriptionSet{Name: "air", Exclude: ptr("jp")}); err == nil {
		t.Fatal("dropping a node a rule uses was accepted")
	}
	if s.prof.Subscriptions[0].Exclude != "" {
		t.Fatal("refused edit saved")
	}
	for _, bad := range []api.SubscriptionSet{{Name: "air", Filter: ptr("(")}, {Name: "air", Interval: ptr("soon")}, {Name: "nope", Flag: ptr(true)}} {
		if _, err := s.SetSubscription(bad); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
	if _, err := s.SetSubscription(api.SubscriptionSet{Name: "air", Interval: ptr("0")}); err != nil || s.prof.Subscriptions[0].Interval != "" {
		t.Fatalf("manual interval: %v %q", err, s.prof.Subscriptions[0].Interval)
	}
}

// A source turned off stays off when its subscription is renamed, is
// forgotten when the subscription is removed, and is off again when either
// is undone. Renaming a group leaves it alone.
func TestLinesOffFollowsSubscription(t *testing.T) {
	s, _ := newSubService(t)
	s.mu.Lock()
	p := s.prof.Clone()
	p.Subscriptions = append(p.Subscriptions, profile.Subscription{Name: "other", URL: "https://sub.example.com/other"})
	p.Groups[0].Use = append(p.Groups[0].Use, "other")
	err := s.saveSub("other", &subCache{Nodes: []node.Node{{Name: "other-1", Type: "socks", Server: "10.0.0.3", Port: 1080}}})
	if err == nil {
		_, err = s.apply(p, false, sum(api.SumSubChanged, "fixture"))
	}
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetLinesFrom(api.LinesFromRequest{Source: "subscription:other", Enabled: ptr(false)}); err != nil {
		t.Fatal(err)
	}
	off := func(want ...string) {
		t.Helper()
		if !slices.Equal(s.prof.LinesOff, want) {
			t.Fatalf("lines_off = %v, want %v", s.prof.LinesOff, want)
		}
		r, err := s.resolve(s.prof)
		if err != nil {
			t.Fatal(err)
		}
		main := mainGroupOf(s.prof)
		if g, _ := r.Group(main); slices.Contains(g.Members, "other-1") {
			t.Fatalf("the line of a source turned off is in %s: %v", main, g.Members)
		}
	}
	off("subscription:other")
	rename := api.SubscriptionSet{Name: "other", NewName: ptr("renamed")}
	rename.DryRun = true
	if _, err := s.SetSubscription(rename); err != nil {
		t.Fatal(err)
	}
	off("subscription:other")
	rename.DryRun = false
	if _, err := s.SetSubscription(rename); err != nil {
		t.Fatal(err)
	}
	off("subscription:renamed")
	if _, err := s.renameGroup("Proxy", profile.Group{Name: "Lines", Type: profile.GroupSelect, Use: slices.Clone(s.prof.Groups[0].Use)}, false); err != nil {
		t.Fatal(err)
	}
	off("subscription:renamed")

	ch, err := s.RemoveSubscription(api.NamesRequest{Names: []string{"renamed"}})
	if err != nil || ch.BackupID == "" {
		t.Fatalf("remove: %+v %v", ch, err)
	}
	off()
	// The recovery point holds the source as it was: off.
	s.mu.Lock()
	doc, err := s.backupStore().Read(ch.BackupID)
	s.mu.Unlock()
	if err != nil || !slices.Equal(doc.Profile.LinesOff, []string{"subscription:renamed"}) {
		t.Fatalf("recovery point: %v", err)
	}
}
