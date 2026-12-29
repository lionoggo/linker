package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/ruleset"
)

// currentCore is a core whose select groups follow Start's config and
// Select, which counts its starts (each ends the open connections) and the
// nodes it was asked to locate. It is in the Linker Helper while remote.
type currentCore struct {
	nopCore
	mu        sync.Mutex
	on        bool
	remote    bool
	starts    int
	startErr  error
	selectErr error
	sel       map[string]string
	members   map[string][]string
	fetched   int
}

func (c *currentCore) Check([]byte) error { return nil }
func (c *currentCore) Start(cfg []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.startErr != nil {
		return c.startErr // as a Helper that stalled: the old core stays
	}
	var v struct {
		Outbounds []struct {
			Type, Tag, Default string
			Outbounds          []string
		}
	}
	if err := json.Unmarshal(cfg, &v); err != nil {
		return err
	}
	c.sel, c.members = map[string]string{}, map[string][]string{}
	for _, o := range v.Outbounds {
		if o.Type == "selector" {
			if o.Default == "" {
				o.Default = o.Outbounds[0]
			}
			c.sel[o.Tag], c.members[o.Tag] = o.Default, o.Outbounds
		}
	}
	c.on = true
	c.starts++
	return nil
}
func (c *currentCore) Stop() error { c.on = false; return nil }
func (c *currentCore) Running() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.on
}
func (c *currentCore) Select(g, m string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.selectErr != nil {
		return c.selectErr
	}
	if !slices.Contains(c.members[g], m) {
		return errors.New("no such member")
	}
	c.sel[g] = m
	return nil
}
func (c *currentCore) Groups() ([]core.GroupState, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	var out []core.GroupState
	for g, m := range c.sel {
		out = append(out, core.GroupState{Name: g, Type: "select", Selected: m})
	}
	return out, nil
}
func (c *currentCore) Connections() ([]core.Connection, error) { return nil, nil }
func (c *currentCore) Fetch(context.Context, string, string) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.fetched++
	return nil, errors.New("no network in tests")
}
func (c *currentCore) UseRemote(bool) error           { return nil }
func (c *currentCore) Remoted() bool                  { return c.remote }
func (*currentCore) HelperReady(context.Context) bool { return true }

// currentRig is a running Service with the subscription Air.
type currentRig struct {
	*Service
	t     *testing.T
	c     *currentCore
	lines []string
}

