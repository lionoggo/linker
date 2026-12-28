package daemon

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/ruleset"
)

// loadHelperCore is a loadCore that runs in the Linker Helper while *remote.
type loadHelperCore struct {
	loadCore
	remote *bool
}

func (loadHelperCore) UseRemote(bool) error             { return nil }
func (c loadHelperCore) Remoted() bool                  { return *c.remote }
func (loadHelperCore) HelperReady(context.Context) bool { return true }

// #361: the Helper's core runs on private copies of the rule set files, so
// it cannot reload one in place. New contents of a rule list reload it once;
// an update that changes nothing, and any update of a core in this process,
// do not (a reload ends open connections).
func TestChangedRuleSetReloadsHelperCore(t *testing.T) {
	old := ruleset.CheckBinary
	t.Cleanup(func() { ruleset.CheckBinary = old })
	ruleset.CheckBinary = func([]byte) error { return nil }
	var mu sync.Mutex
	files := map[string][]byte{}
	serve := func(p, b string) { mu.Lock(); files[p] = []byte(b); mu.Unlock() }
	const ads, geo = "/ads.list", "/SagerNet/sing-geoip/rule-set/geoip-cn.srs"
	serve(ads, "DOMAIN-SUFFIX,one.example\n")
	serve(geo, "SRS v1")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		_, _ = w.Write(files[r.URL.Path])
	}))
	defer srv.Close()

	home := t.TempDir()
	prof := "mode: rule\nlisten: 127.0.0.1:27996\ndns: {direct: [system], remote: []}\n" +
		"rule_sets:\n  - {name: Ads, url: \"https://lists.example/ads.list\", format: list}\n" +
		"rules:\n  - RULE-SET,Ads,REJECT\n  - GEOIP,CN,DIRECT\n  - MATCH,DIRECT\n"
	if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(prof), 0o600); err != nil {
		t.Fatal(err)
	}
	var on bool
	var loads int
	var last []byte
	var cmu sync.Mutex
	remote := true
	s, err := New(Config{Home: home, Core: loadHelperCore{loadCore{fakeCore{on: &on}, &cmu, &loads, &last}, &remote}, SystemProxy: nopProxy{},
		HTTPClient: &http.Client{Transport: toServer{srv}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	// step runs one update and checks how often it reloaded the core.
	step := func(what string, want int, reloadFor []string, explicit bool, names ...string) api.RuleSetUpdateResult {
		t.Helper()
		before := loads
		res, err := s.updateRuleSets(ctx, names, false, explicit)
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		state := "none"
		if want > 0 {
			state = "reloaded"
		}
		if loads-before != want || res.Reload != state || !slices.Equal(res.ReloadFor, reloadFor) {
			t.Fatalf("%s: %d reloads, want %d; %+v", what, loads-before, want, res)
		}
		return res
	}
	step("first copies", 1, []string{"Ads", "geoip-cn"}, false)
	step("nothing changed", 0, nil, false)

	serve(ads, "DOMAIN-SUFFIX,two.example\n")
	res := step("list changed", 1, []string{"Ads"}, false)
	if !strings.Contains(res.ReloadReason, "Linker Helper") || strings.Contains(res.ReloadReason, "first copy") {
		t.Fatalf("reason: %s", res.ReloadReason)
	}
	step("unchanged after the reload", 0, nil, false)
	step("unchanged, asked for", 0, nil, true)

	// Geo data waits for the next reload in the background, not when asked.
	serve(geo, "SRS v2")
	step("geo changed in the background", 0, nil, false)
	step("then asked for", 1, []string{"geoip-cn"}, true, "geoip-cn")

	// A reload for another reason loads the new contents too.
	serve(geo, "SRS v3")
	step("geo changed again", 0, nil, false)
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	step("loaded by the restart", 0, nil, true)

	// The older rule list update does the same.
	serve(ads, "DOMAIN-SUFFIX,three.example\n")
	for i, want := range []int{1, 0} {
		before := loads
		if _, err := s.UpdateRuleLists(ctx, nil); err != nil || loads-before != want {
			t.Fatalf("rule list update %d: %d reloads, want %d (%v)", i, loads-before, want, err)
		}
	}

	// A core in this process reloads the file itself.
	remote = false
	serve(ads, "DOMAIN-SUFFIX,four.example\n")
	step("list changed, core in this process", 0, nil, true)
	if b, _ := os.ReadFile(ruleListFile(s.ruleListBase("Ads"), "source")); !bytes.Contains(b, []byte("four.example")) {
		if b, _ = os.ReadFile(ruleListFile(s.ruleListBase("Ads"), "binary")); len(b) == 0 {
			t.Fatal("the copy was not replaced")
		}
	}
}
