package daemon

import (
	"context"
	"encoding/base64"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/profile"
)

func groupNamed(p *profile.Profile, name string) (profile.Group, bool) {
	i := slices.IndexFunc(p.Groups, func(g profile.Group) bool { return g.Name == name })
	if i < 0 {
		return profile.Group{}, false
	}
	return p.Groups[i], true
}

func wantReason(t *testing.T, err error, category, code string, args map[string]string) {
	t.Helper()
	var e *api.Error
	if !errors.As(err, &e) || e.Code != category || e.ReasonCode != code || !maps.Equal(e.ReasonArgs, args) {
		t.Fatalf("error %#v, want %s %s %v", err, category, code, args)
	}
}

// The Lines page's "Auto (fastest)" for a profile without one: a url-test
// group of the main group's lines, first in it, not chosen, in one change
// with a recovery point.
func TestAddAutoGroup(t *testing.T) {
	s := newGroupService(t)
	backups := func() int { l, _ := s.ListBackups(); return len(l.Backups) }
	before := backups()
	if _, err := s.AddAutoGroup(api.GroupAddAuto{DryRun: true}); err != nil {
		t.Fatal(err)
	}
	if _, ok := groupNamed(s.prof, "Auto"); ok || backups() != before || s.st.Selected["Proxy"] != "" {
		t.Fatal("the dry run changed something")
	}
	ch, err := s.AddAutoGroup(api.GroupAddAuto{})
	if err != nil {
		t.Fatal(err)
	}
	if ch.SummaryCode != api.SumGroupAutoAdded || !maps.Equal(ch.SummaryArgs, map[string]string{"name": "Auto", "group": "Proxy"}) {
		t.Fatalf("summary %q %v", ch.SummaryCode, ch.SummaryArgs)
	}
	auto, ok := groupNamed(s.prof, "Auto")
	main, _ := groupNamed(s.prof, "Proxy")
	if !ok || auto.Type != profile.GroupURLTest || strings.Join(auto.Proxies, ",") != "hk,jp" || auto.URL != "" || auto.Interval != "" ||
		strings.Join(main.Proxies, ",") != "Auto,hk,jp" || backups() != before+1 {
		t.Fatalf("auto %+v main %+v backups %d -> %d", auto, main, before, backups())
	}
	// No choice was saved: the line in use is pinned, so the new first
	// member does not become the choice.
	if s.st.Selected["Proxy"] != "hk" {
		t.Fatalf("selected %v", s.st.Selected)
	}
	// Once there is one, it is refused.
	_, err = s.AddAutoGroup(api.GroupAddAuto{})
	wantReason(t, err, api.CodeConflict, api.ReasonGroupAutoExists, map[string]string{"name": "Auto", "group": "Proxy"})
}

func TestAddAutoGroupNameAndChoice(t *testing.T) {
	s := newGroupService(t)
	// A name taken by another group gets a number; a saved choice stays.
	if _, err := s.SetGroup(api.GroupSet{Group: profile.Group{Name: "自动", Type: profile.GroupSelect, Proxies: []string{"hk"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Select(api.SelectRequest{Group: "Proxy", Member: "jp"}); err != nil {
		t.Fatal(err)
	}
	ch, err := s.AddAutoGroup(api.GroupAddAuto{Name: "自动"})
	if err != nil {
		t.Fatal(err)
	}
	if ch.SummaryArgs["name"] != "自动 2" || s.st.Selected["Proxy"] != "jp" {
		t.Fatalf("name %q selected %v", ch.SummaryArgs["name"], s.st.Selected)
	}
	if main, _ := groupNamed(s.prof, "Proxy"); main.Proxies[0] != "自动 2" {
		t.Fatalf("main %+v", main)
	}
	_, err = s.AddAutoGroup(api.GroupAddAuto{Name: "App: x"})
	if err == nil {
		t.Fatal("an App: name accepted")
	}
}

func TestAddAutoGroupNeedsTwoLines(t *testing.T) {
	s := newGroupService(t)
	// A nested group and DIRECT are not lines.
	if _, err := s.SetGroup(api.GroupSet{Group: profile.Group{Name: "Relay", Type: profile.GroupSelect, Proxies: []string{"jp"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetGroup(api.GroupSet{Group: profile.Group{Name: "Proxy", Type: profile.GroupSelect, Proxies: []string{"hk", "Relay", "DIRECT"}}}); err != nil {
		t.Fatal(err)
	}
	_, err := s.AddAutoGroup(api.GroupAddAuto{})
	wantReason(t, err, api.CodeInvalid, api.ReasonGroupFewLines, map[string]string{"group": "Proxy", "count": "1"})
	if _, ok := groupNamed(s.prof, "Auto"); ok {
		t.Fatal("added anyway")
	}
}

// A main group that takes a subscription's lines gives the new group the
// same source, so lines the subscription adds later join it.
func TestAddAutoGroupFollowsSubscription(t *testing.T) {
	cred := base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:fixture"))
	var lines atomic.Int32
	lines.Store(2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for i := range int(lines.Load()) {
			w.Write([]byte("ss://" + cred + "@127.0.0.1:9#a-" + string(rune('1'+i)) + "\n"))
		}
	}))
	defer srv.Close()
	s, _ := newHistService(t)
	ctx := context.Background()
	var req api.SubscriptionAdd
	req.Name, req.URL, req.Group, req.Update = "a", srv.URL+"/a", "Proxy", true
	if _, err := s.AddSubscription(ctx, req); err != nil {
		t.Fatal(err)
	}
	main, _ := groupNamed(s.prof, "Proxy")
	if _, err := s.AddAutoGroup(api.GroupAddAuto{}); err != nil {
		t.Fatal(err)
	}
	auto, _ := groupNamed(s.prof, "Auto")
	if !slices.Equal(auto.Use, main.Use) || !slices.Contains(auto.Use, "a") || auto.Filter != main.Filter {
		t.Fatalf("auto %+v main %+v", auto, main)
	}
	members := func() []string {
		t.Helper()
		r, err := s.resolve(s.prof)
		if err != nil {
			t.Fatal(err)
		}
		g, _ := r.Group("Auto")
		return g.Members
	}
	lines.Store(3)
	if _, err := s.UpdateSubscriptions(ctx, []string{"a"}); err != nil {
		t.Fatal(err)
	}
	if m := members(); !slices.Contains(m, "a-3") {
		t.Fatalf("Auto after the update: %v", m)
	}
}
