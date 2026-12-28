package daemon

import (
	"bytes"
	"context"
	"encoding/json"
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
	_ "github.com/chenhg5/linker/internal/core/singbox"         // stores lists in the binary form
	_ "github.com/chenhg5/linker/internal/core/singbox/srsread" // reads them back to compare
	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/ruleset"
)

// checkedList is a daemon with one rule list, L (updated every 12 hours),
// whose core runs in the Linker Helper, where new contents reload it.
type checkedList struct {
	*Service
	t     *testing.T
	loads int
	mu    sync.Mutex
	body  string // what every address answers; "" is a 500
}

const checkedListURL = "https://lists.example/s3cret-t0ken-in-path/l.list?key=s3cretkey"

func newCheckedList(t *testing.T, body string) *checkedList {
	t.Helper()
	c := &checkedList{t: t, body: body}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.body == "" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write([]byte(c.body))
	}))
	t.Cleanup(srv.Close)
	home := t.TempDir()
	prof := "mode: rule\nlisten: 127.0.0.1:27995\ndns: {direct: [system], remote: []}\n" +
		"rule_sets:\n  - {name: L, url: \"" + checkedListURL + "\", format: list, interval: 12h}\n" +
		"rules:\n  - RULE-SET,L,REJECT\n  - MATCH,DIRECT\n"
	if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(prof), 0o600); err != nil {
		t.Fatal(err)
	}
	var on bool
	var last []byte
	var cmu sync.Mutex
	remote := true
	s, err := New(Config{Home: home, Core: loadHelperCore{loadCore{fakeCore{on: &on}, &cmu, &c.loads, &last}, &remote}, SystemProxy: nopProxy{},
		HTTPClient: &http.Client{Transport: toServer{srv}}})
	if err != nil {
		t.Fatal(err)
	}
	c.Service = s
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	if msg := c.update("lists"); msg != "" {
		t.Fatalf("first copy: %s", msg)
	}
	return c
}

func (c *checkedList) serve(body string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.body = body
}

// update runs one update the given way and returns the list's error. All
// ways must report the same one.
func (c *checkedList) update(way string) string {
	c.t.Helper()
	ctx := context.Background()
	var msg string
	switch way {
	case "lists": // POST /v1/rulelists/update, linker rulelist update
		res, err := c.UpdateRuleLists(ctx, nil)
		if err != nil || len(res) != 1 {
			c.t.Fatalf("update: %+v, %v", res, err)
		}
		msg = res[0].Error
	case "sets": // POST /v1/rulesets/update, Update all
		res, err := c.UpdateRuleSets(ctx, api.RuleSetUpdate{})
		if err != nil || len(res.Results) != 1 {
			c.t.Fatalf("update: %+v, %v", res, err)
		}
		msg = res.Results[0].Error
	case "background":
		c.age(12*time.Hour, 0)
		c.fetchDueRuleSets(ctx)
		if m := c.ruleListMeta("L"); time.Since(m.TriedAt) > time.Minute {
			c.t.Fatal("the background update did not try the list")
		}
		msg = c.ruleListMeta("L").Error
	}
	if m := c.ruleListMeta("L"); m.Error != msg {
		c.t.Fatalf("recorded %q, reported %q", m.Error, msg)
	}
	return msg
}

// age makes the copy and the last try that much older.
func (c *checkedList) age(updated, tried time.Duration) {
	m := c.ruleListMeta("L")
	m.UpdatedAt, m.TriedAt = m.UpdatedAt.Add(-updated), m.TriedAt.Add(-tried)
	c.saveRuleListMeta("L", m)
}

func (c *checkedList) copy() []byte {
	c.t.Helper()
	b, err := os.ReadFile(c.ruleSetFiles(c.prof)["L"].Path)
	if err != nil {
		c.t.Fatal(err)
	}
	return b
}

// suffixes are n rules named after prefix.
func suffixes(prefix string, n int) string {
	var b strings.Builder
	for i := range n {
		fmt.Fprintf(&b, "DOMAIN-SUFFIX,%s%d.example\n", prefix, i)
	}
	return b.String()
}

const webPage = "\n\n<!DOCTYPE html>\n<html>\n<div>\n<span>a,b</span>\nDOMAIN,page.example\n</html>\n"

