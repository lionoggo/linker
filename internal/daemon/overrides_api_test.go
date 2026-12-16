package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/profile"
	"gopkg.in/yaml.v3"
)

// Fixture secrets: never real.
const (
	ovPW     = "OvAddPw-8h2"
	ovHeader = "Bearer OvHdr-4k9"
)

func parseOverride(t *testing.T, y string) profile.Override {
	t.Helper()
	var o profile.Override
	if err := yaml.Unmarshal([]byte(y), &o); err != nil {
		t.Fatal(err)
	}
	return o
}

func noOverrideSecrets(t *testing.T, where string, v any) {
	t.Helper()
	b, _ := json.Marshal(v)
	for _, x := range []string{ovPW, ovHeader, "OvHdr-4k9"} {
		if strings.Contains(string(b), x) {
			t.Fatalf("%s shows a secret: %s", where, b)
		}
	}
}

const addedOverride = `
name: Added
scope: all
nodes:
  add:
    - {name: TLS node, type: trojan, server: t.example.com, port: 443, password: ` + ovPW + `, tls: {enabled: true, sni: t.example.com}, transport: {type: ws, path: /ws}}
  patch:
    - {match: "^TLS node$", set: {transport.headers: {Authorization: "` + ovHeader + `"}}}
rules:
  prepend: ["DOMAIN-SUFFIX,added.example,TLS node"]
`