func newCurrentRig(t *testing.T, remote bool, dns, more string) *currentRig {
	t.Helper()
	old := ruleset.CheckBinary
	t.Cleanup(func() { ruleset.CheckBinary = old })
	ruleset.CheckBinary = func([]byte) error { return nil }
	r := &currentRig{t: t, c: &currentCore{remote: remote}, lines: []string{"HK-1", "JP-1"}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(providerYAML(r.lines...)))
	}))
	t.Cleanup(srv.Close)
	home := t.TempDir()
	prof := fmt.Sprintf("mode: rule\nlisten: 127.0.0.1:27994\ndns: %s\nsubscriptions: [{name: Air, url: %q}]\n"+
		"groups:\n  - {name: Proxy, type: select, use: [Air]}\n%s", dns, srv.URL, more)
	if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(prof), 0o600); err != nil {
		t.Fatal(err)
	}
	var err error
	if r.Service, err = New(Config{Home: home, Core: r.c, SystemProxy: nopProxy{}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(r.stopBackground)
	return r
}

const (
	plainDNS   = "{direct: [system], remote: []}"
	plainRules = "rules: [\"MATCH,Proxy\"]\n"
	geoRules   = "rules: [\"GEOIP,CN,DIRECT\", \"MATCH,Proxy\"]\n"
)

func (r *currentRig) start() {
	r.t.Helper()
	if _, err := r.Start(api.StartRequest{}); err != nil {
		r.t.Fatal(err)
	}
	r.update("first lines", 1)
	r.update("the same lines", 0)
}

// store replaces the copy of a rule set, as a download does.
func (r *currentRig) store(key, format, data string) {
	r.t.Helper()
	if _, err := r.storeRuleList(key, &ruleset.List{Kind: "sing-box " + format, Format: format, Rules: 1, Data: []byte(data)}); err != nil {
		r.t.Fatal(err)
	}
}

// update updates the subscription and checks how often the core started.
func (r *currentRig) update(what string, want int) {
	r.t.Helper()
	before := r.c.starts
	res, err := r.UpdateSubscriptions(r.t.Context(), nil)
	if err != nil || len(res) != 1 || res[0].Error != "" {
		r.t.Fatalf("%s: %+v %v", what, res, err)
	}
	if got := r.c.starts - before; got != want {
		r.t.Fatalf("%s: the core started over %d times, want %d", what, got, want)
	}
}

// An update that brings the same lines leaves the core, and so the open
// connections, alone; also after a line was picked by hand.
func TestUnchangedSubscriptionKeepsTheCore(t *testing.T) {
	for _, remote := range []bool{false, true} {
		t.Run(fmt.Sprintf("helper=%v", remote), func(t *testing.T) {
			r := newCurrentRig(t, remote, plainDNS, plainRules)
			r.start()
			if _, err := r.Select(api.SelectRequest{Group: "Proxy", Member: "JP-1"}); err != nil {
				t.Fatal(err)
			}
			r.update("after a pick", 0)
			r.lines = []string{"HK-1", "JP-1", "US-1"}
			r.update("a new line", 1)
			r.update("the new line again", 0)
			if r.c.sel["Proxy"] != "JP-1" {
				t.Fatalf("on %q", r.c.sel["Proxy"])
			}
		})
	}
}

// Geo data that a background download brought waits for the next reload:
// new contents in the Linker Helper, and a new format anywhere.
func TestUnchangedSubscriptionLoadsWaitingGeoData(t *testing.T) {
	geo := profile.GeoRuleSetName("geoip-cn")
	for _, remote := range []bool{false, true} {
		t.Run(fmt.Sprintf("helper=%v", remote), func(t *testing.T) {
			r := newCurrentRig(t, remote, plainDNS, geoRules)
			r.start()
			r.store(geo, ruleset.FormatBinary, "SRS v1")
			r.update("first copy", 1)
			r.store(geo, ruleset.FormatBinary, "SRS v2")
			want := 0 // a core in this process watches the file
			if remote {
				want = 1
			}
			r.update("new contents", want)
			r.update("contents loaded", 0)
			r.store(geo, ruleset.FormatSource, `{"version":1,"rules":[]}`)
			r.update("new format", 1)
			r.update("format loaded", 0)
		})
	}
}

// Rule sets of named DNS are read at the start only, in this process too.
func TestUnchangedSubscriptionLoadsReplacedDNSRuleSet(t *testing.T) {
	r := newCurrentRig(t, false,
		"{direct: [system], remote: [], servers: [{name: work, url: \"https://192.0.2.1\", via: REJECT}], policy: [{match: \"RULE-SET:Office\", resolver: work}]}",
		"rule_sets: [{name: Office, url: \"https://lists.invalid/office.list\", format: list}]\n"+plainRules)
	r.store("Office", ruleset.FormatBinary, "SRS v1")
	r.start()
	r.store("Office", ruleset.FormatBinary, "SRS v2")
	r.update("replaced", 1)
	r.update("loaded", 0)
}

// Nodes without a known exit country are located again, as after a reload.
func TestUnchangedSubscriptionLocatesNodes(t *testing.T) {
	r := newCurrentRig(t, false, plainDNS, plainRules)
	r.start()
	r.bg.wg.Wait()
	before := r.c.fetched
	r.update("the same lines", 0)
	r.bg.wg.Wait()
	if r.c.fetched == before {
		t.Fatal("the nodes were not located")
	}
}

// Rule data the running config stands in for is asked for at once.
func TestUnchangedSubscriptionFetchesPendingRuleData(t *testing.T) {
	r := newCurrentRig(t, false, plainDNS, geoRules)
	r.start()
	select {
	case <-r.ruleKick:
	default:
	}
	r.update("the same lines", 0)
	select {
	case <-r.ruleKick:
	default:
		t.Fatal("the missing rule data was not asked for")
	}
}

// A core that missed an earlier change gets it with the next update, even
// one that brings nothing new.
func TestUnchangedSubscriptionRepairsTheCore(t *testing.T) {
	r := newCurrentRig(t, true, plainDNS, plainRules)
	r.start()

	// The start with the new line failed.
	r.lines = []string{"HK-1", "JP-1", "US-1"}
	r.c.startErr = errors.New("the Linker Helper stalled")
	if _, err := r.UpdateSubscriptions(t.Context(), nil); err == nil {
		t.Fatal("no error")
	}
	r.c.startErr = nil
	r.update("after a failed start", 1)
	r.update("repaired", 0)

	// So did one that was to load what the core already had: what it runs
	// is not known.
	r.c.startErr = errors.New("the Linker Helper stalled")
	r.mu.Lock()
	err := r.reloadLocked("fixture", true)
	r.mu.Unlock()
	if err == nil {
		t.Fatal("no error")
	}
	r.c.startErr = nil
	r.update("after a failed reload", 1)

	// A reload still waits for the Helper.
	r.mu.Lock()
	r.reloadPending = &pendingReload{summaries: []string{"fixture"}}
	r.mu.Unlock()
	r.update("a reload waits", 1)
	r.update("it is done", 0)

	// The core is not where it belongs.
	r.mu.Lock()
	r.c.remote = false
	r.mu.Unlock()
	r.update("the core moved", 1)
	r.update("placed", 0)
}

// A network policy's line that a live switch could not set is set by the
// next update.
func TestUnchangedSubscriptionRepairsAMissedPick(t *testing.T) {
	r := newCurrentRig(t, false, plainDNS, plainRules+
		"network_policies: [{name: Office, match: {cidr: [10.20.0.0/16]}, select: {Proxy: JP-1}}]\n")
	r.setNetwork(cafeNet)
	r.start()
	r.c.selectErr = errors.New("the Linker Helper did not answer")
	r.setNetwork(officeNet)
	r.c.selectErr = nil
	if r.c.sel["Proxy"] != "HK-1" {
		t.Fatalf("on %q already", r.c.sel["Proxy"])
	}
	r.update("the pick was missed", 1)
	if r.c.sel["Proxy"] != "JP-1" {
		t.Fatalf("on %q", r.c.sel["Proxy"])
	}
	r.update("in force", 0)
}
