package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core/singbox/srsread"
	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/rulematch"
	"github.com/chenhg5/linker/internal/ruleset"
)

// loadCore counts the configs the daemon loads (Start), keeping the last.
type loadCore struct {
	fakeCore
	mu    *sync.Mutex
	loads *int
	last  *[]byte
}

func (c loadCore) Start(cfg []byte) error {
	c.mu.Lock()
	*c.loads++
	*c.last = append([]byte(nil), cfg...)
	c.mu.Unlock()
	return c.fakeCore.Start(cfg)
}

// toServer sends every request, whatever its host, to srv: the GitHub
// addresses of the geo data are answered locally, nothing goes out.
type toServer struct{ srv *httptest.Server }

func (t toServer) RoundTrip(r *http.Request) (*http.Response, error) {
	u, _ := url.Parse(t.srv.URL)
	r2 := r.Clone(r.Context())
	r2.URL.Scheme, r2.URL.Host, r2.Host = u.Scheme, u.Host, r.URL.Host
	return http.DefaultTransport.RoundTrip(r2)
}

func TestNamedDNSGeoSitePrefetchAndRuleSetReload(t *testing.T) {
	var geoVersion, listVersion atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/SagerNet/sing-geosite/rule-set/geosite-cn.srs":
			domain := fmt.Sprintf("geo%d.test", geoVersion.Load())
			if ruleset.CompileBinary == nil {
				fmt.Fprintf(w, "SRS %s", domain)
				return
			}
			b, err := ruleset.CompileBinary(ruleset.Set{Rules: []ruleset.SetRule{{DomainSuffix: []string{domain}}}})
			if err != nil {
				http.Error(w, "invalid fixture", http.StatusInternalServerError)
				return
			}
			_, _ = w.Write(b)
		case "/fixture.list":
			fmt.Fprintf(w, "DOMAIN-SUFFIX,office%d.test\n", listVersion.Load())
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := &namedTestCore{}
	s, err := New(Config{Home: t.TempDir(), Core: c, SystemProxy: nopProxy{}, HTTPClient: &http.Client{Transport: toServer{srv}}})
	if err != nil {
		t.Fatal(err)
	}
	p := s.prof.Clone()
	p.Rules = []string{"MATCH,DIRECT"} // the default profile already uses geosite-cn
	b, _ := p.Marshal()
	if _, err := s.PutProfile(api.Profile{YAML: string(b)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	geo := api.RuleSetUpdate{Names: []string{"geosite-cn"}}
	preview, err := s.UpdateRuleSets(t.Context(), api.RuleSetUpdate{Names: geo.Names, DryRun: true})
	if err != nil || len(preview.Results) != 1 || preview.Reload != "none" {
		t.Fatalf("unused GeoSite prefetch preview: %+v %v", preview, err)
	}
	initial := c.starts
	prefetch, err := s.UpdateRuleSets(t.Context(), geo)
	if err != nil || len(prefetch.Results) != 1 || !prefetch.Results[0].Changed || prefetch.Reload != "none" || c.starts != initial {
		t.Fatalf("unused GeoSite prefetch: %+v %v", prefetch, err)
	}

	p = s.prof.Clone()
	p.RuleSets = []profile.RuleSet{{Name: "Office", URL: "https://fixture.test/fixture.list", Format: profile.RuleSetList}}
	b, _ = p.Marshal()
	if _, err := s.PutProfile(api.Profile{YAML: string(b)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateRuleLists(t.Context(), []string{"Office"}); err != nil {
		t.Fatal(err)
	}
	p = s.prof.Clone()
	p.DNS.Servers = []profile.DNSServer{{Name: "work", URL: "https://192.0.2.1", Via: "REJECT"}}
	p.DNS.Policy = []profile.DNSPolicy{{Match: "RULE-SET:Office", Server: "direct"}, {Match: "GEOSITE:cn", Resolver: "work"}}
	b, _ = p.Marshal()
	if ch, err := s.PutProfile(api.Profile{YAML: string(b)}); err != nil || !ch.Reloaded {
		t.Fatalf("bind prefetched GeoSite and a preceding list: %v", err)
	}

	geoVersion.Add(1)
	n := c.starts
	updated, err := s.UpdateRuleSets(t.Context(), geo)
	if err != nil || updated.Reload != "reloaded" || c.starts != n+1 || !strings.Contains(updated.ReloadReason, "resolver bindings") {
		t.Fatalf("changed GeoSite snapshot not reloaded: %+v %v", updated, err)
	}
	listVersion.Add(1)
	n = c.starts
	if rows, err := s.UpdateRuleLists(t.Context(), []string{"Office"}); err != nil || len(rows) != 1 || !rows[0].Changed || c.starts != n+1 {
		t.Fatalf("legacy list update did not reload the changed snapshot: %+v %v", rows, err)
	}
	c.startErr = errors.New("fixture cannot start new rules revision")
	listVersion.Add(1)
	if _, err := s.UpdateRuleLists(t.Context(), []string{"Office"}); err == nil || !s.dnsReloadSuspended || c.running {
		t.Fatal("failed legacy list reload left stale DNS active")
	}
}

func TestRuleSetsGeoAndLists(t *testing.T) {
	// A stand-in for the core's .srs reader: data that says BROKEN is not a
	// rule set (the real check is in internal/core/singbox).
	old := ruleset.CheckBinary
	t.Cleanup(func() { ruleset.CheckBinary = old })
	ruleset.CheckBinary = func(b []byte) error {
		if bytes.Contains(b, []byte("BROKEN")) {
			return errors.New("bad rule set")
		}
		return nil
	}
	var mu sync.Mutex
	files := map[string][]byte{
		"/SagerNet/sing-geoip/rule-set/geoip-cn.srs": []byte("SRS geoip-cn v1"),
		"/sub/SECRETTOKEN123/ads.list":               []byte("DOMAIN-SUFFIX,ads.example\n"),
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		b, ok := files[r.URL.Path]
		mu.Unlock()
		if !ok {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write(b)
	}))
	defer srv.Close()
	serve := func(p string, b []byte) { mu.Lock(); files[p] = b; mu.Unlock() }

	home := t.TempDir()
	listURL := "https://lists.example/sub/SECRETTOKEN123/ads.list?key=abcdef123456"
	prof := "mode: rule\nlisten: 127.0.0.1:27996\ndns: {direct: [system], remote: []}\n" +
		"rule_sets:\n  - {name: Ads, url: \"" + listURL + "\", format: list}\n" +
		"rules:\n  - RULE-SET,Ads,REJECT\n  - GEOIP,CN,DIRECT\n  - MATCH,DIRECT\n"
	if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(prof), 0o600); err != nil {
		t.Fatal(err)
	}
	var on bool
	var loads int
	var last []byte
	var cmu sync.Mutex
	s, err := New(Config{Home: home, Core: loadCore{fakeCore{on: &on}, &cmu, &loads, &last}, SystemProxy: nopProxy{},
		HTTPClient: &http.Client{Transport: toServer{srv}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	count := func() int { cmu.Lock(); defer cmu.Unlock(); return loads }
	cfg := func() string { cmu.Lock(); defer cmu.Unlock(); return string(last) }
	find := func(name string) api.RuleSetInfo {
		for _, r := range s.RuleSets().RuleSets {
			if r.Name == name {
				return r
			}
		}
		t.Fatalf("no rule set %s in %+v", name, s.RuleSets().RuleSets)
		return api.RuleSetInfo{}
	}

	// Before any download: both wait, the core runs with empty stand-ins
	// (it never downloads anything itself, so a first start cannot hang).
	if r := find("Ads"); r.Kind != "list" || r.Loaded != "waiting" || r.Source != "https://lists.example/…" {
		t.Fatalf("list before: %+v", r)
	}
	if r := find("geoip-cn"); r.Kind != "geoip" || r.Loaded != "waiting" || r.Interval != "72h" {
		t.Fatalf("geo before: %+v", r)
	}
	if strings.Contains(cfg(), `"type": "remote"`) || strings.Contains(cfg(), "geoip-cn.srs") || !strings.Contains(cfg(), `"type": "inline"`) {
		t.Fatalf("geo should start as an inline stand-in:\n%s", cfg())
	}
	if rd := s.Status().RuleData; rd == nil || !slices.Equal(rd.Pending, []string{"Ads", "geoip-cn"}) || rd.Error != "" || rd.Downloading {
		t.Fatalf("status before: %+v", rd)
	}
	// A preview with another geo rule records nothing: only a config the
	// core loads does.
	pv := strings.Replace(prof, "rules:\n", "rules:\n  - GEOSITE,google,DIRECT\n", 1)
	if ch, err := s.PutProfile(api.Profile{YAML: pv, DryRun: true}); err != nil || ch.Applied {
		t.Fatalf("preview: %+v %v", ch, err)
	}
	if _, ok := s.geoIndex()["geosite-google"]; ok {
		t.Fatal("a preview recorded its geo set")
	}
	for _, r := range s.RuleSets().RuleSets {
		if r.Name == "geosite-google" {
			t.Fatal("a preview's geo set is listed")
		}
	}

	// Background update while the list is unreachable: only the geo data
	// comes, and its first copy reloads the core once.
	mu.Lock()
	listBody := files["/sub/SECRETTOKEN123/ads.list"]
	delete(files, "/sub/SECRETTOKEN123/ads.list")
	mu.Unlock()
	n := count()
	if _, err := s.updateRuleSets(ctx, nil, false, false); err != nil {
		t.Fatal(err)
	}
	if count() != n+1 {
		t.Fatalf("background update reloaded the core %d times for a geo first copy, want 1", count()-n)
	}
	geoPath := ruleListFile(s.ruleListBase("__linker_geo_geoip-cn"), "binary")
	quoted, _ := json.Marshal(geoPath) // as the config writes it (Windows: \\)
	inConfig := `"path": ` + string(quoted)
	if r := find("geoip-cn"); r.Loaded != "local" || r.UpdatedAt.IsZero() || r.Bytes == 0 || !strings.Contains(cfg(), inConfig) {
		t.Fatalf("geo after background update: %+v\n%s", r, cfg())
	}
	if r := find("Ads"); r.Loaded != "waiting" || r.Error == "" {
		t.Fatalf("unreachable list: %+v", r)
	}
	if rd := s.Status().RuleData; rd == nil || !slices.Equal(rd.Pending, []string{"Ads"}) || rd.Error == "" || strings.Contains(rd.Error, "SECRETTOKEN123") {
		t.Fatalf("status after a failed list: %+v", rd)
	}
	// It is tried again after a minute, not ten.
	if due := s.dueRuleSets(); slices.Contains(due, "Ads") {
		t.Fatalf("retried at once: %v", due)
	}
	m := s.ruleListMeta("Ads")
	m.TriedAt = m.TriedAt.Add(-61 * time.Second)
	s.saveRuleListMeta("Ads", m)
	if due := s.dueRuleSets(); !slices.Contains(due, "Ads") {
		t.Fatalf("not retried after a minute: %v", due)
	}

	// A dry run for a set still waiting says the core would reload.
	dry, err := s.UpdateRuleSets(ctx, api.RuleSetUpdate{Names: []string{"ads"}, DryRun: true})
	if err != nil || dry.Reload != "would_reload" || len(dry.ReloadFor) != 1 || dry.ReloadFor[0] != "Ads" {
		t.Fatalf("dry run: %+v %v", dry, err)
	}
	if r := find("Ads"); r.Loaded != "waiting" {
		t.Fatal("the dry run downloaded")
	}

	// The list back: its first copy reloads the core in the background
	// too (it matched nothing before).
	serve("/sub/SECRETTOKEN123/ads.list", listBody)
	n = count()
	if _, err := s.updateRuleSets(ctx, []string{"Ads"}, false, false); err != nil {
		t.Fatal(err)
	}
	if r := find("Ads"); r.Loaded != "local" || r.Rules != 1 || r.Error != "" || count() != n+1 {
		t.Fatalf("list's first copy: %+v (%d loads)", r, count()-n)
	}
	if rd := s.Status().RuleData; rd != nil {
		t.Fatalf("status with every copy: %+v", rd)
	}

	// Changed contents: replaced in place, no reload.
	serve("/SagerNet/sing-geoip/rule-set/geoip-cn.srs", []byte("SRS geoip-cn v3"))
	n = count()
	res, err := s.UpdateRuleSets(ctx, api.RuleSetUpdate{})
	if err != nil || res.Reload != "none" || count() != n {
		t.Fatalf("content update: %+v %v (%d loads)", res, err, count()-n)
	}
	if b, _ := os.ReadFile(geoPath); string(b) != "SRS geoip-cn v3" {
		t.Fatalf("copy = %q", b)
	}

	// A damaged download, an HTML page, one too large: refused, the copy
	// and its update time kept, the error recorded; still loaded locally.
	good := find("geoip-cn")
	for _, bad := range [][]byte{[]byte("SRS BROKEN"), []byte("<html>oops</html>"), bytes.Repeat([]byte("x"), maxRuleSetBytes)} {
		serve("/SagerNet/sing-geoip/rule-set/geoip-cn.srs", bad)
		res, err = s.UpdateRuleSets(ctx, api.RuleSetUpdate{Names: []string{"geoip-cn"}})
		if err != nil || res.Results[0].Error == "" || res.Reload != "none" {
			t.Fatalf("bad download (%.20q): %+v %v", bad, res, err)
		}
		if b, _ := os.ReadFile(geoPath); string(b) != "SRS geoip-cn v3" {
			t.Fatalf("a bad download replaced the copy: %.20q", b)
		}
		r := find("geoip-cn")
		if r.Error == "" || !r.UpdatedAt.Equal(good.UpdatedAt) || r.Loaded != "local" {
			t.Fatalf("after a bad download: %+v", r)
		}
	}
	// A rebuild keeps the copy even though its last update failed.
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(cfg(), inConfig) {
		t.Fatal("a failed update made the config fall back to the empty stand-in")
	}

	// The list's token appears nowhere: API, errors, events.
	mu.Lock()
	delete(files, "/sub/SECRETTOKEN123/ads.list")
	mu.Unlock()
	res, _ = s.UpdateRuleSets(ctx, api.RuleSetUpdate{Names: []string{"Ads"}})
	if res.Results[0].Error == "" {
		t.Fatal("a missing list did not fail")
	}
	var seen []string
	for _, r := range s.RuleSets().RuleSets {
		seen = append(seen, r.Source, r.Error)
	}
	for _, it := range res.Results {
		seen = append(seen, it.Error)
	}
	for _, e := range s.Events(0).Events {
		seen = append(seen, e.Text)
	}
	if all := strings.Join(seen, "\n"); strings.Contains(all, "SECRETTOKEN123") || strings.Contains(all, "abcdef123456") {
		t.Fatalf("a token leaked:\n%s", all)
	}

	// Unknown names are refused.
	if _, err := s.UpdateRuleSets(ctx, api.RuleSetUpdate{Names: []string{"nope"}}); err == nil {
		t.Fatal("an unknown rule set was accepted")
	}
}

func TestSourceURL(t *testing.T) {
	// Only scheme and host: a path, even what looks like a file name, may
	// be the token (/link/<token>.yaml).
	for in, want := range map[string]string{
		"https://raw.githubusercontent.com/SagerNet/sing-geoip/rule-set/geoip-cn.srs": "https://raw.githubusercontent.com/…",
		"https://example.com/link/AbCdEf123456.yaml":                                  "https://example.com/…",
		"https://user:pass@example.com:8443/a/b/c.yaml?token=x":                       "https://example.com:8443/…",
		"not a url": "…",
	} {
		if got := sourceURL(in); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

// Updates running at once (background, Update all, the older rule list
// update) never leave a partly written copy where the core can load it.
func TestStoreRuleListConcurrent(t *testing.T) {
	s, err := New(Config{Home: t.TempDir(), Core: fakeCore{on: new(bool)}, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	versions := map[string]bool{}
	var datas [][]byte
	for i := 0; i < 6; i++ {
		d := bytes.Repeat([]byte{byte('a' + i)}, 256<<10)
		datas = append(datas, d)
		versions[string(d)] = true
	}
	f := ruleListFile(s.ruleListBase("Ads"), "source")
	stop := make(chan struct{})
	var bad error
	var rd sync.WaitGroup
	rd.Add(1)
	go func() {
		defer rd.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			if b, err := os.ReadFile(f); err == nil && !versions[string(b)] {
				bad = fmt.Errorf("read a partial copy (%d bytes)", len(b))
				return
			}
			// Like the core, which reads it once a change is seen (Windows
			// cannot replace a file while it is open: the rename retries).
			time.Sleep(time.Millisecond)
		}
	}()
	var wg sync.WaitGroup
	for round := 0; round < 5; round++ {
		for _, d := range datas {
			wg.Add(1)
			go func(d []byte) {
				defer wg.Done()
				if _, err := s.storeRuleList("Ads", &ruleset.List{Kind: "domain", Format: "source", Data: d}); err != nil {
					t.Error(err)
				}
			}(d)
		}
		wg.Wait()
	}
	close(stop)
	rd.Wait()
	if bad != nil {
		t.Fatal(bad)
	}
	left, _ := filepath.Glob(filepath.Join(filepath.Dir(f), "*.tmp"))
	if len(left) > 0 {
		t.Fatalf("temporary files left: %v", left)
	}
}

// A download over https is not followed to plain http.
func TestDownloadRefusesDowngrade(t *testing.T) {
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("DOMAIN,x.example\n")) }))
	defer plain.Close()
	tls := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, plain.URL+"/list", http.StatusFound)
	}))
	defer tls.Close()
	resp, err := noDowngrade(tls.Client()).Get(tls.URL + "/list")
	if err == nil {
		resp.Body.Close()
		t.Fatal("followed a redirect from https to http")
	}
	if !strings.Contains(err.Error(), "not https") {
		t.Fatalf("error: %v", err)
	}
	// http to http still follows.
	resp, err = noDowngrade(plain.Client()).Get(plain.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
}

// An update a named DNS policy cannot use (say, upstream added an IP rule)
// keeps the previous copy and the running core, rather than suspending it
// and leaving a copy on disk that fails the next start.
func TestNamedDNSRuleSetRejectedUpdateKeepsCopyAndCore(t *testing.T) {
	var version atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/fixture.list" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprintf(w, "DOMAIN-SUFFIX,office%d.test\n", version.Load())
	}))
	defer srv.Close()
	c := &namedTestCore{}
	s, err := New(Config{Home: t.TempDir(), Core: c, SystemProxy: nopProxy{}, HTTPClient: &http.Client{Transport: toServer{srv}}})
	if err != nil {
		t.Fatal(err)
	}
	p := s.prof.Clone()
	p.Rules = []string{"MATCH,DIRECT"}
	p.RuleSets = []profile.RuleSet{{Name: "Office", URL: "https://fixture.test/fixture.list", Format: profile.RuleSetList}}
	b, _ := p.Marshal()
	if _, err := s.PutProfile(api.Profile{YAML: string(b)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateRuleLists(t.Context(), []string{"Office"}); err != nil {
		t.Fatal(err)
	}
	p = s.prof.Clone()
	p.DNS.Servers = []profile.DNSServer{{Name: "work", URL: "https://192.0.2.1", Via: "REJECT"}}
	p.DNS.Policy = []profile.DNSPolicy{{Match: "RULE-SET:Office", Resolver: "work"}}
	b, _ = p.Marshal()
	if _, err := s.PutProfile(api.Profile{YAML: string(b)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}

	for _, update := range []func() (bool, string, error){
		func() (bool, string, error) {
			rows, err := s.UpdateRuleLists(t.Context(), []string{"Office"})
			if len(rows) != 1 {
				return false, "", err
			}
			return rows[0].Changed, rows[0].Error, err
		},
		func() (bool, string, error) {
			out, err := s.UpdateRuleSets(t.Context(), api.RuleSetUpdate{Names: []string{"Office"}})
			if len(out.Results) != 1 {
				return false, "", err
			}
			return out.Results[0].Changed, out.Results[0].Error, err
		},
	} {
		// The configuration builds, but not with the candidate copy.
		c.check = func(cfg []byte) error {
			if strings.Contains(string(cfg), ".candidates") {
				return errors.New("fixture: DNS policy rule set must contain only domain matches")
			}
			return nil
		}
		version.Add(1)
		starts := c.starts
		changed, rowErr, err := update()
		if err != nil || changed || !strings.Contains(rowErr, "previous copy is kept") ||
			c.starts != starts || !c.running || s.dnsReloadSuspended {
			t.Fatalf("rejected update replaced the copy or suspended the core: changed=%v row=%q err=%v suspended=%v", changed, rowErr, err, s.dnsReloadSuspended)
		}
		// The previous copy was kept: the same download is new again.
		c.check = nil
		changed, _, err = update()
		if err != nil || !changed || c.starts != starts+1 {
			t.Fatalf("previous copy was not kept: changed=%v err=%v", changed, err)
		}
	}
}

// readableCopy is a stored rule-set copy as text, decoding a binary one.
func readableCopy(b []byte) string {
	if !bytes.HasPrefix(b, []byte("SRS")) {
		return string(b)
	}
	rules, err := srsread.Read(b)
	if err != nil {
		return err.Error()
	}
	return fmt.Sprint(rules)
}

// A downloaded copy of a set a named DNS policy uses is checked as a
// candidate file of its own: while it is checked, and after it fails,
// readers see only the stored copy and its metadata; the error names no
// resolver URL; and whether the set is bound is decided after the
// download, from the profile then in force.
func TestNamedDNSRuleSetCandidateCheckedBeforePublishing(t *testing.T) {
	const secretURL = "https://192.0.2.1/fixture-secret-doh-path"
	var version atomic.Int32
	var bind atomic.Pointer[func()]
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/fixture.list" {
			http.NotFound(w, r)
			return
		}
		if f := bind.Swap(nil); f != nil {
			(*f)() // the profile changes while the copy downloads
		}
		// A sing-box source rule set, stored as binary: readableCopy reads
		// the copies back.
		fmt.Fprintf(w, `{"version":2,"rules":[{"domain_suffix":["office%d.test"]}]}`, version.Load())
	}))
	defer srv.Close()
	c := &namedTestCore{}
	s, err := New(Config{Home: t.TempDir(), Core: c, SystemProxy: nopProxy{}, HTTPClient: &http.Client{Transport: toServer{srv}}})
	if err != nil {
		t.Fatal(err)
	}
	clock := &testClock{now: time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local)}
	s.clock = clock.Now
	candidateChecks := 0
	var observed []string
	stored := func() (string, ruleListMeta) {
		m := s.ruleListMeta("Office")
		b, _ := os.ReadFile(ruleListFile(s.ruleListBase("Office"), m.Format))
		return readableCopy(b), m
	}
	failCandidate := false
	c.check = func(cfg []byte) error {
		if !strings.Contains(string(cfg), ".candidates") {
			return nil
		}
		// Called with s.mu held: read files only, never the locked API.
		candidateChecks++
		copyNow, meta := stored()
		names, _ := os.ReadDir(s.ruleListCandidateDir())
		var candidate []byte
		if len(names) == 1 {
			candidate, _ = os.ReadFile(filepath.Join(s.ruleListCandidateDir(), names[0].Name()))
		}
		observed = append(observed, fmt.Sprintf("%s|%s|%s", copyNow, meta.Format, readableCopy(candidate)))
		if failCandidate {
			return fmt.Errorf("fixture: cannot use %s: DNS policy rule set must contain only domain matches", secretURL)
		}
		return nil
	}
	unbound := s.prof.Clone()
	unbound.Rules = []string{"MATCH,DIRECT"}
	unbound.RuleSets = []profile.RuleSet{{Name: "Office", URL: "https://fixture.test/fixture.list", Format: profile.RuleSetList}}
	unbound.DNS.Servers = []profile.DNSServer{{Name: "work", URL: secretURL, Via: "REJECT"}}
	unbound.DNS.Policy = []profile.DNSPolicy{{Match: "work.test", Resolver: "work"}}
	bound := unbound.Clone()
	bound.DNS.Policy = []profile.DNSPolicy{{Match: "RULE-SET:Office", Resolver: "work"}}
	put := func(p *profile.Profile) error {
		b, _ := p.Marshal()
		_, err := s.PutProfile(api.Profile{YAML: string(b)})
		return err
	}
	if err := put(unbound); err != nil {
		t.Fatal(err)
	}
	// Not bound: stored without a candidate check, as before.
	if _, err := s.UpdateRuleLists(t.Context(), []string{"Office"}); err != nil || candidateChecks != 0 {
		t.Fatalf("unbound download: err=%v candidate checks=%d", err, candidateChecks)
	}
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}

	for _, update := range []func() (bool, string, error){
		func() (bool, string, error) {
			rows, err := s.UpdateRuleLists(t.Context(), []string{"Office"})
			if len(rows) != 1 {
				return false, "", err
			}
			return rows[0].Changed, rows[0].Error, err
		},
		func() (bool, string, error) {
			out, err := s.UpdateRuleSets(t.Context(), api.RuleSetUpdate{Names: []string{"Office"}})
			if len(out.Results) != 1 {
				return false, "", err
			}
			return out.Results[0].Changed, out.Results[0].Error, err
		},
	} {
		if err := put(unbound); err != nil {
			t.Fatal(err)
		}
		before, beforeMeta := stored()
		var bindErr error
		starts := -1
		bindFn := func() {
			bindErr = put(bound)
			starts = c.starts // after the reload binding made
		}
		bind.Store(&bindFn)
		version.Add(1)
		want := fmt.Sprintf("office%d.test", version.Load())
		candidateChecks, observed, failCandidate = 0, nil, true
		changed, rowErr, err := update()
		if bindErr != nil || starts < 0 {
			t.Fatalf("binding during the download: %v", bindErr)
		}
		after, afterMeta := stored()
		names, _ := os.ReadDir(s.ruleListCandidateDir())
		// During the check: the stored copy and metadata as before, and the
		// downloaded copy only in the candidate file.
		if candidateChecks != 1 || len(observed) != 1 || !strings.HasPrefix(observed[0], before+"|"+beforeMeta.Format+"|") ||
			strings.Contains(before, want) || !strings.Contains(strings.TrimPrefix(observed[0], before), want) {
			t.Fatalf("the set bound during the download was not checked as a candidate: %d %q", candidateChecks, observed)
		}
		if err != nil || changed || !strings.Contains(rowErr, "previous copy is kept") ||
			strings.Contains(rowErr, "fixture-secret-doh-path") || strings.Contains(rowErr, secretURL) ||
			after != before || afterMeta.Format != beforeMeta.Format || afterMeta.Rules != beforeMeta.Rules || len(names) != 0 ||
			c.starts != starts || !c.running || s.dnsReloadSuspended {
			t.Fatalf("rejected candidate: changed=%v row=%q err=%v kept=%v candidates=%d suspended=%v",
				changed, rowErr, err, after == before, len(names), s.dnsReloadSuspended)
		}
		if strings.Contains(s.Status().LastError, "fixture-secret-doh-path") {
			t.Fatal("status disclosed the resolver URL")
		}
		// A copy that checks out is published, and the core reloads once.
		candidateChecks, observed, failCandidate = 0, nil, false
		changed, rowErr, err = update()
		published, _ := stored()
		if err != nil || !changed || rowErr != "" || candidateChecks != 1 || !strings.Contains(published, want) || c.starts != starts+1 {
			t.Fatalf("checked candidate not published: changed=%v row=%q err=%v checks=%d starts=%d/%d", changed, rowErr, err, candidateChecks, c.starts, starts)
		}
	}

	// A candidate check changes no state: a temporary rule that has run out
	// but whose tick has not come yet stays for expireTemp, which then
	// reloads the core without it.
	ch, err := s.RouteSite(api.SiteRouteRequest{Domain: "ending.example.com", Via: "direct", Temporary: api.Temporary{For: "1h"}})
	if err != nil || ch.TemporaryRule == nil || !strings.Contains(lastConfig(c), "ending.example.com") {
		t.Fatalf("temporary rule: %v", err)
	}
	clock.Add(time.Hour)
	layers := func() int {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.st.Layers)
	}
	version.Add(1)
	starts := c.starts
	candidateChecks, observed, failCandidate = 0, nil, true
	if _, rowErr, err := (func() (bool, string, error) {
		rows, err := s.UpdateRuleLists(t.Context(), []string{"Office"})
		if len(rows) != 1 {
			return false, "", err
		}
		return rows[0].Changed, rows[0].Error, err
	})(); err != nil || candidateChecks != 1 || !strings.Contains(rowErr, "previous copy is kept") {
		t.Fatalf("fixture: candidate not rejected: %q %v", rowErr, err)
	}
	if layers() != 1 || c.starts != starts {
		t.Fatalf("the candidate check removed the ended layer (%d left) or reloaded", layers())
	}
	if saved, _ := os.ReadFile(s.statePath()); !strings.Contains(string(saved), "ending.example.com") {
		t.Fatal("the candidate check saved the state without the ended layer")
	}
	s.tempTick()
	if layers() != 0 || c.starts != starts+1 || strings.Contains(lastConfig(c), "ending.example.com") {
		t.Fatalf("the next tick did not end the layer and reload: %d layers, starts %d/%d", layers(), c.starts, starts)
	}
}

