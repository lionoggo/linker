package daemon

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
)

// trojanLine is a Clash proxy entry; port tells lines apart.
func trojanLine(name string, port int, password string) string {
	return fmt.Sprintf("  - {name: %s, type: trojan, server: 127.0.0.1, port: %d, password: %s, sni: example.com}\n", name, port, password)
}

// providerYAML is what a provider serves for a subscription: a whole Clash
// config with its lines inline. Clash Verge and the like keep this file as
// the "profile", so importing or migrating it copied the lines.
func providerYAML(names ...string) string {
	var b strings.Builder
	b.WriteString("proxies:\n")
	for i, n := range names {
		b.WriteString(trojanLine(n, 10443+i, "fixture"))
	}
	b.WriteString("proxy-groups:\n  - name: Proxy\n    type: select\n    proxies: [" + strings.Join(names, ", ") + "]\nrules:\n  - MATCH,Proxy\n")
	return b.String()
}

var dupLines = []string{"HK-1", "HK-2", "JP-1"}

// dupService has subscription Air serving dupLines.
func dupService(t *testing.T) *Service {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(providerYAML(dupLines...)))
	}))
	t.Cleanup(srv.Close)
	s, _ := newHistService(t)
	var req api.SubscriptionAdd
	req.Name, req.URL, req.Group, req.Update = "Air", srv.URL, "Proxy", true
	if _, err := s.AddSubscription(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	return s
}

// putBroken writes the profile Glenn has, however it came to be: the
// subscription's lines also in the profile, used by a group, a rule, a
// nickname and a chain; plus a line of his own, one that only looks like
// a subscription line (another password), and one restored without its
// password.
func putBroken(t *testing.T, s *Service) {
	t.Helper()
	cur := s.GetProfile(true)
	var b strings.Builder
	// The profile's own spelling of the lines (as an import writes them).
	line := func(name string, port int, password string) string {
		return fmt.Sprintf("  - {name: %s, type: trojan, server: 127.0.0.1, port: %d, password: %s, tls: {enabled: true, sni: example.com}}\n", name, port, password)
	}
	b.WriteString("proxies:\n")
	for i, n := range dupLines {
		b.WriteString(line(n, 10443+i, "fixture"))
	}
	b.WriteString(line("Own", 20443, "mine"))
	b.WriteString(line("Lookalike", 10443, "other"))
	b.WriteString("  - {name: Restored, type: trojan, server: 127.0.0.1, port: 10444, tls: {enabled: true, sni: example.com}, missing_credentials: true}\n")
	b.WriteString(subscriptionsBlock(t, cur.YAML))
	b.WriteString(`groups:
  - name: Proxy
    type: select
    proxies: [HK-1, HK-2, JP-1, Own, Lookalike]
    use: [Air]
  - name: Streaming
    type: select
    proxies: [JP-1, Own]
rules:
  - DOMAIN-SUFFIX,example.org,HK-2
  - MATCH,Proxy
nicknames:
  HK-1: Hong Kong fast
via:
  Own: HK-1
`)
	if _, err := s.PutProfile(api.Profile{YAML: b.String(), Revision: cur.Revision}); err != nil {
		t.Fatalf("%v\n%s", err, b.String())
	}
}

// subscriptionsBlock copies the subscriptions section of a profile.
func subscriptionsBlock(t *testing.T, y string) string {
	t.Helper()
	i := strings.Index(y, "subscriptions:")
	if i < 0 {
		t.Fatalf("no subscriptions in\n%s", y)
	}
	rest := y[i:]
	end := len(rest)
	for j := 1; j < len(rest); j++ {
		if rest[j-1] == '\n' && rest[j] != ' ' && rest[j] != '-' {
			end = j
			break
		}
	}
	return rest[:end]
}

func nodesBySource(t *testing.T, s *Service) (map[string][]string, map[string]api.NodeInfo) {
	t.Helper()
	list, err := s.Nodes(false)
	if err != nil {
		t.Fatal(err)
	}
	from := map[string][]string{}
	by := map[string]api.NodeInfo{}
	for _, n := range list.Nodes {
		from[n.Source] = append(from[n.Source], n.Name)
		by[n.Name] = n
	}
	return from, by
}

