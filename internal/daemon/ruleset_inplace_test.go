package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/ruleset"
)

// updatingHelper is a core in a Linker Helper that takes new contents for a
// running rule set.
type updatingHelper struct {
	loadHelperCore
	h *updatingHelperState
}

type updatingHelperState struct {
	mu        sync.Mutex
	features  []string
	statusErr error
	startErr  error
	got       []string // "tag format" of each delivery
	content   map[string]string
	// update, when set, decides on a delivery.
	update func(ctx context.Context, tag, body string) error
}

func (c updatingHelper) HelperStatus(context.Context) (core.HelperStatus, error) {
	c.h.mu.Lock()
	defer c.h.mu.Unlock()
	return core.HelperStatus{Compatible: true, Features: c.h.features}, c.h.statusErr
}

func (c updatingHelper) Start(cfg []byte) error {
	c.h.mu.Lock()
	err := c.h.startErr
	c.h.mu.Unlock()
	if err != nil {
		return err
	}
	return c.loadHelperCore.Start(cfg)
}

func (c updatingHelper) UpdateRuleSet(ctx context.Context, tag, format string, size int64, body io.Reader) error {
	b, err := io.ReadAll(body)
	if err != nil || int64(len(b)) != size {
		return fmt.Errorf("read %d of %d bytes: %w", len(b), size, err)
	}
	c.h.mu.Lock()
	c.h.got = append(c.h.got, tag+" "+format)
	decide := c.h.update
	c.h.mu.Unlock()
	if decide != nil {
		if err := decide(ctx, tag, string(b)); err != nil {
			return err
		}
	}
	c.h.mu.Lock()
	c.h.content[tag] = string(b)
	c.h.mu.Unlock()
	return nil
}

// inPlaceRig is a Service whose core runs in such a Helper, with geoip-cn
// and the rule sets named (rule lists, or geoip-<country>), all loaded.
type inPlaceRig struct {
	*Service
	t      *testing.T
	h      *updatingHelperState
	remote bool
	loads  int

	mu    sync.Mutex
	files map[string]string
}

func (r *inPlaceRig) serve(name, body string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if strings.HasPrefix(name, "geoip-") {
		r.files["/SagerNet/sing-geoip/rule-set/"+name+".srs"] = "SRS " + body
	} else {
		r.files["/"+name+".list"] = "DOMAIN-SUFFIX," + body + "\n"
	}
}

func newInPlaceRig(t *testing.T, lists ...string) *inPlaceRig {
	t.Helper()
	return newInPlaceRigWith(t, func(c updatingHelper) core.Core { return c }, lists...)
}