// A copy in another format is a new copy even when a file of that format
// with the same bytes is already there (an old, unused one): it is checked
// before use, and once it checks out it is reported changed, so the frozen
// set reloads.
func TestNamedDNSRuleSetFormatSwitchIsChecked(t *testing.T) {
	if ruleset.CompileBinary == nil {
		t.Skip("this build stores rule lists as source only")
	}
	// A source download the binary form cannot take, so it is stored in the
	// other format.
	compile := rulematch.CompileSource
	rulematch.CompileSource = nil
	t.Cleanup(func() { rulematch.CompileSource = compile })
	srsBody, err := ruleset.CompileBinary(ruleset.Set{Rules: []ruleset.SetRule{{DomainSuffix: []string{"office.test"}}}})
	if err != nil {
		t.Fatal(err)
	}
	jsonBody := []byte(`{"version":2,"rules":[{"domain_suffix":["office.test"]}]}`)
	var serveJSON atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/fixture.list" {
			http.NotFound(w, r)
			return
		}
		if serveJSON.Load() {
			_, _ = w.Write(jsonBody)
			return
		}
		_, _ = w.Write(srsBody)
	}))
	defer srv.Close()
	c := &namedTestCore{}
	s, err := New(Config{Home: t.TempDir(), Core: c, SystemProxy: nopProxy{}, HTTPClient: &http.Client{Transport: toServer{srv}}})
	if err != nil {
		t.Fatal(err)
	}
	p := s.prof.Clone()
	p.Rules = []string{"MATCH,DIRECT"}
	p.RuleSets = []profile.RuleSet{{Name: "Office", URL: "https://fixture.test/fixture.list", Format: profile.RuleSetList}}
	p.DNS.Servers = []profile.DNSServer{{Name: "work", URL: "https://192.0.2.1", Via: "REJECT"}}
	p.DNS.Policy = []profile.DNSPolicy{{Match: "work.test", Resolver: "work"}}
	put := func(p *profile.Profile) {
		t.Helper()
		b, _ := p.Marshal()
		if _, err := s.PutProfile(api.Profile{YAML: string(b)}); err != nil {
			t.Fatal(err)
		}
	}
	put(p)
	if _, err := s.UpdateRuleLists(t.Context(), []string{"Office"}); err != nil || s.ruleListMeta("Office").Format != ruleset.FormatBinary {
		t.Fatalf("fixture: binary copy: %v", err)
	}
	// An old copy of the other format, with exactly the bytes served next.
	if err := os.WriteFile(ruleListFile(s.ruleListBase("Office"), ruleset.FormatSource), jsonBody, 0o600); err != nil {
		t.Fatal(err)
	}
	p = s.prof.Clone()
	p.DNS.Policy = []profile.DNSPolicy{{Match: "RULE-SET:Office", Resolver: "work"}}
	put(p)
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	checks, reject := 0, true
	c.check = func(cfg []byte) error {
		if !strings.Contains(string(cfg), ".candidates") {
			return nil
		}
		checks++
		if reject {
			return errors.New("fixture: DNS policy rule set must contain only domain matches")
		}
		return nil
	}
	serveJSON.Store(true)
	starts := c.starts
	update := func() api.RuleListUpdateResult {
		t.Helper()
		rows, err := s.UpdateRuleLists(t.Context(), []string{"Office"})
		if err != nil || len(rows) != 1 {
			t.Fatalf("update: %v", err)
		}
		return rows[0]
	}
	row := update()
	if checks != 1 || row.Changed || !strings.Contains(row.Error, "previous copy is kept") ||
		s.ruleListMeta("Office").Format != ruleset.FormatBinary || c.starts != starts {
		t.Fatalf("format switch not checked, or published when rejected: checks=%d %+v", checks, row)
	}
	reject = false
	row = update()
	if checks != 2 || !row.Changed || row.Error != "" || s.ruleListMeta("Office").Format != ruleset.FormatSource || c.starts != starts+1 {
		t.Fatalf("checked format switch not published and reloaded: checks=%d %+v starts %d/%d", checks, row, c.starts, starts)
	}
}