// An existing profile with copies: found by content alone, and listed.
func TestDuplicateLinesFound(t *testing.T) {
	s := dupService(t)
	putBroken(t, s)
	from, by := nodesBySource(t, s)
	if !slices.Equal(from["profile"], []string{"HK-1", "HK-2", "JP-1", "Own", "Lookalike", "Restored"}) ||
		!slices.Equal(from["subscription:Air"], []string{"Air/HK-1", "Air/HK-2", "Air/JP-1"}) {
		t.Fatalf("by source: %v", from)
	}
	for _, n := range dupLines {
		if got := by[n]; got.SameAs != "Air/"+n || got.SameAsSubscription != "Air" {
			t.Errorf("%s: same_as %q in %q", n, got.SameAs, got.SameAsSubscription)
		}
	}
	for _, n := range []string{"Own", "Lookalike", "Restored", "Air/HK-1"} {
		if by[n].SameAs != "" {
			t.Errorf("%s marked the same as %s", n, by[n].SameAs)
		}
	}
	d, err := s.DuplicateLines()
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Lines) != 3 || d.Lines[0].Name != "HK-1" || d.Lines[0].Subscription != "Air" || d.Lines[0].Twin != "Air/HK-1" {
		t.Fatalf("duplicates: %+v", d.Lines)
	}
}

