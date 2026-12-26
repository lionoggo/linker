package integration

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/route"
)

// TestListenersThroughCLI: listeners route by their own sub-rule table or
// policy, next to the main port; passwords stay hidden; a listener rules
// still name cannot be removed.
func TestListenersThroughCLI(t *testing.T) {
	h := newHarness(t)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "hello") }))
	defer backend.Close()
	work, block, open, plain := freePort(t), freePort(t), freePort(t), freePort(t)
	prof := fmt.Sprintf(`mode: rule
listen: 127.0.0.1:%d
dns: {direct: [system]}
groups:
  - {name: Proxy, type: select, proxies: [DIRECT]}
sub_rules:
  work:
    - IP-CIDR,127.0.0.1/32,REJECT,no-resolve
rules:
  - DOMAIN,blocked.test,REJECT
  - MATCH,Proxy
`, h.mixed)
	if err := os.WriteFile(filepath.Join(h.home, "profile.yaml"), []byte(prof), 0o600); err != nil {
		t.Fatal(err)
	}
	h.ok(nil, "profile", "set", "--file", filepath.Join(h.home, "profile.yaml"))

	var ch api.Change
	h.ok(&ch, "listener", "add", "--name", "work", "--listen", "127.0.0.1:"+strconv.Itoa(work), "--rules", "work")
	h.ok(&ch, "listener", "add", "--name", "block", "--type", "http", "--listen", "127.0.0.1:"+strconv.Itoa(block), "--policy", "REJECT",
		"--user", "me", "--password", "pw-secret-1")
	if ch.SummaryCode != api.SumListenerSet || len(ch.Warnings) != 0 {
		t.Fatalf("set %+v", ch)
	}
	// Open to other devices without a password: allowed, with a warning
	// (dry run: nothing listens on 0.0.0.0 in a test).
	code, out, _ := h.run("listener", "add", "--name", "open", "--listen", "0.0.0.0:"+strconv.Itoa(open), "--dry-run")
	if code != 10 || !strings.Contains(out, "without a password") {
		t.Fatalf("open listener dry run: %d %s", code, out)
	}
	code, out, errs := h.run("listener", "add", "--name", "clash", "--listen", fmt.Sprintf("127.0.0.1:%d", h.mixed))
	if code == 0 || !strings.Contains(out+errs, "already used by listen") {
		t.Fatalf("port clash: %d %s %s", code, out, errs)
	}

	var list api.ListenerList
	h.ok(&list, "listener", "list")
	if len(list.Listeners) != 2 || list.Listeners[1].Users[0].Password != "***" || strings.Contains(fmt.Sprint(list), "pw-secret-1") {
		t.Fatalf("list %+v", list)
	}
	h.ok(&list, "listener", "list", "--secrets")
	if list.Listeners[1].Users[0].Password != "pw-secret-1" {
		t.Fatalf("list --secrets %+v", list)
	}
	// The profile read without secrets saves back with them.
	var pr api.Profile
	h.ok(&pr, "profile", "get")
	if strings.Contains(pr.YAML, "pw-secret-1") || !strings.Contains(pr.YAML, "***") {
		t.Fatalf("profile get shows the password:\n%s", pr.YAML)
	}
	edited := filepath.Join(h.home, "edited.yaml")
	_ = os.WriteFile(edited, []byte(pr.YAML), 0o600)
	h.ok(nil, "profile", "set", "--file", edited, "--revision", pr.Revision)
	h.ok(&list, "listener", "list", "--secrets")
	if list.Listeners[1].Users[0].Password != "pw-secret-1" {
		t.Fatalf("after a save without secrets %+v", list)
	}

	h.ok(nil, "core", "start")
	defer h.run("core", "stop")
	if body, err := fetchVia(h.mixed, backend.URL); err != nil || body != "hello" {
		t.Fatalf("main port: %q %v", body, err)
	}
	if _, err := fetchVia(work, backend.URL); err == nil {
		t.Fatal("the work listener's table should reject 127.0.0.1")
	}
	// A listener with neither rules nor policy: the main rules.
	h.ok(nil, "listener", "add", "--name", "plain", "--listen", "127.0.0.1:"+strconv.Itoa(plain))
	if body, err := fetchVia(plain, backend.URL); err != nil || body != "hello" {
		t.Fatalf("plain listener: %q %v", body, err)
	}

	var ex route.Explanation
	h.ok(&ex, "route", "explain", "--host", "127.0.0.1", "--listener", "work")
	if ex.SubRule != "work" || ex.Policy != profile.PolicyReject {
		t.Fatalf("explain %+v", ex)
	}
	h.ok(&ex, "route", "explain", "--host", "example.com", "--in-port", strconv.Itoa(work))
	if !ex.FellBack || ex.Policy != "Proxy" || !strings.Contains(ex.Note, "fell back to the main rules") {
		t.Fatalf("explain fallback %+v", ex)
	}

	// IN-NAME keeps the listener; removing the rule frees it.
	h.ok(nil, "rule", "add", "--rule", "IN-NAME,block,DIRECT", "--position", "0")
	code, out, errs = h.run("listener", "remove", "--name", "block")
	if code == 0 || !strings.Contains(out+errs, "IN-NAME,block,DIRECT") {
		t.Fatalf("remove in use: %d %s %s", code, out, errs)
	}
	h.ok(nil, "rule", "remove", "--rule", "IN-NAME,block,DIRECT")
	h.ok(&ch, "listener", "remove", "--name", "block")
	h.ok(&list, "listener", "list")
	if len(list.Listeners) != 2 || list.Listeners[0].Name != "work" {
		t.Fatalf("after remove %+v", list)
	}
}