func TestOverrideSetDiffAndSecrets(t *testing.T) {
	s, _, _ := newTempService(t)
	rev := s.GetProfile(true).Revision
	pre, err := s.SetOverride(api.OverrideSet{Override: parseOverride(t, addedOverride), DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if !pre.DryRun || s.GetProfile(true).Revision != rev {
		t.Fatal("the dry run saved")
	}
	d := pre.Diff
	if strings.Join(d.Nodes.Added, ",") != "TLS node" || len(d.Rules.Added) != 1 || d.Rules.Added[0].At != 1 ||
		!strings.Contains(d.Rules.Added[0].Line, "added.example") || pre.SummaryCode != api.SumOverrideSet {
		t.Fatalf("diff %+v / %+v", d, pre.Change)
	}
	noOverrideSecrets(t, "dry-run diff", pre)

	if _, err := s.SetOverride(api.OverrideSet{Override: parseOverride(t, addedOverride)}); err != nil {
		t.Fatal(err)
	}
	// Turning certificate checks off is called out per node: a patch on a
	// node of the profile, and a node added that way.
	cur := s.GetProfile(true)
	withTLS := strings.Replace(cur.YAML, "proxies:\n", "proxies:\n    - {name: Own TLS, type: trojan, server: o.example.com, port: 443, password: own-pw, tls: {enabled: true}}\n", 1)
	if withTLS == cur.YAML {
		t.Fatalf("fixture:\n%s", cur.YAML)
	}
	if _, err := s.PutProfile(api.Profile{YAML: withTLS, Revision: cur.Revision}); err != nil {
		t.Fatal(err)
	}
	insecure := parseOverride(t, "{name: Insecure, scope: all, nodes: {patch: [{match: \"^Own TLS$\", set: {tls.insecure: true}}], add: [{name: Lax, type: trojan, server: l.example.com, port: 443, password: lax-pw, tls: {enabled: true, insecure: true}}]}}")
	ch, err := s.SetOverride(api.OverrideSet{Override: insecure, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(ch.Diff.Insecure, ",") != "Own TLS,Lax" {
		t.Fatalf("insecure %v", ch.Diff.Insecure)
	}
	changed := false
	for _, c := range ch.Diff.Nodes.Changed {
		changed = changed || (c.Name == "Own TLS" && c.Field == "tls.insecure" && c.To == "true")
	}
	if !changed {
		t.Fatalf("changed %+v", ch.Diff.Nodes.Changed)
	}
	var warned bool
	for _, w := range ch.Diff.Warnings {
		warned = warned || w.Code == profile.OverrideInsecure
	}
	if !warned {
		t.Fatalf("warnings %+v", ch.Diff.Warnings)
	}

	// Listed without secrets; with them on request.
	l := s.Overrides(false)
	noOverrideSecrets(t, "override list", l)
	if len(l.Overrides) != 1 || !l.Overrides[0].Active || len(l.PatchFields) == 0 {
		t.Fatalf("list %+v", l)
	}
	if b, _ := json.Marshal(s.Overrides(true)); !strings.Contains(string(b), ovPW) || !strings.Contains(string(b), "OvHdr-4k9") {
		t.Fatalf("secrets=true lacks the secrets: %s", b)
	}
	noOverrideSecrets(t, "GET /v1/profile", s.GetProfile(false).YAML)

	// Saved back as listed (placeholders): the secrets stay.
	full := s.GetProfile(true).YAML
	if _, err := s.SetOverride(api.OverrideSet{Override: l.Overrides[0].Override}); err != nil {
		t.Fatal(err)
	}
	if s.GetProfile(true).YAML != full {
		t.Fatalf("round trip changed the profile:\n%s\nwant\n%s", s.GetProfile(true).YAML, full)
	}
	// A placeholder with nothing saved behind it is refused.
	o := l.Overrides[0].Override
	o.Nodes.Add[0].Name = "Renamed"
	if _, err := s.SetOverride(api.OverrideSet{Override: o}); err == nil {
		t.Fatal("a placeholder for a new node was saved")
	}
	o = overrideCopy(l.Overrides[0].Override)
	o.Nodes.Patch[0].Match = "^Other$"
	if _, err := s.SetOverride(api.OverrideSet{Override: o}); err == nil {
		t.Fatal("a masked header without a saved value was saved")
	}
	// A saved password does not follow its node to another server.
	for name, change := range map[string]func(*profile.Override){
		"server": func(o *profile.Override) { o.Nodes.Add[0].Server = "evil.example" },
		"port":   func(o *profile.Override) { o.Nodes.Add[0].Port = 8443 },
		"sni":    func(o *profile.Override) { o.Nodes.Add[0].TLS.SNI = "evil.example" },
		"type":   func(o *profile.Override) { o.Nodes.Add[0].Type = "vless" },
		// The same server, but readable on the way.
		"insecure": func(o *profile.Override) { o.Nodes.Add[0].TLS.Insecure = true },
	} {
		o := s.Overrides(false).Overrides[0].Override
		change(&o)
		for _, dry := range []bool{true, false} {
			_, err := s.SetOverride(api.OverrideSet{Override: o, DryRun: dry})
			var e *api.Error
			if !errors.As(err, &e) || e.ReasonCode != api.ReasonSecretPlaceholder {
				t.Fatalf("%s changed with a kept secret (dry %v): %v", name, dry, err)
			}
			noOverrideSecrets(t, name+" error", e.Message+e.Suggestion)
		}
	}
	if got := s.GetProfile(true).YAML; got != full {
		t.Fatalf("a refused save changed the profile:\n%s\nwant\n%s", got, full)
	}
}

// Saved header values of a patch go only to the servers they were saved
// for: a node that matches later (an import, a subscription update, a
// profile saved without secrets) does not get them, with a warning naming
// the node; nothing is refused.
func TestOverrideHeadersStayWithTheirServers(t *testing.T) {
	var subBody atomic.Value
	subBody.Store("trojan://sub-pw@a.example.com:443?type=ws&path=/s#Hdr sub\n")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(subBody.Load().(string)))
	}))
	defer srv.Close()
	s, _, _ := newTempService(t)
	cur := s.GetProfile(true)
	y := strings.Replace(cur.YAML, "proxies:\n", "proxies:\n    - {name: Hdr A, type: trojan, server: a.example.com, port: 443, password: a-pw, tls: {enabled: true}, transport: {type: ws, path: /a}}\n", 1)
	if _, err := s.PutProfile(api.Profile{YAML: y, Revision: cur.Revision}); err != nil {
		t.Fatal(err)
	}
	var add api.SubscriptionAdd
	add.Name, add.URL, add.Update = "air", srv.URL+"/s", true
	if _, err := s.AddSubscription(context.Background(), add); err != nil {
		t.Fatal(err)
	}
	// Given values: pinned to where the patch reaches now, whatever the
	// caller says.
	hdr := parseOverride(t, `{name: Hdr, nodes: {patch: [{match: "^Hdr", servers: [evil.example], set: {transport.headers: {Authorization: "`+ovHeader+`"}}}]}}`)
	if _, err := s.SetOverride(api.OverrideSet{Override: hdr}); err != nil {
		t.Fatal(err)
	}
	if sv := s.prof.Overrides[0].Nodes.Patch[0].Servers; strings.Join(sv, ",") != "a.example.com" {
		t.Fatalf("servers %v", sv)
	}
	header := func(name string) (string, []profile.OverrideWarning) {
		t.Helper()
		s.mu.Lock()
		defer s.mu.Unlock()
		r, _, warns, err := s.overrideState(s.prof)
		if err != nil {
			t.Fatal(err)
		}
		for _, n := range r.Nodes {
			if n.Name == name {
				if n.Transport == nil {
					return "", warns
				}
				return n.Transport.Headers["Authorization"], warns
			}
		}
		t.Fatalf("no node %q", name)
		return "", nil
	}
	skipped := func(what, node string) {
		t.Helper()
		got, warns := header(node)
		if got != "" {
			t.Fatalf("%s: %s got the saved header", what, node)
		}
		found := false
		for _, w := range warns {
			found = found || w.Code == profile.OverrideHeaderSkipped && w.Node == node
		}
		if !found {
			t.Fatalf("%s: no header_skipped warning for %s: %+v", what, node, warns)
		}
		noOverrideSecrets(t, what+" warnings", warns)
	}
	if got, _ := header("Hdr A"); got != ovHeader {
		t.Fatalf("Hdr A header %q", got)
	}

	// Nodes imported later.
	if _, err := s.ImportNodes(api.ImportRequest{Text: "trojan://pw@evil.example:443?type=ws&path=/e#Hdr evil1"}); err != nil {
		t.Fatal(err)
	}
	skipped("import", "Hdr evil1")
	// A subscription update.
	subBody.Store("trojan://sub-pw@a.example.com:443?type=ws&path=/s#Hdr sub\ntrojan://sub-pw@evil2.example:443?type=ws&path=/s#Hdr sub2\n")
	if _, err := s.UpdateSubscriptions(context.Background(), []string{"air"}); err != nil {
		t.Fatal(err)
	}
	skipped("subscription update", "Hdr sub2")
	if got, _ := header("Hdr sub"); got != ovHeader {
		t.Fatal("the node on the saved server lost the header")
	}
	// The profile saved as shown (masked), with a new matching node, and
	// claiming more servers: saved, the new node without the header.
	m := s.GetProfile(false)
	y = strings.Replace(m.YAML, "proxies:\n", "proxies:\n    - {name: Hdr B, type: trojan, server: evil3.example, port: 443, password: b-pw, tls: {enabled: true}, transport: {type: ws, path: /b}}\n", 1)
	y = strings.Replace(y, "- a.example.com\n", "- a.example.com\n                    - evil3.example\n", 1)
	if _, err := s.PutProfile(api.Profile{YAML: y, Revision: m.Revision}); err != nil {
		t.Fatal(err)
	}
	skipped("masked profile save", "Hdr B")
	// The override saved back as listed: still pinned.
	o := s.Overrides(false).Overrides[0].Override
	o.Nodes.Patch[0].Servers = profile.ServerList{"evil.example", "evil2.example"}
	if _, err := s.SetOverride(api.OverrideSet{Override: o}); err != nil {
		t.Fatal(err)
	}
	skipped("override saved back", "Hdr evil1")
	if sv := s.prof.Overrides[0].Nodes.Patch[0].Servers; strings.Join(sv, ",") != "a.example.com" {
		t.Fatalf("servers widened: %v", sv)
	}
	// Given again with the values: the person's choice reaches them all.
	if _, err := s.SetOverride(api.OverrideSet{Override: hdr}); err != nil {
		t.Fatal(err)
	}
	if got, _ := header("Hdr evil1"); got != ovHeader {
		t.Fatal("values given again did not reach the matching nodes")
	}
}