// An update that does not look like the list it should be keeps the copy
// from before, whichever way it was started.
func TestRuleListUpdateHeldBack(t *testing.T) {
	base := suffixes("a", 40)
	const ranges = "IP-CIDR,1.2.2.0/24\nIP-CIDR,1.2.3.0/24\nIP-CIDR,9.9.9.0/24\n"
	yaml := func(lines string) string {
		var b strings.Builder
		b.WriteString("payload:\n")
		for line := range strings.Lines(lines) {
			fmt.Fprintf(&b, "  - '%s'\n", strings.TrimSpace(line))
		}
		return b.String()
	}
	for _, c := range []struct{ name, old, next, held string }{
		{"web page", base, webPage, heldWebPage},
		{"web page after a BOM", base, "\xef\xbb\xbf" + webPage, heldWebPage},
		{"web page for a list of one", "DOMAIN,a.example\n", webPage, heldWebPage},
		{"half kept", base, suffixes("a", 20), ""},
		{"less than half kept", base, suffixes("a", 19), heldShrunk},
		{"less than half kept, as many new", base, suffixes("a", 19) + suffixes("n", 300), heldShrunk},
		{"sing-box source", base, `{"version":2,"rules":[{"domain":["a1.example"]}]}`, heldShrunk},
		{"short list rewritten", suffixes("a", 9), suffixes("b", 9), ""},
		{"error text", suffixes("a", 3), "404:NotFound\n", heldEmpty},
		{"grown", base, base + suffixes("n", 500), ""},
		{"folded under one suffix", base, "DOMAIN-SUFFIX,example\n", ""},
		{"IP-ASN and a range lost", base + ranges, base + "IP-CIDR,1.2.2.0/23\nIP-ASN,64500,no-resolve\n", heldIPASN},
		{"IP-ASN and a range lost, YAML", base + ranges, yaml(base + "IP-CIDR,1.2.2.0/23\nIP-ASN,64500\n"), heldIPASN},
		{"IP-ASN, ranges merged", base + ranges, base + "IP-CIDR,1.2.2.0/23\nIP-CIDR,9.9.9.0/24\nIP-ASN,64500\nDOMAIN,new.example\n", ""},
		{"range lost without IP-ASN", base + ranges, base, ""},
		{"range lost, IP-ASN in a comment", base + ranges, base + "# IP-ASN,64500\n", ""},
		{"process rules only", suffixes("a", 3), "PROCESS-NAME,curl\n", ""},
	} {
		for _, way := range []string{"lists", "sets", "background"} {
			t.Run(c.name+"/"+way, func(t *testing.T) {
				l := newCheckedList(t, c.old)
				before, was, loads := l.copy(), l.ruleListMeta("L"), l.loads
				l.serve(c.next)
				msg := l.update(way)
				m := l.ruleListMeta("L")
				if m.Held != c.held || (msg != "") != (c.held != "") {
					t.Fatalf("held %q (%s), want %q", m.Held, msg, c.held)
				}
				if c.held == "" {
					if bytes.Equal(l.copy(), before) || l.loads != loads+1 {
						t.Fatalf("not updated: %d reloads", l.loads-loads)
					}
					return
				}
				if !bytes.Equal(l.copy(), before) || m.Format != was.Format || m.Rules != was.Rules || m.Source != was.Source {
					t.Fatalf("the copy changed: %+v, was %+v", m, was)
				}
				if way == "background" { // which made the copy look 12 hours older
					was.UpdatedAt = was.UpdatedAt.Add(-12 * time.Hour)
				}
				if !m.UpdatedAt.Equal(was.UpdatedAt) || l.loads != loads {
					t.Fatalf("updated %v, was %v; %d reloads", m.UpdatedAt, was.UpdatedAt, l.loads-loads)
				}

				// The background tries again after the list's interval, not
				// every ten minutes.
				l.age(48*time.Hour, 11*time.Hour)
				if slices.Contains(l.dueRuleSets(), "L") {
					t.Fatal("due again before its interval")
				}
				l.age(0, time.Hour)
				if !slices.Contains(l.dueRuleSets(), "L") {
					t.Fatal("not due after its interval")
				}
				// Asked for, it tries at any time.
				if again := l.update("sets"); again != msg {
					t.Fatalf("second try: %q, was %q", again, msg)
				}
				l.serve(c.old + "DOMAIN,new.example\n")
				if msg := l.update("sets"); msg != "" {
					t.Fatalf("the list is back: %s", msg)
				}
				if m := l.ruleListMeta("L"); m.Held != "" || m.Error != "" || bytes.Equal(l.copy(), before) || l.loads != loads+1 {
					t.Fatalf("after it is back: %+v, %d reloads", m, l.loads-loads)
				}
			})
		}
	}
}

