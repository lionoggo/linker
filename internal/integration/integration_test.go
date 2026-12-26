// Package integration runs the daemon, its HTTP API, the client and the CLI
// in one process against the real embedded sing-box core.
package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/chenhg5/linker/internal/testutil"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/cli"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/core/singbox"
	"github.com/chenhg5/linker/internal/daemon"
	"github.com/chenhg5/linker/internal/migration"
	"github.com/chenhg5/linker/internal/secretstore"
	"github.com/chenhg5/linker/internal/sysproxy"
)

type fakeProxy struct {
	st sysproxy.Status
}

func (f *fakeProxy) Enable(h string, p int) error {
	f.st = sysproxy.Status{Enabled: true, Server: fmt.Sprintf("%s:%d", h, p)}
	return nil
}
func (f *fakeProxy) Disable() error                { f.st = sysproxy.Status{}; return nil }
func (f *fakeProxy) Get() (sysproxy.Status, error) { return f.st, nil }

func freePort(t *testing.T) int { return testutil.FreePort(t) }

type harness struct {
	t     *testing.T
	home  string
	mixed int
	sys   *fakeProxy
	svc   *daemon.Service
}

func (h *harness) run(args ...string) (int, string, string) {
	h.t.Helper()
	var out, errb bytes.Buffer
	code := cli.Main(append([]string{"--home", h.home}, args...), strings.NewReader(""), &out, &errb)
	return code, out.String(), errb.String()
}

func (h *harness) runIn(stdin string, args ...string) (int, string, string) {
	h.t.Helper()
	var out, errb bytes.Buffer
	code := cli.Main(append([]string{"--home", h.home}, args...), strings.NewReader(stdin), &out, &errb)
	return code, out.String(), errb.String()
}

func (h *harness) ok(v any, args ...string) {
	h.t.Helper()
	code, out, errs := h.run(args...)
	if code != 0 {
		h.t.Fatalf("linker %s: exit %d\nstdout: %s\nstderr: %s", strings.Join(args, " "), code, out, errs)
	}
	if v != nil {
		if err := json.Unmarshal([]byte(out), v); err != nil {
			h.t.Fatalf("linker %s: bad JSON %q: %v", strings.Join(args, " "), out, err)
		}
	}
}

// harnessConfig, when set, changes the daemon's Config in newHarness
// (tests here do not run in parallel).
var harnessConfig func(*daemon.Config)

func newHarness(t *testing.T, sources ...*migration.Detector) *harness {
	home := t.TempDir()
	mixed := freePort(t)
	// A profile without remote rule sets, so the core starts offline.
	prof := fmt.Sprintf(`mode: rule
listen: 127.0.0.1:%d
dns: {direct: [system]}
groups:
  - {name: Proxy, type: select, proxies: [DIRECT]}
rules:
  - DOMAIN,blocked.test,REJECT
  - MATCH,Proxy
`, mixed)
	if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(prof), 0o600); err != nil {
		t.Fatal(err)
	}
	sys := &fakeProxy{}
	// Tests never write a real keychain.
	cfg := daemon.Config{Home: home, Core: singbox.New(), SystemProxy: sys, Secrets: secretstore.NewFileStore(filepath.Join(home, "secrets"))}
	if len(sources) > 0 {
		cfg.MigrationSources = sources[0]
	}
	if harnessConfig != nil {
		harnessConfig(&cfg)
	}
	svc, err := daemon.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(daemon.Handler(svc, "test-token"))
	t.Cleanup(func() {
		srv.Close()
		svc.Shutdown()
	})
	ep, _ := json.Marshal(daemon.Endpoint{Addr: strings.TrimPrefix(srv.URL, "http://"), Token: "test-token"})
	if err := os.WriteFile(daemon.EndpointPath(home), ep, 0o600); err != nil {
		t.Fatal(err)
	}
	return &harness{t: t, home: home, mixed: mixed, sys: sys, svc: svc}
}

func fetchVia(port int, target string) (string, error) {
	pu, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", port))
	c := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(pu)}, Timeout: 5 * time.Second}
	resp, err := c.Get(target)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return string(b), fmt.Errorf("status %d", resp.StatusCode)
	}
	return string(b), nil
}