// A first start on a network where the rule data's host does not answer
// (a real server import hung on this): the core starts at once with empty
// stand-ins, the direct try gives up, and the data comes through Linker's
// own proxy, after which the core reloads with it once.
func TestRuleDataFirstStartFallsBackToTheProxy(t *testing.T) {
	// Direct: a host that accepts and never answers.
	hang := make(chan struct{})
	blocked := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-hang }))
	t.Cleanup(func() { close(hang); blocked.Close() })
	direct := &http.Client{Transport: &toServerVia{srv: blocked, rt: &http.Transport{ResponseHeaderTimeout: 200 * time.Millisecond}}}
	// Linker's own proxy (its listen address): serves the list.
	var proxied []string
	var pmu sync.Mutex
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pmu.Lock()
		proxied = append(proxied, r.URL.Host+r.URL.Path)
		pmu.Unlock()
		_, _ = w.Write([]byte("DOMAIN-SUFFIX,ads.example\n"))
	}))
	t.Cleanup(proxy.Close)

	home := t.TempDir()
	prof := "mode: rule\nlisten: " + strings.TrimPrefix(proxy.URL, "http://") + "\ndns: {direct: [system], remote: []}\n" +
		"rule_sets:\n  - {name: Ads, url: \"http://lists.example/ads.list\", format: list}\n" +
		"rules:\n  - RULE-SET,Ads,REJECT\n  - MATCH,DIRECT\n"
	if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(prof), 0o600); err != nil {
		t.Fatal(err)
	}
	var on bool
	var loads int
	var last []byte
	var cmu sync.Mutex
	s, err := New(Config{Home: home, Core: loadCore{fakeCore{on: &on}, &cmu, &loads, &last}, SystemProxy: nopProxy{}, HTTPClient: direct})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	cmu.Lock()
	cfg, n := string(last), loads
	cmu.Unlock()
	if n != 1 || !strings.Contains(cfg, `"type": "inline"`) {
		t.Fatalf("first start: %d loads\n%s", n, cfg)
	}
	// Start asks the background loop to fetch the data now.
	select {
	case <-s.ruleKick:
	default:
		t.Fatal("start did not ask for the missing rule data")
	}
	if rd := s.Status().RuleData; rd == nil || !slices.Equal(rd.Pending, []string{"Ads"}) {
		t.Fatalf("status before: %+v", rd)
	}

	s.fetchDueRuleSets(context.Background())
	pmu.Lock()
	got := slices.Clone(proxied)
	pmu.Unlock()
	if !slices.Equal(got, []string{"lists.example/ads.list"}) {
		t.Fatalf("through the proxy: %v", got)
	}
	cmu.Lock()
	n = loads
	cmu.Unlock()
	if n != 2 {
		t.Fatalf("loads after the first copy = %d, want 2", n)
	}
	for _, r := range s.RuleSets().RuleSets {
		if r.Name == "Ads" && (r.Loaded != "local" || r.Error != "") {
			t.Fatalf("Ads: %+v", r)
		}
	}
	if rd := s.Status().RuleData; rd != nil {
		t.Fatalf("status after: %+v", rd)
	}
}

// toServerVia is toServer with its own transport.
type toServerVia struct {
	srv *httptest.Server
	rt  http.RoundTripper
}

func (t *toServerVia) RoundTrip(r *http.Request) (*http.Response, error) {
	u, _ := url.Parse(t.srv.URL)
	r2 := r.Clone(r.Context())
	r2.URL.Scheme, r2.URL.Host, r2.Host = u.Scheme, u.Host, r.URL.Host
	return t.rt.RoundTrip(r2)
}

// Without a client of its own, the daemon's direct downloads give up on a
// server that never answers after 20 seconds.
func TestDefaultDownloadClientTimesOut(t *testing.T) {
	s, err := New(Config{Home: t.TempDir(), Core: fakeCore{on: new(bool)}, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	tr, ok := s.http.Transport.(*http.Transport)
	if !ok || tr.ResponseHeaderTimeout != 20*time.Second || tr.TLSHandshakeTimeout == 0 {
		t.Fatalf("default transport: %#v", s.http.Transport)
	}
}