func newInPlaceRigWith(t *testing.T, wrap func(updatingHelper) core.Core, lists ...string) *inPlaceRig {
	t.Helper()
	old := ruleset.CheckBinary
	t.Cleanup(func() { ruleset.CheckBinary = old })
	ruleset.CheckBinary = func([]byte) error { return nil }
	r := &inPlaceRig{t: t, remote: true, files: map[string]string{},
		h: &updatingHelperState{features: core.HelperFeatures, content: map[string]string{}}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		defer r.mu.Unlock()
		body, ok := r.files[req.URL.Path]
		if !ok {
			http.NotFound(w, req)
			return
		}
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(srv.Close)
	home := t.TempDir()
	prof := "mode: rule\nlisten: 127.0.0.1:27996\ndns: {direct: [system], remote: []}\nrule_sets:\n"
	rules := "rules:\n"
	for _, n := range lists {
		r.serve(n, "v1.example")
		if country, ok := strings.CutPrefix(n, "geoip-"); ok {
			rules += "  - GEOIP," + strings.ToUpper(country) + ",REJECT\n"
			continue
		}
		prof += fmt.Sprintf("  - {name: %s, url: \"https://lists.example/%s.list\", format: list}\n", n, n)
		rules += "  - RULE-SET," + n + ",REJECT\n"
	}
	r.serve("geoip-cn", "v1")
	if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(prof+rules+"  - GEOIP,CN,DIRECT\n  - MATCH,DIRECT\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var on bool
	var last []byte
	var err error
	r.Service, err = New(Config{Home: home, SystemProxy: nopProxy{}, HTTPClient: &http.Client{Transport: toServer{srv}},
		Core: wrap(updatingHelper{loadHelperCore{loadCore{fakeCore{on: &on}, &r.mu, &r.loads, &last}, &r.remote}, r.h})})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	if res, err := r.updateRuleSets(t.Context(), nil, false, false); err != nil || res.Reload != "reloaded" || len(r.h.got) != 0 {
		t.Fatalf("first copies: %+v %v, delivered %q", res, err, r.h.got)
	}
	return r
}

// update runs one update and checks how often the core started over and
// which sets were delivered (in any order).
func (r *inPlaceRig) update(what string, explicit bool, starts int, delivered ...string) api.RuleSetUpdateResult {
	r.t.Helper()
	before := r.loads
	r.h.mu.Lock()
	r.h.got = nil
	r.h.mu.Unlock()
	res, err := r.updateRuleSets(r.t.Context(), nil, false, explicit)
	if err != nil {
		r.t.Fatalf("%s: %v", what, err)
	}
	r.h.mu.Lock()
	got := slices.Sorted(slices.Values(r.h.got))
	r.h.mu.Unlock()
	reload := "none"
	if starts > 0 {
		reload = "reloaded"
	}
	if r.loads-before != starts || !slices.Equal(got, delivered) || res.Reload != reload {
		r.t.Fatalf("%s: the core started over %d times, want %d; delivered %q, want %q; %+v", what, r.loads-before, starts, got, delivered, res)
	}
	return res
}

// ruleEvents are the events about contents the running core did not load.
func (r *inPlaceRig) ruleEvents() (texts []string) {
	for _, e := range r.Events(0).Events {
		if strings.Contains(e.Text, "the running core ") {
			texts = append(texts, e.Text)
		}
	}
	return texts
}

// New contents reach the core in the Helper without a restart, once.
func TestChangedRuleSetsAreLoadedInPlace(t *testing.T) {
	r := newInPlaceRig(t, "Ads", "Video")
	r.update("nothing changed", true, 0)
	r.serve("Ads", "v2.example")
	if res := r.update("one list", false, 0, "set-Ads binary"); res.ReloadReason != "" || len(res.ReloadFor) != 0 {
		t.Fatalf("%+v", res)
	}
	if b, err := os.ReadFile(ruleListFile(r.ruleListBase("Ads"), "binary")); err != nil || r.h.content["set-Ads"] != string(b) {
		t.Fatalf("delivered %q, stored %q %v", r.h.content["set-Ads"], b, err)
	}
	r.update("delivered already", true, 0)
	r.serve("Ads", "v3.example")
	r.serve("Video", "v3.example")
	r.serve("geoip-cn", "v3")
	r.update("asked for", true, 0, "geoip-cn binary", "set-Ads binary", "set-Video binary")
	r.update("all delivered already", true, 0)

	// The older rule list update does the same.
	r.serve("Video", "v4.example")
	before := r.loads
	if res, err := r.UpdateRuleLists(t.Context(), nil); err != nil || len(res) != 2 || r.loads != before || len(r.h.got) != 1 {
		t.Fatalf("rule list update: %+v %v, %d starts, delivered %q", res, err, r.loads-before, r.h.got)
	}

	// A core in this process loads the file itself.
	r.remote = false
	r.serve("Ads", "v5.example")
	r.update("core in this process", true, 0)
}

// The record is of the file that was read: one that replaced it meanwhile
// is still to be delivered.
func TestRuleSetReplacedDuringItsDelivery(t *testing.T) {
	r := newInPlaceRig(t, "Ads")
	path := ruleListFile(r.ruleListBase("Ads"), "binary")
	written := make(chan error, 1)
	r.h.update = func(_ context.Context, _, body string) error {
		if b, err := os.ReadFile(path); err != nil || string(b) != body {
			return fmt.Errorf("delivered %q, stored %q %v", body, b, err)
		}
		replace := func() { written <- writeFileSynced(path, []byte("newer")) }
		if runtime.GOOS == "windows" {
			// Windows replaces no file that is open, and the delivery reads
			// it until this returns: the writer waits for it (replaceFile),
			// so the delivery must not wait for the writer.
			go replace()
		} else {
			replace()
		}
		return nil
	}
	r.serve("Ads", "v2.example")
	r.update("replaced meanwhile", false, 0, "set-Ads binary")
	r.h.update = nil
	if err := <-written; err != nil {
		t.Fatalf("the newer file is lost: %v", err)
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != "newer" {
		t.Fatalf("stored %q %v, want the newer file", b, err)
	}
	if !r.staleSets(r.ruleSetFiles(r.prof))["Ads"] {
		t.Fatal("the newer file counts as loaded")
	}
	r.update("the next update", false, 0, "set-Ads binary")
	if b, err := os.ReadFile(path); err != nil || r.h.content["set-Ads"] != string(b) {
		t.Fatalf("delivered %q, stored %q %v", r.h.content["set-Ads"], b, err)
	}
}

// A set that needs a restart anyway takes the others with it.
func TestFirstCopyIsNotMixedWithDeliveries(t *testing.T) {
	r := newInPlaceRig(t, "Ads")
	p, err := os.ReadFile(r.profilePath())
	if err != nil {
		t.Fatal(err)
	}
	withUS := regexp.MustCompile(`(?m)^( *- )RULE-SET,Ads`).ReplaceAllString(string(p), "${1}GEOIP,US,DIRECT\n$0")
	if _, err := r.PutProfile(api.Profile{YAML: withUS}); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	r.files["/SagerNet/sing-geoip/rule-set/geoip-us.srs"] = "SRS us"
	r.mu.Unlock()
	r.serve("Ads", "v2.example")
	if res := r.update("a first copy too", false, 1); !slices.Equal(res.ReloadFor, []string{"geoip-us", "Ads"}) {
		t.Fatalf("%+v", res)
	}
	r.update("all loaded by the restart", true, 0)
}

// The first failure ends the other deliveries and the core starts over
// once, for the sets that were not delivered.
func TestFailedDeliveryStartsTheCoreOver(t *testing.T) {
	lists := []string{"L0", "L1", "L2", "L3", "L4", "L5", "L6", "L7", "L8", "L9"}
	r := newInPlaceRig(t, lists...)
	refused := make(chan struct{})
	r.h.update = func(ctx context.Context, tag, _ string) error {
		switch tag {
		case "set-L0":
			return nil
		case "set-L1":
			for { // once L0 is through
				r.h.mu.Lock()
				_, ok := r.h.content["set-L0"]
				r.h.mu.Unlock()
				if ok {
					break
				}
				time.Sleep(time.Millisecond)
			}
			close(refused)
			return &core.RuleSetError{Code: core.RuleSetRefused, Detail: "no IP ranges here"}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
			return errors.New("not cancelled")
		}
	}
	for _, n := range lists {
		r.serve(n, "v2.example")
	}
	before := r.loads
	res, err := r.updateRuleSets(t.Context(), nil, false, false)
	if err != nil || res.Reload != "reloaded" || r.loads != before+1 {
		t.Fatalf("%+v %v, %d starts", res, err, r.loads-before)
	}
	if !slices.Equal(res.ReloadFor, lists[1:]) {
		t.Errorf("reload for %q", res.ReloadFor)
	}
	for _, want := range []string{"L1", "no IP ranges here", "ends open connections"} {
		if !strings.Contains(res.ReloadReason, want) {
			t.Errorf("reason %q lacks %q", res.ReloadReason, want)
		}
	}
	if strings.Contains(res.ReloadReason, "L0") {
		t.Errorf("reason names a set that was loaded: %q", res.ReloadReason)
	}
	if n := len(r.h.got); n > 6 {
		t.Errorf("%d deliveries after the failure", n)
	}
	if ev := r.ruleEvents(); len(ev) != 1 || !strings.Contains(ev[0], "has to start over") {
		t.Errorf("events %q", ev)
	}
	r.h.update = nil
	r.update("loaded by the restart", true, 0)
}

// A Helper that hangs is given up on.
func TestSlowDeliveryStartsTheCoreOver(t *testing.T) {
	old := ruleSetDeliveryTimeout
	t.Cleanup(func() { ruleSetDeliveryTimeout = old })
	ruleSetDeliveryTimeout = 100 * time.Millisecond
	r := newInPlaceRig(t, "Ads")
	r.h.update = func(ctx context.Context, _, _ string) error { <-ctx.Done(); return ctx.Err() }
	r.serve("Ads", "v2.example")
	if res := r.update("a Helper that hangs", false, 1, "set-Ads binary"); !strings.Contains(res.ReloadReason, "longer than") {
		t.Fatalf("%+v", res)
	}
}

// With the restart refused as well, the core keeps the contents it has, and
// the next update tries again.
func TestRefusedRestartAfterAFailedDelivery(t *testing.T) {
	r := newInPlaceRig(t, "Ads")
	r.h.update = func(context.Context, string, string) error {
		return &core.RuleSetError{Code: core.RuleSetRefused, Detail: "damaged"}
	}
	r.h.startErr = errors.New("no")
	r.serve("Ads", "v2.example")
	if _, err := r.updateRuleSets(t.Context(), nil, false, false); err == nil {
		t.Fatal("no error")
	}
	if !r.core.Running() {
		t.Fatal("the core stopped")
	}
	r.h.startErr, r.h.update = nil, nil
	r.update("next update", false, 0, "set-Ads binary")
}

// An older Helper, or one that does not answer, gets no delivery.
func TestRuleSetHelperOutdated(t *testing.T) {
	r := newInPlaceRig(t, "Ads")
	for _, tc := range []struct {
		what     string
		features []string
		err      error
		remote   bool
		want     bool
	}{
		{"this build's Helper", core.HelperFeatures, nil, true, false},
		{"older Helper", []string{core.FeatureLimits}, nil, true, true},
		{"Helper before features", nil, nil, true, true},
		{"no answer", nil, errors.New("down"), true, false},
		{"normal mode", nil, nil, false, false},
	} {
		r.h.mu.Lock()
		r.h.features, r.h.statusErr = tc.features, tc.err
		r.h.mu.Unlock()
		r.remote = tc.remote
		if got := r.RuleSets().HelperOutdated; got != tc.want {
			t.Errorf("%s: helper_outdated %v, want %v", tc.what, got, tc.want)
		}
	}
	r.remote = true
	r.h.features = []string{core.FeatureLimits}
	r.serve("Ads", "v2.example")
	if res := r.update("older Helper", false, 1); !slices.Equal(res.ReloadFor, []string{"Ads"}) || strings.Contains(res.ReloadReason, "could not") {
		t.Fatalf("%+v", res)
	}
	// Its geo data waits for the next start, as it did.
	r.serve("geoip-cn", "v2")
	r.update("geo data, older Helper", false, 0)
	if ev := r.ruleEvents(); len(ev) != 0 {
		t.Errorf("an older Helper is reported as a failure: %q", ev)
	}
}

// Geo data a background update brought is loaded in place, and never
// restarts the core.
func TestBackgroundGeoDataIsLoadedInPlace(t *testing.T) {
	r := newInPlaceRig(t, "Ads")
	r.serve("geoip-cn", "v2")
	r.update("new geo data", false, 0, "geoip-cn binary")
	r.update("delivered already", false, 0)

	r.h.update = func(_ context.Context, tag, _ string) error {
		if tag == "geoip-cn" {
			return &core.RuleSetError{Code: core.RuleSetRefused, Detail: "damaged"}
		}
		return nil
	}
	r.serve("Ads", "v3.example")
	r.serve("geoip-cn", "v3")
	r.update("refused, with a list that is not", false, 0, "geoip-cn binary", "set-Ads binary")
	if ev := r.ruleEvents(); len(ev) != 1 || !strings.Contains(ev[0], "geoip-cn: ") || !strings.Contains(ev[0], "damaged") || strings.Contains(ev[0], "Ads") {
		t.Fatalf("events %q", ev)
	}
	r.update("not tried again", false, 0)
	r.serve("geoip-cn", "v4")
	r.update("newer contents are", false, 0, "geoip-cn binary")
	if res := r.update("asked for", true, 1, "geoip-cn binary"); !slices.Equal(res.ReloadFor, []string{"geoip-cn"}) || !strings.Contains(res.ReloadReason, "damaged") {
		t.Fatalf("%+v", res)
	}
	r.update("loaded by the restart", true, 0)
}

// With a list that fails, the one restart loads the geo data too.
func TestGeoDataFollowsTheRestart(t *testing.T) {
	r := newInPlaceRig(t, "Ads")
	r.h.update = func(context.Context, string, string) error {
		return &core.RuleSetError{Code: core.RuleSetRefused, Detail: "no"}
	}
	r.serve("Ads", "v2.example")
	r.serve("geoip-cn", "v2")
	if res := r.update("both changed", false, 1, "set-Ads binary"); !slices.Equal(res.ReloadFor, []string{"Ads"}) {
		t.Fatalf("%+v", res)
	}
	r.update("both loaded", true, 0)
}

// A core that does not confirm, or a Helper that does not answer, gets no
// more geo data for now. That is no verdict on the contents: the next update
// tries all of them again.
func TestGeoDataStopsAtAHelperInTrouble(t *testing.T) {
	names := []string{"geoip-de", "geoip-fr", "geoip-gb", "geoip-it", "geoip-jp", "geoip-kr", "geoip-nl", "geoip-se", "geoip-us"}
	for _, cause := range []error{&core.RuleSetError{Code: core.RuleSetUnconfirmed, Detail: "no reload"}, core.ErrNotRunning, errors.New("connection refused")} {
		r := newInPlaceRig(t, names...)
		all := make(chan struct{})
		var n atomic.Int32
		r.h.update = func(context.Context, string, string) error {
			if n.Add(1) == ruleSetDeliveries { // fail together
				close(all)
			}
			<-all
			return cause
		}
		var every []string
		for _, name := range append([]string{"geoip-cn"}, names...) {
			r.serve(name, "v2")
			every = append(every, name+" binary")
		}
		if _, err := r.updateRuleSets(t.Context(), nil, false, false); err != nil {
			t.Fatal(err)
		}
		if ev := r.ruleEvents(); len(r.h.got) != ruleSetDeliveries || len(ev) != 1 || !strings.Contains(ev[0], "until the next update") || !strings.Contains(ev[0], cause.Error()) {
			t.Fatalf("%v: %d deliveries, events %q", cause, len(r.h.got), ev)
		}
		r.h.update = nil
		r.update("the next update", false, 0, every...)
		r.update("all loaded", false, 0)
	}
}

// Running out of time is such trouble too.
func TestGeoDataIsTriedAgainAfterATimeout(t *testing.T) {
	old := ruleSetDeliveryTimeout
	t.Cleanup(func() { ruleSetDeliveryTimeout = old })
	r := newInPlaceRig(t)
	ruleSetDeliveryTimeout = 100 * time.Millisecond
	r.h.update = func(ctx context.Context, _, _ string) error { <-ctx.Done(); return ctx.Err() }
	r.serve("geoip-cn", "v2")
	r.update("a Helper that hangs", false, 0, "geoip-cn binary")
	if ev := r.ruleEvents(); len(ev) != 1 || !strings.Contains(ev[0], "longer than") {
		t.Fatalf("events %q", ev)
	}
	ruleSetDeliveryTimeout = old
	r.h.update = nil
	r.update("the next update", false, 0, "geoip-cn binary")
}

// What the core cannot take is remembered, also when the Helper fails for
// another set in the same update.
func TestRefusedGeoDataIsNotTriedAgain(t *testing.T) {
	for _, code := range []string{core.RuleSetUnknown, core.RuleSetFixed, core.RuleSetRefused, core.RuleSetTooLarge} {
		r := newInPlaceRig(t, "geoip-us")
		both := make(chan struct{})
		var n atomic.Int32
		r.h.update = func(_ context.Context, tag, _ string) error {
			if n.Add(1) == 2 {
				close(both)
			}
			<-both
			if tag == "geoip-us" {
				return &core.RuleSetError{Code: code, Detail: "why " + code}
			}
			return errors.New("connection reset")
		}
		r.serve("geoip-cn", "v2")
		r.serve("geoip-us", "v2")
		r.update("both fail", false, 0, "geoip-cn binary", "geoip-us binary")
		if ev := r.ruleEvents(); len(ev) != 2 || !strings.Contains(ev[0], "geoip-us until it starts again: geoip-us: why "+code) || !strings.Contains(ev[1], "geoip-cn until the next update tries again: geoip-cn: connection reset") {
			t.Fatalf("%s: events %q", code, ev)
		}
		r.h.update = nil
		r.update("only the other one", false, 0, "geoip-cn binary")
		r.serve("geoip-us", "v3")
		r.update("newer contents", false, 0, "geoip-us binary")
	}
}

// ownFilesCore is the core enhanced mode uses on Windows: it is not the
// normal mode's, but reads the rule set files itself.
type ownFilesCore struct{ updatingHelper }

func (ownFilesCore) PrivateRuleSets() bool { return false }

// Such a core loads a changed list by itself: no restart and no delivery.
// A first copy, which replaces an empty stand-in, still restarts it once.
func TestCoreReadingTheFilesIsNotRestarted(t *testing.T) {
	r := newInPlaceRigWith(t, func(c updatingHelper) core.Core { return ownFilesCore{c} }, "Ads")
	for _, features := range [][]string{core.HelperFeatures, nil} {
		r.h.features = features
		r.serve("Ads", fmt.Sprintf("v2-%d.example", len(features)))
		r.serve("geoip-cn", fmt.Sprintf("v2-%d", len(features)))
		r.update("changed list", false, 0)
		r.update("asked for", true, 0)
		if r.RuleSets().HelperOutdated {
			t.Error("asks for a Helper update that changes nothing")
		}
	}
}