func TestCLIAgainstDaemon(t *testing.T) {
	h := newHarness(t)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/204" {
			w.WriteHeader(204)
			return
		}
		if r.URL.Path == "/trace" {
			io.WriteString(w, `{"ip":"198.51.100.9","city":"Tokyo","region":"Tokyo","country":"JP","org":"AS2516 KDDI"}`)
			return
		}
		io.WriteString(w, "ok:"+r.Host)
	}))
	defer backend.Close()

	// A real Shadowsocks server for the imported node.
	ssPort := freePort(t)
	server := singbox.New()
	if err := server.Start([]byte(fmt.Sprintf(`{"log":{"level":"error"},"inbounds":[{"type":"shadowsocks","listen":"127.0.0.1","listen_port":%d,"method":"aes-128-gcm","password":"it-secret"}],"outbounds":[{"type":"direct"}]}`, ssPort))); err != nil {
		t.Fatal(err)
	}
	defer server.Stop()

	// Status before start.
	var st api.Status
	h.ok(&st, "status")
	if st.Running || st.Mode != "rule" || st.Core != "sing-box" {
		t.Fatalf("status = %+v", st)
	}

	// Dry-run import exits 10 and changes nothing.
	link := fmt.Sprintf("ss://aes-128-gcm:it-secret@127.0.0.1:%d#Local SS", ssPort)
	if code, _, errs := h.run("node", "import", "--text", link, "--dry-run"); code != cli.ExitDryRun {
		t.Fatalf("dry-run exit %d: %s", code, errs)
	}
	var nodes api.NodeList
	h.ok(&nodes, "node", "list")
	if len(nodes.Nodes) != 0 {
		t.Fatalf("dry run imported: %+v", nodes)
	}

	// Real import from stdin; the node joins the first select group.
	code, out, errs := h.runIn(link+"\nbogus://x\n", "node", "import", "--file", "-")
	if code != 0 {
		t.Fatalf("import: %d %s %s", code, out, errs)
	}
	var imp api.ImportResult
	_ = json.Unmarshal([]byte(out), &imp)
	if len(imp.Imported) != 1 || len(imp.Skipped) != 1 || !imp.Applied {
		t.Fatalf("import = %+v", imp)
	}
	// The first line into a group that only had DIRECT is chosen for it.
	if imp.Selected == nil || imp.Selected.Group != "Proxy" || imp.Selected.Member != "Local SS" {
		t.Fatalf("first import should pick its line: %+v", imp.Selected)
	}
	// Chosen by hand from here on: back to DIRECT for the direct checks.
	h.ok(nil, "group", "select", "--group", "Proxy", "--member", "DIRECT")
	h.ok(&nodes, "node", "list")
	if len(nodes.Nodes) != 1 || nodes.Nodes[0].Password != "***" {
		t.Fatalf("nodes = %+v", nodes)
	}

	// Start the core with the system proxy.
	var ch api.Change
	h.ok(&ch, "core", "start", "--system-proxy")
	if !h.sys.st.Enabled || h.sys.st.Server != fmt.Sprintf("127.0.0.1:%d", h.mixed) {
		t.Fatalf("system proxy = %+v", h.sys.st)
	}

	// DIRECT (chosen above); traffic flows.
	if body, err := fetchVia(h.mixed, backend.URL); err != nil || !strings.HasPrefix(body, "ok:") {
		t.Fatalf("direct: %q %v", body, err)
	}
	// REJECT rule blocks.
	if _, err := fetchVia(h.mixed, "http://blocked.test/"); err == nil {
		t.Fatal("blocked.test should be rejected")
	}

	// Switch the group to the SS node and test latency.
	h.ok(nil, "group", "select", "--group", "Proxy", "--member", "Local SS")
	if body, err := fetchVia(h.mixed, backend.URL); err != nil || !strings.HasPrefix(body, "ok:") {
		t.Fatalf("via SS: %q %v", body, err)
	}
	// Traffic counters and the connection list come from the live core.
	var traffic api.Traffic
	h.ok(&traffic, "traffic", "show")
	if !traffic.Running || traffic.UpTotal == 0 || traffic.DownTotal == 0 {
		t.Fatalf("traffic = %+v", traffic)
	}
	var conns api.ConnectionList
	h.ok(&conns, "conn", "list")
	if code, _, _ := h.run("conn", "close"); code != cli.ExitUsage {
		t.Fatalf("conn close without id: exit %d", code)
	}
	h.ok(nil, "conn", "close", "--all")

	// The closed connections stay in the request history.
	var reqs api.RequestList
	h.ok(&reqs, "request", "list", "--state", "closed", "--via", "direct")
	if reqs.Total == 0 || reqs.Requests[0].End.IsZero() || reqs.Requests[0].DestIP != "127.0.0.1" {
		t.Fatalf("request history = %+v", reqs)
	}
	// Network policies: a dry run validates without saving; a bad one fails.
	var netw api.Network
	h.ok(&netw, "network", "show")
	if code, out, _ := h.run("netpolicy", "set", "--name", "Office", "--cidr", "10.20.0.0/16", "--select", "Proxy=DIRECT", "--dry-run"); code != cli.ExitDryRun || !strings.Contains(out, `"dry_run": true`) {
		t.Fatalf("netpolicy dry run: exit %d\n%s", code, out)
	}
	if code, _, _ := h.run("netpolicy", "set", "--name", "Bad", "--cidr", "10.20.0.0/16", "--select", "Proxy=nowhere"); code == 0 {
		t.Fatal("netpolicy with a missing member accepted")
	}
	h.ok(&netw, "network", "show")
	if len(netw.Policies) != 0 {
		t.Fatalf("policies after dry run = %+v", netw.Policies)
	}

	// Their bytes are counted in today's usage, under the DIRECT line.
	var usage api.Usage
	h.ok(&usage, "stats", "show", "--days", "1")
	if len(usage.Days) != 1 || usage.Days[0].Down == 0 || len(usage.Days[0].Vias) == 0 || usage.Days[0].Vias[0].Name != "DIRECT" {
		t.Fatalf("usage = %+v", usage)
	}

	var tr api.TestResult
	h.ok(&tr, "node", "test", "--group", "Proxy", "--url", backend.URL+"/204")
	if len(tr.Results) != 2 || tr.Results[0].Error != "" {
		t.Fatalf("test = %+v", tr)
	}
	// The results are remembered for the menu bar and the window.
	if d := h.svc.Delays().Delays; len(d) != 2 || d[tr.Results[0].Name].MS != tr.Results[0].MS {
		t.Fatalf("delays = %+v", d)
	}

	// Explain uses the live selection.
	var ex map[string]any
	h.ok(&ex, "route", "explain", "--host", "example.com")
	if ex["node"] != "Local SS" || ex["rule"] != "MATCH,Proxy" {
		t.Fatalf("explain = %v", ex)
	}

	// Add a rule at the top: reload keeps the selection.
	h.ok(&ch, "rule", "add", "--rule", "DOMAIN-SUFFIX,example.com,DIRECT")
	if !ch.Reloaded {
		t.Fatalf("rule add should reload: %+v", ch)
	}
	var groups []map[string]any
	h.ok(&groups, "group", "list")
	if groups[0]["selected"] != "Local SS" {
		t.Fatalf("selection lost on reload: %v", groups)
	}
	h.ok(&ex, "route", "explain", "--host", "www.example.com")
	if ex["node"] != "DIRECT" {
		t.Fatalf("explain after rule add = %v", ex)
	}

	// Exit regions are measured through each node.
	h.svc.SetTraceURL(backend.URL + "/trace")
	var regions map[string]api.Region
	h.ok(&regions, "node", "locate", "--force")
	if r := regions["Local SS"]; r.Country != "JP" || r.City != "Tokyo" || r.IP != "198.51.100.9" {
		t.Fatalf("regions = %+v", regions)
	}

	// Everyday views: apps seen and the site check (sites are unreachable
	// offline, so only the shape is checked; a local target must pass).
	var apps api.AppList
	h.ok(&apps, "app", "list")
	sites, err := h.svc.CheckSites(context.Background(), []api.Site{{ID: "local", Name: "Local", URL: backend.URL}})
	if err != nil || len(sites) != 1 || !sites[0].OK || sites[0].Via == "" {
		t.Fatalf("check = %+v, %v", sites, err)
	}

	// The MCP server drives the same daemon.
	code, out, errs = h.runIn(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}
{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"explain_route","arguments":{"host":"example.com"}}}
`, "mcp")
	if code != 0 || !strings.Contains(out, `DOMAIN-SUFFIX,example.com,DIRECT`) || !strings.Contains(out, `"isError":false`) || strings.Count(out, "\n") != 2 {
		t.Fatalf("mcp: exit %d\n%s\n%s", code, out, errs)
	}

	// Adding a rule for the same target replaces the old one.
	h.ok(&ch, "rule", "add", "--rule", "DOMAIN-SUFFIX,dup.test,DIRECT")
	h.ok(&ch, "rule", "add", "--rule", "DOMAIN-SUFFIX,dup.test,Proxy")
	if !strings.Contains(ch.Summary, "replacing DOMAIN-SUFFIX,dup.test,DIRECT") {
		t.Fatalf("replace summary: %s", ch.Summary)
	}
	var dups api.RuleList
	h.ok(&dups, "rule", "list")
	n := 0
	for _, r := range dups.Rules {
		if r.Value == "dup.test" {
			n++
		}
	}
	if n != 1 || dups.Rules[len(dups.Rules)-2].Line != "DOMAIN-SUFFIX,dup.test,Proxy" {
		t.Fatalf("rules after replace: %+v", dups.Rules)
	}
	h.ok(&ch, "rule", "remove", "--index", fmt.Sprint(len(dups.Rules)-2))

	// Moving rules: the explain result follows the new order.
	var rl api.RuleList
	h.ok(&rl, "rule", "list")
	last := len(rl.Rules) - 1
	if code, _, _ := h.run("rule", "move", "--from", "0", "--to", fmt.Sprint(last)); code != cli.ExitUsage {
		t.Fatalf("moving below MATCH: exit %d", code)
	}
	h.ok(&ch, "rule", "move", "--from", "1", "--to", "0")
	h.ok(&rl, "rule", "list")
	if rl.Rules[0].Line != "DOMAIN-SUFFIX,example.com,DIRECT" {
		t.Fatalf("after move: %+v", rl.Rules)
	}

	// Rule editing: types for the form, check before saving, edit in place.
	var rt api.RuleTypes
	h.ok(&rt, "rule", "types")
	if len(rt.Types) == 0 || !slices.Contains(rt.Policies, "Proxy") || !slices.Contains(rt.Policies, "Local SS") {
		t.Fatalf("rule types: %+v", rt)
	}
	var rc api.RuleCheckResult
	h.ok(&rc, "rule", "check", "--rule", "OR,((DOMAIN-SUFFIX,a.test),(NETWORK,udp)),Proxy")
	if !rc.OK || rc.Rule == nil || len(rc.Rule.Conditions) != 2 {
		t.Fatalf("rule check: %+v", rc)
	}
	if code, _, errs := h.run("rule", "check", "--rule", "DOMAIN-SUFFIX,a.test,Nowhere"); code != cli.ExitUsage || !strings.Contains(errs, "unknown policy") {
		t.Fatalf("bad policy check: exit %d %s", code, errs)
	}
	h.ok(&ch, "rule", "set", "--index", "0", "--rule", "DOMAIN-SUFFIX,example.com,Proxy")
	h.ok(&rl, "rule", "list")
	if rl.Rules[0].Line != "DOMAIN-SUFFIX,example.com,Proxy" || rl.Rules[0].Source != api.RuleSourceSite {
		t.Fatalf("after rule set: %+v", rl.Rules[0])
	}
	h.ok(&ex, "route", "explain", "--host", "www.example.com")
	if ex["rule_index"] != float64(0) {
		t.Fatalf("explain rule_index: %v", ex)
	}
	h.ok(&ch, "rule", "set", "--index", "0", "--rule", "DOMAIN-SUFFIX,example.com,DIRECT")

	// Errors: structured JSON on stderr and distinct exit codes.
	code, _, errs = h.run("group", "select", "--group", "Nope", "--member", "x")
	var ae api.Error
	if code != cli.ExitNotFound || json.Unmarshal([]byte(errs), &ae) != nil || ae.Code != api.CodeNotFound {
		t.Fatalf("not found: exit %d %s", code, errs)
	}
	if code, _, _ := h.run("rule", "add", "--rule", "IP-ASN,invalid,DIRECT"); code != cli.ExitUsage {
		t.Fatalf("bad rule exit %d", code)
	}
	// A value outside the flag's enum is a usage error, refused by the CLI.
	if code, _, _ := h.run("mode", "set", "--mode", "tunnel"); code != cli.ExitUsage {
		t.Fatalf("bad mode exit %d", code)
	}
	if code, _, _ := h.run("profile", "set", "--file", "-", "--revision", "stale"); code != cli.ExitInvalid {
		t.Fatalf("stale revision exit %d", code)
	}
	if code, _, _ := h.run("frobnicate"); code != cli.ExitUsage {
		t.Fatalf("unknown command exit %d", code)
	}

	// Settings: a bad port is refused; a new port takes effect live.
	if code, _, _ := h.run("settings", "set", "--listen", "127.0.0.1:99999"); code != cli.ExitUsage {
		t.Fatalf("bad listen exit %d", code)
	}
	if code, _, _ := h.run("settings", "set", "--launch-at-login", "true"); code != cli.ExitUnsupported {
		t.Fatalf("launch at login outside the app: exit %d", code)
	}
	newPort := freePort(t)
	h.ok(&ch, "settings", "set", "--listen", fmt.Sprintf("127.0.0.1:%d", newPort))
	if !ch.Reloaded || h.sys.st.Server != fmt.Sprintf("127.0.0.1:%d", newPort) {
		t.Fatalf("settings set = %+v, system proxy %+v", ch, h.sys.st)
	}
	if body, err := fetchVia(newPort, backend.URL); err != nil || !strings.HasPrefix(body, "ok:") {
		t.Fatalf("via new port: %q %v", body, err)
	}
	h.mixed = newPort
	var set api.Settings
	h.ok(&set, "settings", "show")
	if set.Listen != fmt.Sprintf("127.0.0.1:%d", newPort) || set.LaunchAtLoginSupported {
		t.Fatalf("settings = %+v", set)
	}

	// Mode switch reloads live.
	h.ok(&ch, "mode", "set", "--mode", "global")
	h.ok(&st, "status")
	if st.Mode != "global" || !st.Running {
		t.Fatalf("status after mode = %+v", st)
	}

	// Profile round trip with revision.
	var prof api.Profile
	h.ok(&prof, "profile", "get")
	code, out, errs = h.runIn(prof.YAML, "profile", "set", "--file", "-", "--revision", prof.Revision)
	if code != 0 {
		t.Fatalf("profile set: %d %s %s", code, out, errs)
	}

	// Compiled config is valid JSON with our inbound.
	var compiled map[string]any
	h.ok(&compiled, "profile", "compile")
	if _, ok := compiled["inbounds"]; !ok {
		t.Fatalf("compiled = %v", compiled)
	}

	// Stop restores the system proxy.
	h.ok(&ch, "core", "stop")
	if h.sys.st.Enabled {
		t.Fatal("system proxy should be off after stop")
	}
	if code, _, _ := h.run("node", "test"); code != cli.ExitUnavailable {
		t.Fatalf("test while stopped exit %d", code)
	}
}

func TestSubscriptionsAndClashImport(t *testing.T) {
	h := newHarness(t)
	clash := `