// A failed download after a held back update is an ordinary failure again:
// ten minutes.
func TestRuleListHeldThenUnreachable(t *testing.T) {
	l := newCheckedList(t, suffixes("a", 40))
	l.serve(webPage)
	l.update("lists")
	l.serve("")
	if msg := l.update("lists"); msg == "" || l.ruleListMeta("L").Held != "" {
		t.Fatalf("%q, %+v", msg, l.ruleListMeta("L"))
	}
	l.age(48*time.Hour, 9*time.Minute)
	if slices.Contains(l.dueRuleSets(), "L") {
		t.Fatal("due after nine minutes")
	}
	l.age(0, time.Minute)
	if !slices.Contains(l.dueRuleSets(), "L") {
		t.Fatal("not due after ten minutes")
	}
}

// A list from another address is not measured against the copy of the old
// one, but still has to be a list.
func TestRuleListNewAddress(t *testing.T) {
	l := newCheckedList(t, suffixes("a", 40))
	l.prof.RuleSets[0].URL = "https://lists.example/other.list"
	l.serve(webPage)
	if l.update("lists"); l.ruleListMeta("L").Held != heldWebPage {
		t.Fatalf("a web page: %+v", l.ruleListMeta("L"))
	}
	l.serve(suffixes("b", 40))
	if msg := l.update("lists"); msg != "" {
		t.Fatalf("a new address: %s", msg)
	}
	// From here on it is the address the copy came from.
	l.serve(suffixes("c", 40))
	if l.update("lists"); l.ruleListMeta("L").Held != heldShrunk {
		t.Fatalf("the same address: %+v", l.ruleListMeta("L"))
	}
}

// A copy that cannot be read is replaced rather than kept forever, and an
// update that cannot be read does not replace a good one.
func TestRuleListUnreadableCopy(t *testing.T) {
	l := newCheckedList(t, suffixes("a", 40))
	good := l.copy()
	l.serve(`{"version":2,"rules":[{"domain":5}]}`)
	if msg := l.update("lists"); msg == "" || !bytes.Equal(l.copy(), good) || l.ruleListMeta("L").Held != "" {
		t.Fatalf("an unreadable update: %q", msg)
	}
	if err := os.WriteFile(l.ruleSetFiles(l.prof)["L"].Path, good[:len(good)/2], 0o600); err != nil {
		t.Fatal(err)
	}
	l.serve(suffixes("b", 40))
	if msg := l.update("lists"); msg != "" {
		t.Fatalf("a damaged copy: %s", msg)
	}
}

// IP-ASN data is checked by its own format: it is neither compared nor held
// back, and a failure is retried as before.
func TestASNDataIsNotCompared(t *testing.T) {
	l := newCheckedList(t, suffixes("a", 40))
	l.prof.RuleSets = nil
	l.prof.Rules = []string{"IP-ASN,64500,DIRECT", "MATCH,DIRECT"}
	key := profile.ASNRuleSetName("64500")
	var ips []string
	for i := range 20 {
		ips = append(ips, fmt.Sprintf(`"10.%d.0.0/16"`, i*2))
	}
	for _, body := range []string{strings.Join(ips, ","), `"192.0.2.0/24"`} {
		l.serve(`{"version":2,"rules":[{"ip_cidr":[` + body + `]}]}`)
		if res, err := l.UpdateRuleLists(t.Context(), nil); err != nil || len(res) != 1 || res[0].Error != "" || !res[0].Changed {
			t.Fatalf("%+v, %v", res, err)
		}
	}
	l.serve(webPage)
	if _, err := l.UpdateRuleLists(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	m := l.ruleListMeta(key)
	if m.Error == "" || m.Held != "" || m.Source != "" {
		t.Fatalf("%+v", m)
	}
	m.UpdatedAt, m.TriedAt = m.UpdatedAt.Add(-48*time.Hour), m.TriedAt.Add(-10*time.Minute)
	l.saveRuleListMeta(key, m)
	if !slices.Contains(l.dueRuleSets(), key) {
		t.Fatal("not due after ten minutes")
	}
}

// Subscribing refuses what is not a list, says what to do about a GitHub
// page, and leaves nothing behind.
func TestAddRuleListRefusesWhatIsNoList(t *testing.T) {
	l := newCheckedList(t, suffixes("a", 40))
	files := func() int {
		all, _ := filepath.Glob(filepath.Join(l.home, "rulesets", "*"))
		return len(all)
	}
	before := files()
	for _, c := range []struct {
		url, body, want string
		raw             bool
	}{
		{"https://lists.example/x.list", webPage, "web page", false},
		{"https://github.com/u/r/blob/main/x.list", webPage, "web page", true},
		{"https://GitHub.com/u/r/blob/s3cret-t0ken-in-path/x.list?token=s3cretkey", webPage, "web page", true},
		{"https://lists.example/blob/x.list", webPage, "web page", false},
		{"https://lists.example/x.list", "404:NotFound\n", "no rule that can match", false},
	} {
		for _, dry := range []bool{true, false} {
			l.serve(c.body)
			_, err := l.AddRuleList(t.Context(), api.RuleListAdd{URL: c.url, Name: "New", Via: "off", DryRun: dry})
			if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "Raw address") != c.raw || strings.Contains(err.Error(), "s3cret") {
				t.Errorf("%s (dry run %v): %v", c.url, dry, err)
			}
		}
	}
	if len(l.prof.RuleSets) != 1 || files() != before {
		t.Fatalf("left behind: %+v, %d files, was %d", l.prof.RuleSets, files(), before)
	}
	// Lists that only have rules by app or port are lists.
	l.serve("PROCESS-NAME,curl\n")
	if _, err := l.AddRuleList(t.Context(), api.RuleListAdd{URL: "https://lists.example/x.list", Name: "New", Via: "off"}); err != nil {
		t.Fatal(err)
	}
	if m := l.ruleListMeta("New"); m.Source != ruleListSource("https://lists.example/x.list") {
		t.Fatalf("%+v", m)
	}
}