// Removing the copies: every reference follows to the subscription's line
// (which gets the plain name back), nothing else changes, and Undo brings
// the profile back.
func TestRemoveDuplicateLines(t *testing.T) {
	s := dupService(t)
	putBroken(t, s)
	if _, err := s.Select(api.SelectRequest{Group: "Proxy", Member: "Air/JP-1"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Select(api.SelectRequest{Group: "Streaming", Member: "JP-1"}); err != nil {
		t.Fatal(err)
	}
	before := s.GetProfile(true)

	dry, err := s.RemoveDuplicateLines(api.DuplicateRemove{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if now := s.GetProfile(true); now.YAML != before.YAML || len(dry.Lines) != 3 {
		t.Fatalf("dry run changed the profile or found %d", len(dry.Lines))
	}
	if got := dry.Lines[1].Refs; !slices.Equal(got, []string{"group Proxy", "rule DOMAIN-SUFFIX,example.org,HK-2"}) {
		t.Errorf("HK-2 refs: %v", got)
	}
	if got := dry.Lines[0].Refs; !slices.Equal(got, []string{"group Proxy", "nickname", "via of Own"}) {
		t.Errorf("HK-1 refs: %v", got)
	}

	res, err := s.RemoveDuplicateLines(api.DuplicateRemove{})
	if err != nil {
		t.Fatal(err)
	}
	if res.BackupID == "" || res.SummaryCode != api.SumLinesDeduped || res.SummaryArgs["count"] != "3" {
		t.Fatalf("change: backup %q summary %s %v", res.BackupID, res.SummaryCode, res.SummaryArgs)
	}
	for _, l := range res.Lines {
		if l.Twin != l.Name || l.Subscription != "Air" {
			t.Errorf("line %+v: want the plain name back", l)
		}
	}
	from, by := nodesBySource(t, s)
	if !slices.Equal(from["profile"], []string{"Own", "Lookalike", "Restored"}) || !slices.Equal(from["subscription:Air"], dupLines) {
		t.Fatalf("by source after: %v", from)
	}
	if by["Own"].Via != "HK-1" {
		t.Errorf("chain: Own via %q", by["Own"].Via)
	}
	p := s.prof
	if !slices.Equal(p.Groups[0].Proxies, []string{"Own", "Lookalike"}) {
		t.Errorf("Proxy members %v: the subscription gives HK-1, HK-2 and JP-1", p.Groups[0].Proxies)
	}
	if !slices.Equal(p.Groups[1].Proxies, []string{"JP-1", "Own"}) {
		t.Errorf("Streaming members %v", p.Groups[1].Proxies)
	}
	if p.Rules[0] != "DOMAIN-SUFFIX,example.org,HK-2" || p.Nicknames["HK-1"] != "Hong Kong fast" {
		t.Errorf("rule %q nickname %q", p.Rules[0], p.Nicknames["HK-1"])
	}
	if sel := s.st.Selected; sel["Proxy"] != "JP-1" || sel["Streaming"] != "JP-1" {
		t.Errorf("selections: %v", sel)
	}
	if again, err := s.DuplicateLines(); err != nil || len(again.Lines) != 0 {
		t.Errorf("still duplicates: %+v %v", again, err)
	}

	pv, err := s.PreviewRestore(api.RestorePreviewRequest{BackupID: res.BackupID, ExpectRevision: res.Revision})
	if err != nil || !pv.CanApply {
		t.Fatalf("undo preview: %v %+v", err, pv)
	}
	if _, err := s.RestoreBackup(api.RestoreRequest{PreviewID: pv.PreviewID}); err != nil {
		t.Fatal(err)
	}
	if from, _ := nodesBySource(t, s); len(from["profile"]) != 6 {
		t.Errorf("after undo: %v", from)
	}
}

// Only the named lines; a name that is not a duplicate is refused.
func TestRemoveSomeDuplicateLines(t *testing.T) {
	s := dupService(t)
	putBroken(t, s)
	if _, err := s.RemoveDuplicateLines(api.DuplicateRemove{Names: []string{"HK-1", "Own"}}); err == nil || !strings.Contains(err.Error(), "Own") {
		t.Fatalf("Own is not a duplicate: %v", err)
	}
	res, err := s.RemoveDuplicateLines(api.DuplicateRemove{Names: []string{"HK-2"}})
	if err != nil || len(res.Lines) != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	from, _ := nodesBySource(t, s)
	if !slices.Equal(from["profile"], []string{"HK-1", "JP-1", "Own", "Lookalike", "Restored"}) ||
		!slices.Contains(from["subscription:Air"], "HK-2") {
		t.Fatalf("by source: %v", from)
	}
	if s.prof.Rules[0] != "DOMAIN-SUFFIX,example.org,HK-2" {
		t.Errorf("rule %q", s.prof.Rules[0])
	}
}

// Importing the config the provider serves no longer copies the lines a
// subscription already serves: the import names the subscription's lines.
func TestClashImportLeavesSubscriptionLines(t *testing.T) {
	s := dupService(t)
	conf := providerYAML(dupLines...)
	conf = strings.Replace(conf, "proxy-groups:", strings.TrimSuffix(trojanLine("Own", 20443, "mine"), "\n")+"\nproxy-groups:", 1)
	conf = strings.Replace(conf, "proxies: [HK-1, HK-2, JP-1]", "proxies: [HK-1, HK-2, JP-1, Own]", 1)
	res, err := s.ImportClash(api.ClashImport{YAML: conf})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.InSubscription) != 3 || res.Proxies != 1 || !slices.Equal(res.ProxyNames, []string{"Own"}) {
		t.Fatalf("import: in_subscription %+v proxies %d %v", res.InSubscription, res.Proxies, res.ProxyNames)
	}
	from, _ := nodesBySource(t, s)
	if !slices.Equal(from["profile"], []string{"Own"}) || !slices.Equal(from["subscription:Air"], dupLines) {
		t.Fatalf("by source: %v", from)
	}
	r, err := s.resolve(s.prof)
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range r.Groups {
		seen := map[string]bool{}
		for _, m := range g.Members {
			if seen[m] {
				t.Errorf("group %s lists %s twice: %v", g.Name, m, g.Members)
			}
			seen[m] = true
		}
	}
}

// Pasting lines a subscription serves adds none of them, and says why.
func TestPastedLinesInSubscription(t *testing.T) {
	s := dupService(t)
	res, err := s.ImportNodes(api.ImportRequest{Text: "proxies:\n" + trojanLine("Copy of HK-1", 10443, "fixture") + trojanLine("New", 30443, "x")})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.Imported, []string{"New"}) || res.InSubscription["Copy of HK-1"] != "Air" {
		t.Fatalf("imported %v, in subscription %v", res.Imported, res.InSubscription)
	}
}