// TestSubRulesThroughCLI: sub-rule tables are added, listed with what uses
// them, checked like rules, and kept while something uses them.
func TestSubRulesThroughCLI(t *testing.T) {
	h := newHarness(t)
	code, out, _ := h.run("subrule", "set", "--name", "work", "--rule", "DOMAIN-SUFFIX,corp.example.com,DIRECT", "--rule", "MATCH,Proxy", "--dry-run")
	if code != 10 || !strings.Contains(out, "dry_run") {
		t.Fatalf("dry run: %d %s", code, out)
	}
	var ts []api.SubRuleTable
	h.ok(&ts, "subrule", "list")
	if len(ts) != 0 {
		t.Fatalf("a dry run saved %+v", ts)
	}
	var ch api.Change
	h.ok(&ch, "subrule", "set", "--name", "work", "--rule", "DOMAIN-SUFFIX,corp.example.com,DIRECT", "--rule", "MATCH,Proxy")
	if ch.SummaryCode != api.SumSubRulesSet || ch.SummaryArgs["count"] != "2" {
		t.Fatalf("set %+v", ch)
	}
	code, out, errs := h.run("subrule", "set", "--name", "bad", "--rule", "MATCH,Proxy", "--rule", "NETWORK,udp,Nowhere")
	if code == 0 || !strings.Contains(out+errs, "MATCH must be the last rule") {
		t.Fatalf("bad table: %d %s %s", code, out, errs)
	}
	h.ok(nil, "listener", "add", "--name", "work", "--listen", "127.0.0.1:"+strconv.Itoa(freePort(t)), "--rules", "work")
	h.ok(nil, "rule", "add", "--rule", "SUB-RULE,(NETWORK,udp),work", "--position", "0")
	h.ok(&ts, "subrule", "list")
	if len(ts) != 1 || ts[0].Name != "work" || len(ts[0].Rules) != 2 || ts[0].Listeners[0] != "work" || ts[0].SubRules != 1 {
		t.Fatalf("list %+v", ts)
	}
	code, out, errs = h.run("subrule", "remove", "--name", "work")
	if code == 0 || !strings.Contains(out+errs, "listener work") || !strings.Contains(out+errs, "SUB-RULE,(NETWORK,udp),work") {
		t.Fatalf("remove in use: %d %s %s", code, out, errs)
	}
	h.ok(nil, "rule", "remove", "--rule", "SUB-RULE,(NETWORK,udp),work")
	h.ok(nil, "listener", "remove", "--name", "work")
	h.ok(&ch, "subrule", "remove", "--name", "work")
	h.ok(&ts, "subrule", "list")
	if len(ts) != 0 {
		t.Fatalf("after remove %+v", ts)
	}
}
