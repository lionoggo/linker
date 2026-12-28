package integration

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
)

// Renaming a subscription (#296): the groups that use it, the current
// subscription and overrides scoped to it follow in the same change; a dry
// run lists them and changes nothing; the cached nodes stay (no fetch);
// a taken name is refused.
func TestSubscriptionRename(t *testing.T) {
	h := newHarness(t)
	fetches := 0
	sub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fetches++
		io.WriteString(w, "proxies:\n  - {name: HK 01, type: ss, server: hk.example.com, port: 8388, cipher: aes-128-gcm, password: pw}\n")
	}))
	defer sub.Close()
	h.ok(nil, "sub", "add", "--name", "air", "--url", sub.URL+"/a", "--group", "Airport")
	h.ok(nil, "sub", "add", "--name", "other", "--url", sub.URL+"/b")
	h.ok(nil, "sub", "use", "--name", "air")
	h.ok(nil, "override", "set", "--name", "Drop ads", "--scope", "subscription:air", "--node-remove", "ads")
	fetched := fetches

	var dry api.Change
	code, out, _ := h.run("sub", "set", "--name", "air", "--new-name", "Air Cloud", "--dry-run")
	if err := json.Unmarshal([]byte(out), &dry); code != 10 || err != nil {
		t.Fatalf("dry run: exit %d %v\n%s", code, err, out)
	}
	kinds := map[string]bool{}
	for _, c := range dry.Changes {
		kinds[c.Kind+":"+c.Name] = true
	}
	if !dry.DryRun || dry.SummaryCode != api.SumSubRenamed || !kinds["group:Airport"] || !kinds["override:Drop ads"] || !kinds["setting:lines_from"] {
		t.Fatalf("dry run does not list what follows: %+v", dry)
	}
	var subs []api.SubscriptionInfo
	h.ok(&subs, "sub", "list")
	if subs[0].Name != "air" {
		t.Fatalf("a dry run renamed it: %+v", subs)
	}

	if code, out, errs := h.run("sub", "set", "--name", "air", "--new-name", "other"); code == 0 || !strings.Contains(out+errs, "already named") {
		t.Fatalf("taken name: %d %s %s", code, out, errs)
	}

	var ch api.Change
	h.ok(&ch, "sub", "set", "--name", "air", "--new-name", "Air Cloud")
	if ch.SummaryArgs["to"] != "Air Cloud" {
		t.Fatalf("rename: %+v", ch)
	}
	h.ok(&subs, "sub", "list")
	names := map[string]api.SubscriptionInfo{}
	for _, s := range subs {
		names[s.Name] = s
	}
	if _, ok := names["air"]; ok || names["Air Cloud"].Nodes != 1 {
		t.Fatalf("after rename: %+v", subs)
	}
	if fetches != fetched {
		t.Fatalf("renaming fetched the subscription again (%d → %d)", fetched, fetches)
	}
	b, err := os.ReadFile(filepath.Join(h.home, "profile.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	y := string(b)
	for _, want := range []string{"name: Air Cloud", "lines_from: subscription:Air Cloud", "scope: subscription:Air Cloud", "- Air Cloud"} {
		if !strings.Contains(y, want) {
			t.Errorf("profile lacks %q:\n%s", want, y)
		}
	}
	if strings.Contains(y, "subscription:air") {
		t.Errorf("profile still names the old subscription:\n%s", y)
	}
	// The group still has the subscription's node.
	var groups []map[string]any
	h.ok(&groups, "group", "list")
	found := false
	for _, g := range groups {
		if g["name"] == "Airport" && strings.Contains(strings.Join(anyStrings(g["members"]), ","), "HK 01") {
			found = true
		}
	}
	if !found {
		t.Fatalf("group Airport lost the subscription's node: %v", groups)
	}
}

func anyStrings(v any) []string {
	var out []string
	if l, ok := v.([]any); ok {
		for _, x := range l {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}