// The reason shows up in the API and the event log, the address does not,
// nor in the file that remembers where a copy came from.
func TestRuleListHeldHidesAddress(t *testing.T) {
	l := newCheckedList(t, suffixes("a", 40))
	l.prof.RuleSets[0].URL = "https://github.com/s3cret-t0ken-in-path/r/blob/main/l.list?key=s3cretkey"
	for _, body := range []string{webPage, suffixes("b", 40), suffixes("c", 40)} {
		l.serve(body)
		l.update("lists")
		l.update("sets")
		var seen bytes.Buffer
		for _, v := range []any{l.RuleSets(), l.Events(0)} {
			b, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			seen.Write(b)
		}
		meta, err := os.ReadFile(l.ruleListBase("L") + ".meta.json")
		if err != nil {
			t.Fatal(err)
		}
		seen.Write(meta)
		if strings.Contains(seen.String(), "s3cret") {
			t.Fatalf("the address shows: %s", seen.String())
		}
		if msg := l.ruleListMeta("L").Error; msg != "" && strings.Count(seen.String(), msg) < 4 { // rule sets, two events, metadata
			t.Fatalf("%q is missing in %s", msg, seen.String())
		}
	}
}

// Copies from an earlier Linker get the address the profile has now at
// start: their age and interval stay, and so does an address noted before.
func TestNoteStoredRuleListSources(t *testing.T) {
	s := siteService(t)
	const old, now = "https://lists.example/old.list", "https://lists.example/now.list"
	s.prof.RuleSets = []profile.RuleSet{
		{Name: "earlier", URL: now, Format: profile.RuleSetList, Interval: "876000h"},
		{Name: "moved", URL: now, Format: profile.RuleSetList},
		{Name: "waiting", URL: now, Format: profile.RuleSetList},
	}
	at := time.Now().Add(-30 * 24 * time.Hour).UTC()
	putCopy(t, s, "earlier", ruleset.FormatSource, []byte(`{"version":2,"rules":[{"domain":"a.example"}]}`))
	s.saveRuleListMeta("earlier", ruleListMeta{Kind: "surge", Format: ruleset.FormatSource, Rules: 1, UpdatedAt: at, TriedAt: at})
	putCopy(t, s, "moved", ruleset.FormatSource, []byte(`{"version":2,"rules":[{"domain":"a.example"}]}`))
	s.noteRuleListSource("moved", old)
	if err := s.prof.Save(s.profilePath()); err != nil {
		t.Fatal(err)
	}

	var on bool
	s, err := New(Config{Home: s.home, Core: fakeCore{on: &on}, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	if m := s.ruleListMeta("earlier"); m.Source != ruleListSource(now) || !m.UpdatedAt.Equal(at) || !m.TriedAt.Equal(at) || m.Rules != 1 || m.Kind != "surge" {
		t.Errorf("earlier: %+v", m)
	}
	if m := s.ruleListMeta("moved"); m.Source != ruleListSource(old) {
		t.Errorf("moved: %+v", m)
	}
	if _, err := os.Stat(s.ruleListBase("waiting") + ".meta.json"); !os.IsNotExist(err) {
		t.Errorf("a list without a copy got metadata: %v", err)
	}
	if s.prof.RuleSets[0].Interval != "876000h" || slices.Contains(s.dueRuleSets(), "earlier") {
		t.Errorf("the frozen list is due: %+v", s.prof.RuleSets[0])
	}
}