proxies:
  - {name: "HK 01", type: ss, server: hk.example.com, port: 8388, cipher: aes-128-gcm, password: pw}
  - {name: "US 01", type: trojan, server: us.example.com, port: 443, password: pw}
proxy-groups:
  - {name: Proxy, type: select, proxies: [Auto, "HK 01", "US 01"]}
  - {name: Auto, type: url-test, proxies: ["HK 01", "US 01"]}
rules:
  - DOMAIN-SUFFIX,google.com,Proxy
  - MATCH,DIRECT
`
	sub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.UserAgent(), "clash") {
			t.Errorf("UA %q should ask for Clash format", r.UserAgent())
		}
		io.WriteString(w, clash)
	}))
	defer sub.Close()

	var ch api.Change
	h.ok(&ch, "sub", "add", "--name", "air", "--url", sub.URL, "--group", "Airport", "--filter", "HK")
	if !strings.Contains(ch.Summary, "2 node") {
		t.Fatalf("sub add = %+v", ch)
	}
	var subs []api.SubscriptionInfo
	h.ok(&subs, "sub", "list")
	if len(subs) != 1 || subs[0].Nodes != 2 {
		t.Fatalf("subs = %+v", subs)
	}
	var nodes api.NodeList
	h.ok(&nodes, "node", "list")
	if len(nodes.Nodes) != 1 || nodes.Nodes[0].Source != "subscription:air" {
		t.Fatalf("nodes = %+v", nodes)
	}
	var res []api.SubscriptionUpdateResult
	h.ok(&res, "sub", "update")
	if len(res) != 1 || res[0].Nodes != 2 || res[0].Format != "clash" {
		t.Fatalf("update = %+v", res)
	}
	h.ok(&ch, "sub", "remove", "--name", "air")
	h.ok(&nodes, "node", "list")
	if len(nodes.Nodes) != 0 {
		t.Fatalf("nodes after remove = %+v", nodes)
	}

	// Whole-config Clash import.
	var ci api.ClashImportResult
	code, out, errs := h.runIn(clash, "profile", "import-clash", "--file", "-")
	if code != 0 || json.Unmarshal([]byte(out), &ci) != nil {
		t.Fatalf("import-clash: %d %s %s", code, out, errs)
	}
	if ci.Proxies != 2 || ci.Groups != 2 || ci.Rules != 2 {
		t.Fatalf("import-clash = %+v", ci)
	}
	var groups []map[string]any
	h.ok(&groups, "group", "list")
	if len(groups) != 2 || groups[1]["type"] != "url-test" {
		t.Fatalf("groups = %v", groups)
	}
}

func TestSchemaIsLocalAndComplete(t *testing.T) {
	var out, errb bytes.Buffer
	if code := cli.Main([]string{"--home", t.TempDir(), "schema"}, nil, &out, &errb); code != 0 {
		t.Fatalf("schema exit %d: %s", code, errb.String())
	}
	var s struct {
		Commands []struct {
			Noun, Verb string
			DryRun     bool `json:"dry_run"`
		} `json:"commands"`
	}
	if err := json.Unmarshal(out.Bytes(), &s); err != nil || len(s.Commands) < 25 {
		t.Fatalf("schema: %v (%d commands)", err, len(s.Commands))
	}
	// Without a daemon, commands fail with "unavailable" (exit 6).
	out.Reset()
	errb.Reset()
	if code := cli.Main([]string{"--home", t.TempDir(), "status"}, nil, &out, &errb); code != cli.ExitUnavailable {
		t.Fatalf("status without daemon: exit %d", code)
	}
}

// The subscription experience end to end: the provider's plan, a preview
// of renames, the edit, and no URL or token anywhere in the output.
func TestSubscriptionPlanAndRenames(t *testing.T) {
	h := newHarness(t)
	const token = "TOKEN9f8e7d6c5b4a"
	sub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Subscription-Userinfo", fmt.Sprintf("upload=0; download=53687091200; total=107374182400; expire=%d", time.Now().Add(40*24*time.Hour).Unix()))
		w.Header().Set("Profile-Update-Interval", "6")
		io.WriteString(w, "proxies:\n  - {name: \"【Air】HK 01\", type: ss, server: hk.example.com, port: 8388, cipher: aes-128-gcm, password: pw}\n  - {name: \"【Air】剩余流量 50G\", type: ss, server: x.example.com, port: 8388, cipher: aes-128-gcm, password: pw}\n")
	}))
	defer sub.Close()
	u := sub.URL + "/api/v1/client/subscribe?token=" + token

	h.ok(nil, "sub", "add", "--name", "air", "--url", u, "--group", "Airport")
	var subs []api.SubscriptionInfo
	code, out, _ := h.run("sub", "list")
	if code != 0 || strings.Contains(out, token) || strings.Contains(out, "subscribe") {
		t.Fatalf("sub list leaks or fails (%d): %s", code, out)
	}
	h.ok(&subs, "sub", "list")
	if s := subs[0]; s.Interval != "6h0m0s" || s.Usage == nil || s.Usage.Used != 50<<30 || s.Usage.Remaining != 50<<30 || s.Usage.Alert != "" {
		t.Fatalf("sub = %+v usage %+v", s, s.Usage)
	}

	var pre api.SubscriptionPreview
	h.ok(&pre, "sub", "preview", "--name", "air", "--exclude", "剩余", "--rename", "^【.*?】=>", "--flag")
	if pre.Kept != 1 || pre.Nodes[0].Name != "🇭🇰 HK 01" {
		t.Fatalf("preview = %+v", pre)
	}
	h.ok(nil, "sub", "set", "--name", "air", "--exclude", "剩余", "--rename", "^【.*?】=>", "--flag")
	var groups []core.GroupState
	h.ok(&groups, "group", "list")
	for _, g := range groups {
		if g.Name == "Airport" && strings.Join(g.Members, ",") != "🇭🇰 HK 01" {
			t.Fatalf("Airport members = %v", g.Members)
		}
	}
}