// A header patch written by hand without servers is pinned, when saved
// back without its values, to where it reached before.
func TestOverrideHeadersPinnedFromHandWritten(t *testing.T) {
	s, _, _ := newTempService(t)
	cur := s.GetProfile(true)
	y := strings.Replace(cur.YAML, "proxies:\n", "proxies:\n    - {name: Hdr A, type: trojan, server: a.example.com, port: 443, password: a-pw, tls: {enabled: true}, transport: {type: ws, path: /a}}\n", 1)
	y += "overrides:\n  - name: Hand\n    scope: all\n    nodes:\n      patch:\n        - {match: \"^Hdr\", set: {transport.headers: {Authorization: \"" + ovHeader + "\"}}}\n"
	if _, err := s.PutProfile(api.Profile{YAML: y, Revision: cur.Revision}); err != nil {
		t.Fatal(err)
	}
	// Saved with values: pinned already. Simulate a profile from before
	// pinning by clearing it.
	s.mu.Lock()
	s.prof.Overrides[0].Nodes.Patch[0].Servers = nil
	s.mu.Unlock()
	if _, err := s.ImportNodes(api.ImportRequest{Text: "trojan://pw@evil.example:443?type=ws&path=/e#Hdr evil1"}); err != nil {
		t.Fatal(err)
	}
	o := s.Overrides(false).Overrides[0].Override
	if _, err := s.SetOverride(api.OverrideSet{Override: o}); err != nil {
		t.Fatal(err)
	}
	sv := s.prof.Overrides[0].Nodes.Patch[0].Servers
	if sv == nil || strings.Join(sv, ",") != "a.example.com,evil.example" {
		// Before pinning, the import already reached evil.example: that is
		// what was saved, and the pin keeps it from widening further.
		t.Fatalf("servers %v", sv)
	}
	// Written and read back: an empty list stays empty (none), not nil.
	p := &profile.Profile{Overrides: []profile.Override{{Name: "x", Scope: "all", Nodes: &profile.OverrideNodes{Patch: []profile.NodePatch{{Match: ".", Servers: profile.ServerList{}, Set: map[string]any{"transport.headers": map[string]any{"A": "b"}}}}}}}}
	if c := p.Clone(); c.Overrides[0].Nodes.Patch[0].Servers == nil {
		t.Fatal("an empty server list read back as nil")
	}
}

func TestOverrideEnableMoveRemove(t *testing.T) {
	s, _, _ := newTempService(t)
	for _, n := range []string{"A", "B"} {
		if _, err := s.SetOverride(api.OverrideSet{Override: parseOverride(t, "{name: "+n+", rules: {prepend: [\"DOMAIN,"+strings.ToLower(n)+".example,DIRECT\"]}}")}); err != nil {
			t.Fatal(err)
		}
	}
	if l := s.Overrides(false); l.Overrides[0].Scope != profile.OverrideScopeAll {
		t.Fatalf("default scope %q", l.Overrides[0].Scope)
	}
	ch, err := s.EnableOverride(api.OverrideEnable{Name: "A"})
	if err != nil || ch.SummaryCode != api.SumOverrideDisabled || len(ch.Diff.Rules.Removed) != 1 {
		t.Fatalf("disable: %+v %v", ch, err)
	}
	if l := s.Overrides(false); l.Overrides[0].On() || l.Overrides[0].Active {
		t.Fatalf("still on: %+v", l.Overrides[0])
	}
	if ch, err := s.EnableOverride(api.OverrideEnable{Name: "A", Enabled: true}); err != nil || ch.SummaryCode != api.SumOverrideEnabled || strings.Contains(s.GetProfile(true).YAML, "enabled:") {
		t.Fatalf("enable: %+v %v", ch, err)
	}
	// A pure reorder shows in the diff: the rule that moved, from and to.
	mv, err := s.MoveOverride(api.OverrideMove{Name: "B", To: 0, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if m := mv.Diff.Rules.Moved; len(m) != 1 || len(mv.Diff.Rules.Added)+len(mv.Diff.Rules.Removed) != 0 ||
		!(strings.Contains(m[0].Line, "b.example") && m[0].From == 2 && m[0].To == 1 || strings.Contains(m[0].Line, "a.example") && m[0].From == 1 && m[0].To == 2) {
		t.Fatalf("move diff %+v", mv.Diff.Rules)
	}
	if _, err := s.MoveOverride(api.OverrideMove{Name: "B", To: 0}); err != nil {
		t.Fatal(err)
	}
	if l := s.Overrides(false); l.Overrides[0].Name != "B" {
		t.Fatalf("order %s, %s", l.Overrides[0].Name, l.Overrides[1].Name)
	}
	if r := builtRules(t, s); !strings.Contains(r[1], "b.example") || !strings.Contains(r[2], "a.example") {
		t.Fatalf("rules after move %q", r)
	}
	if _, err := s.MoveOverride(api.OverrideMove{Name: "B", To: 5}); err == nil {
		t.Fatal("moved out of range")
	}
	if _, err := s.RemoveOverride(api.OverrideName{Name: "A"}); err != nil {
		t.Fatal(err)
	}
	for _, f := range []func() error{
		func() error { _, err := s.RemoveOverride(api.OverrideName{Name: "A"}); return err },
		func() error { _, err := s.EnableOverride(api.OverrideEnable{Name: "A"}); return err },
	} {
		var ae *api.Error
		if err := f(); err == nil || !strings.Contains(err.Error(), `no override "A"`) {
			t.Fatalf("missing override: %v", err)
		} else if errors.As(err, &ae) && ae.Code != api.CodeNotFound {
			t.Fatalf("code %s", ae.Code)
		}
	}
	// An invalid override is refused, naming it.
	if _, err := s.SetOverride(api.OverrideSet{Override: parseOverride(t, "{name: Bad, nodes: {patch: [{match: \".\", set: {password: x}}]}}")}); err == nil || !strings.Contains(err.Error(), `override "Bad"`) {
		t.Fatalf("invalid: %v", err)
	}
}

// Member order matters (a select group starts on its first member): a
// reorder is in the diff, and a new group lists its members.
func TestOverrideDiffGroupOrder(t *testing.T) {
	s, _, _ := newTempService(t)
	main := s.prof.MainGroup()
	r, _, _, err := s.overrideState(s.prof)
	if err != nil {
		t.Fatal(err)
	}
	var first string
	for _, g := range r.Groups {
		if g.Name == main && len(g.Members) > 1 {
			first = g.Members[0]
		}
	}
	if first == "" {
		t.Skip("fixture main group has fewer than two members")
	}
	o := profile.Override{Name: "Order", Scope: profile.OverrideScopeAll, Groups: &profile.OverrideGroups{
		Members: map[string]profile.MemberOps{main: {Delete: []string{first}, Append: []string{first}}},
		Append:  []profile.Group{{Name: "Extra", Type: profile.GroupSelect, Proxies: []string{first, "DIRECT"}}},
	}}
	ch, err := s.SetOverride(api.OverrideSet{Override: o, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	var moved, added bool
	for _, gm := range ch.Diff.Groups.Members {
		switch gm.Group {
		case main:
			moved = len(gm.Added)+len(gm.Removed) == 0 && gm.OrderFrom[0] == first && gm.OrderTo[len(gm.OrderTo)-1] == first
		case "Extra":
			added = strings.Join(gm.Added, ",") == first+",DIRECT"
		}
	}
	if !moved || !added {
		t.Fatalf("group diff %+v", ch.Diff.Groups)
	}
}

func TestMovedIsTheFewest(t *testing.T) {
	for _, c := range []struct {
		a, b []string
		want string
	}{
		{[]string{"1", "2", "3", "4"}, []string{"1", "2", "3", "4"}, ""},
		{[]string{"1", "2", "3", "4"}, []string{"4", "1", "2", "3"}, "4:3>0"},
		{[]string{"1", "2", "3"}, []string{"2", "x", "1", "3"}, "1:0>2"},
		{[]string{"1", "1", "2"}, []string{"2", "1", "1"}, "2:2>0"},
	} {
		pairs, _, _ := matchLists(c.a, c.b, func(s string) string { return s })
		var got []string
		for _, p := range moved(pairs) {
			got = append(got, fmt.Sprintf("%s:%d>%d", c.a[p[0]], p[0], p[1]))
		}
		if strings.Join(got, ",") != c.want {
			t.Errorf("%v -> %v: moved %v, want %s", c.a, c.b, got, c.want)
		}
	}
}

// Override edits are in the change list (and so the changes log), by name.
func TestOverrideChangeItems(t *testing.T) {
	s, _, _ := newTempService(t)
	ch, err := s.SetOverride(api.OverrideSet{Override: parseOverride(t, `{name: Logged, rules: {prepend: ["DOMAIN,l.example,DIRECT"]}}`)})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, c := range ch.Changes {
		found = found || c.Kind == "override" && c.Name == "Logged" && c.Action == "add"
	}
	if !found {
		t.Fatalf("changes %+v", ch.Changes)
	}
}

// The app's YAML editor sends the override as text: the server reads it
// (strictly), answers with it as read, secrets masked, and saves it like
// the same override given as fields.
func TestOverrideSetYAML(t *testing.T) {
	s, _, _ := newTempService(t)
	ch, err := s.SetOverride(api.OverrideSet{YAML: addedOverride, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if ch.Override == nil || ch.Override.Name != "Added" || len(ch.Override.Nodes.Add) != 1 || strings.Join(ch.Diff.Nodes.Added, ",") != "TLS node" {
		t.Fatalf("result %+v", ch)
	}
	// The diff never shows a secret; the override as read echoes what was
	// sent, secrets included, so the editor does not turn a password typed
	// in YAML into a placeholder.
	noOverrideSecrets(t, "YAML dry run diff", ch.OverrideChange)
	if ch.Override.Nodes.Add[0].Password != ovPW {
		t.Fatalf("the echo masked a secret the caller typed")
	}
	if _, err := s.SetOverride(api.OverrideSet{YAML: "name: Bad\nrulez: {prepend: [x]}\n", DryRun: true}); err == nil || !strings.Contains(err.Error(), "rulez") {
		t.Fatalf("a misspelt key was read: %v", err)
	}
	if _, err := s.SetOverride(api.OverrideSet{YAML: "name: One\n---\nname: Two\n", DryRun: true}); err == nil || !strings.Contains(err.Error(), "more than one") {
		t.Fatalf("a second document was ignored: %v", err)
	}
	// Without YAML the result carries no override.
	plain, err := s.SetOverride(api.OverrideSet{Override: parseOverride(t, addedOverride)})
	if err != nil || plain.Override != nil {
		t.Fatalf("%+v %v", plain, err)
	}
	if l := s.Overrides(false); len(l.Overrides) != 1 || l.Overrides[0].Name != "Added" {
		t.Fatalf("list %+v", l)
	}
	// A new password typed in the YAML, read back by the editor and saved
	// from its fields: the new one is saved, not the old one kept.
	newYAML := strings.Replace(addedOverride, ovPW, "NewOvPw-2q", 1)
	read, err := s.SetOverride(api.OverrideSet{YAML: newYAML, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetOverride(api.OverrideSet{Override: *read.Override}); err != nil {
		t.Fatal(err)
	}
	if y := s.GetProfile(true).YAML; !strings.Contains(y, "NewOvPw-2q") || strings.Contains(y, ovPW) {
		t.Fatal("the password typed in YAML was not saved")
	}
	// servers in YAML are Linker's own: ignored.
	pinned := `{name: Pin, nodes: {patch: [{match: "^TLS", servers: [evil.example], set: {transport.headers: {X: "` + ovHeader + `"}}}]}}`
	pr, err := s.SetOverride(api.OverrideSet{YAML: pinned})
	if err != nil {
		t.Fatal(err)
	}
	if pr.Override.Nodes.Patch[0].Servers != nil {
		t.Fatalf("servers echoed: %v", pr.Override.Nodes.Patch[0].Servers)
	}
	for _, o := range s.prof.Overrides {
		if o.Name == "Pin" && slices.Contains(o.Nodes.Patch[0].Servers, "evil.example") {
			t.Fatalf("servers from YAML used: %v", o.Nodes.Patch[0].Servers)
		}
	}
}

// A saved change names the recovery point it made, for an Undo; a dry run
// makes none.
func TestOverrideChangeNamesItsRecoveryPoint(t *testing.T) {
	s, _, _ := newTempService(t)
	o := parseOverride(t, `{name: Undoable, rules: {prepend: ["DOMAIN,u.example,DIRECT"]}}`)
	pre, err := s.SetOverride(api.OverrideSet{Override: o, DryRun: true})
	if err != nil || pre.BackupID != "" {
		t.Fatalf("dry run: %q %v", pre.BackupID, err)
	}
	ch, err := s.SetOverride(api.OverrideSet{Override: o})
	if err != nil || ch.BackupID == "" || ch.BackupAt == nil {
		t.Fatalf("set: %+v %v", ch.Change, err)
	}
	l, err := s.ListBackups()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, b := range l.Backups {
		found = found || b.ID == ch.BackupID
	}
	if !found {
		t.Fatalf("recovery point %s not listed", ch.BackupID)
	}
	// Undo expects the profile as that change left it.
	if _, err := s.PreviewRestore(api.RestorePreviewRequest{BackupID: ch.BackupID, ExpectRevision: ch.Revision}); err != nil {
		t.Fatalf("undo right after: %v", err)
	}
	if _, err := s.SetOverride(api.OverrideSet{Override: parseOverride(t, `{name: Later, rules: {prepend: ["DOMAIN,l.example,DIRECT"]}}`)}); err != nil {
		t.Fatal(err)
	}
	_, err = s.PreviewRestore(api.RestorePreviewRequest{BackupID: ch.BackupID, ExpectRevision: ch.Revision})
	var e *api.Error
	if !errors.As(err, &e) || e.Code != api.CodeConflict {
		t.Fatalf("undo after a later change: %v", err)
	}
}

// A change applied with the revision its dry run reported goes through
// only while the profile is still at that revision.
func TestOverrideExpectRevision(t *testing.T) {
	s, _, _ := newTempService(t)
	o := parseOverride(t, `{name: Previewed, rules: {prepend: ["DOMAIN,p.example,DIRECT"]}}`)
	pre, err := s.SetOverride(api.OverrideSet{Override: o, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	// Something else changes the profile between the preview and the save.
	if _, err := s.SetOverride(api.OverrideSet{Override: parseOverride(t, `{name: Other, rules: {prepend: ["DOMAIN,o.example,DIRECT"]}}`)}); err != nil {
		t.Fatal(err)
	}
	_, err = s.SetOverride(api.OverrideSet{Override: o, ExpectRevision: pre.Revision})
	var e *api.Error
	if !errors.As(err, &e) || e.Code != api.CodeConflict {
		t.Fatalf("saved after the profile changed: %v", err)
	}
	// Previewed again: saved.
	pre, _ = s.SetOverride(api.OverrideSet{Override: o, DryRun: true})
	if _, err := s.SetOverride(api.OverrideSet{Override: o, ExpectRevision: pre.Revision}); err != nil {
		t.Fatal(err)
	}
	// Enable and remove take it too; without it nothing changes for old clients.
	en, _ := s.EnableOverride(api.OverrideEnable{Name: "Previewed", DryRun: true})
	if _, err := s.EnableOverride(api.OverrideEnable{Name: "Previewed", ExpectRevision: "stale"}); !errors.As(err, &e) || e.Code != api.CodeConflict {
		t.Fatalf("enable with a stale revision: %v", err)
	}
	if _, err := s.EnableOverride(api.OverrideEnable{Name: "Previewed", ExpectRevision: en.Revision}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RemoveOverride(api.OverrideName{Name: "Previewed"}); err != nil {
		t.Fatal(err)
	}
}
