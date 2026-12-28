package singbox

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sagernet/sing-box/adapter"

	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/helper"
)

// namedDNSProfile has a named resolver behind every kind of rule that may
// come first (LAN source limit, IPv6 refusal).
func namedDNSProfile(port int) string {
	return fmt.Sprintf(`
listen: 127.0.0.1:%d
ipv6: false
ipv6_allow_ula: true
dns:
  servers: [{name: work, url: "https://192.0.2.1/dns-query", via: REJECT}]
  policy: [{match: work.test, resolver: work}]
rules: ["MATCH,DIRECT"]
`, port)
}

// wraps counts the named-DNS wrappers on r.
func wraps(r adapter.Rule) (n int) {
	for {
		switch w := r.(type) {
		case preserveDNSAuthority:
			n, r = n+1, w.Rule
		case hideBoundAddresses:
			r = w.Rule
		case *refusedRule:
			r = w.Rule
		case *deviceRule:
			r = w.Rule
		default:
			return n
		}
	}
}

func authorityWraps(rules []adapter.Rule) (n int) {
	for _, r := range rules {
		n += wraps(r)
	}
	return n
}

// The box a check built has its rules wrapped once, and Start runs it
// without wrapping them again; the ULA filter's context goes with it.
func TestNamedDNSPreparedBoxIsWrappedOnce(t *testing.T) {
	c := New()
	defer c.Stop()
	cfg := compileProfile(t, namedDNSProfile(freePort(t)), compile.Options{})
	if _, err := c.CheckRules(cfg); err != nil {
		t.Fatal(err)
	}
	p := pendingBox(c)
	if p == nil {
		t.Fatal("the check kept no box")
	}
	if n := authorityWraps(p.box.Router().Rules()); n != 1 {
		t.Fatalf("checked box: %d DNS authority guards, want 1", n)
	}
	if !ulaFilterEnabled(p.ctx) {
		t.Fatal("checked box: no ULA filter")
	}
	// A second check answers from the kept box and leaves its rules alone.
	if _, err := c.CheckRules(cfg); err != nil || pendingBox(c) != p || authorityWraps(p.box.Router().Rules()) != 1 {
		t.Fatalf("second check: %v, %d guards", err, authorityWraps(p.box.Router().Rules()))
	}
	if err := c.Start(cfg); err != nil {
		t.Fatal(err)
	}
	if c.box != p.box {
		t.Fatal("Start built another box")
	}
	if n := authorityWraps(c.box.Router().Rules()); n != 1 || !ulaFilterEnabled(c.ctx) {
		t.Fatalf("running box: %d guards, ULA filter %v", n, ulaFilterEnabled(c.ctx))
	}
	// Built by Start itself: the same.
	if err := c.Start(cfg); err != nil {
		t.Fatal(err)
	}
	if n := authorityWraps(c.box.Router().Rules()); c.box == p.box || n != 1 || !ulaFilterEnabled(c.ctx) {
		t.Fatalf("rebuilt box: %d guards, ULA filter %v", n, ulaFilterEnabled(c.ctx))
	}
}

// Named DNS that cannot be guarded is refused by the check, and by a Start
// without one; the running core is not touched by the check.
func TestNamedDNSRoutingRefusedAtCheck(t *testing.T) {
	c := New()
	defer c.Stop()
	if err := c.Start(proxyConfig(freePort(t), "DIRECT")); err != nil {
		t.Fatal(err)
	}
	running := c.box
	edit := func(f func(rules []any) []any) []byte {
		var m map[string]any
		if err := json.Unmarshal(compileProfile(t, namedDNSProfile(freePort(t)), compile.Options{}), &m); err != nil {
			t.Fatal(err)
		}
		r := m["route"].(map[string]any)
		r["rules"] = f(r["rules"].([]any))
		b, _ := json.Marshal(m)
		return b
	}
	at := func(rules []any, action string) int {
		for i, r := range rules {
			if r.(map[string]any)["action"] == action {
				return i
			}
		}
		t.Fatalf("no %s rule", action)
		return 0
	}
	for name, cfg := range map[string][]byte{
		"no sniff": edit(func(rs []any) []any {
			i := at(rs, "sniff")
			return append(rs[:i:i], rs[i+1:]...)
		}),
		"resolve after sniff": edit(func(rs []any) []any {
			i, j := at(rs, "resolve"), at(rs, "sniff")
			rs[i], rs[j] = rs[j], rs[i]
			return rs
		}),
	} {
		_, err := c.CheckRules(cfg)
		if err == nil || !strings.HasPrefix(err.Error(), "named DNS routing: ") {
			t.Fatalf("%s: check: %v", name, err)
		}
		if pendingBox(c) != nil || c.box != running || !c.Running() {
			t.Fatalf("%s: a refused check kept its box or touched the running core", name)
		}
	}
}

// The tailnet guard, the LAN source limit and the IPv6 refusal come before
// the named resolvers, which keep their guards.
func TestNamedDNSBehindGuardRules(t *testing.T) {
	y := strings.Replace(namedDNSProfile(freePort(t)), "\ndns:", "\nallow_lan: true\ntailscale: {}\ndns:", 1)
	cfg := compileProfile(t, y, compile.Options{Tailnet: compile.TailnetOptions{StateDir: t.TempDir(), TaildropDir: t.TempDir(), ReservedPorts: []int{9090}}})
	c := New()
	p, err := c.parseBox(cfg)
	if err != nil {
		t.Fatal(err)
	}
	start, end := namedResolves(p.opts.Route.Rules)
	if start < 3 || end <= start {
		t.Fatalf("named resolves at [%d, %d), want them after the three kinds of guard", start, end)
	}
	if err := p.build(); err != nil {
		t.Fatal(err)
	}
	if n := authorityWraps(p.box.Router().Rules()); n != 1 {
		t.Errorf("%d DNS authority guards, want 1", n)
	}
	_ = p.discard()
	// The tailnet's identity may change between the check and the start.
	if _, err := c.CheckRules(cfg); err != nil {
		t.Fatal(err)
	}
	if pendingBox(c) != nil {
		t.Fatal("a box with a tailnet endpoint was kept")
	}
}

// Enhanced mode adds conditions to the IPv6 refusal; the filter is on all
// the same.
func TestULAFilterInEnhancedMode(t *testing.T) {
	cfg := compileProfile(t, "mode: rule\ntun: true\nipv6: false\nipv6_allow_ula: true\nrules: [\"MATCH,DIRECT\"]\n",
		compile.Options{Platform: compile.PlatformDarwin, TUNDNS: "127.0.0.1:53"})
	opts, err := parse(New().baseContext(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	most := 0
	for i, r := range opts.Route.Rules {
		if isPublicIPv6Reject(r) {
			most = max(most, len(opts.Route.Rules[i].LogicalOptions.Rules))
		}
	}
	if most <= 2 {
		t.Fatalf("the refusal has %d conditions; this test wants a profile with more than two", most)
	}
	if !allowsPrivateIPv6Only(opts) {
		t.Fatal("the ULA filter is off in enhanced mode")
	}
}

// A rule-set file that changed after the check is read again.
func TestCheckedBoxGoesWithItsRuleSetFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.json")
	write := func(domain string, at time.Time) {
		if err := os.WriteFile(path, []byte(`{"version":2,"rules":[{"domain_suffix":["`+domain+`"]}]}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	write("a.test", now)
	y := strings.Replace(namedDNSProfile(freePort(t)), "\nrules:", "\nrule_sets: [{name: office, url: \"https://fixture.invalid/office.srs\", format: list}]\nrules:", 1)
	y = strings.Replace(y, "policy: [", `policy: [{match: "RULE-SET:office", server: direct}, `, 1)
	cfg := compileProfile(t, y, compile.Options{RuleSetFiles: map[string]compile.LocalRuleSet{"office": {Path: path, Format: "source"}}})
	c := New()
	defer c.Stop()
	if _, err := c.CheckRules(cfg); err != nil {
		t.Fatal(err)
	}
	p := pendingBox(c)
	if p == nil || len(p.files) != 1 || len(p.pinned) != 1 {
		t.Fatalf("kept box: %+v", p)
	}
	write("b.test", now.Add(time.Minute))
	if err := c.Start(cfg); err != nil {
		t.Fatal(err)
	}
	if c.box == p.box {
		t.Fatal("Start ran a box with the old rule set")
	}
}

// The filter's wrapper does not hide which DNS server is behind it.
func TestDNSHealthThroughTheULAFilter(t *testing.T) {
	c := New()
	defer c.Stop()
	if err := c.Start([]byte(`{"log":{"level":"error"},
"dns":{"strategy":"prefer_ipv4","final":"dns-direct","servers":[
 {"type":"linker-dns-system","tag":"dns-direct","upstream":"up"},
 {"type":"linker-dns-fallback","tag":"up","servers":["a","b"]},
 {"type":"udp","tag":"a","server":"192.0.2.1"},{"type":"udp","tag":"b","server":"192.0.2.2"}]},
"outbounds":[{"type":"direct","tag":"DIRECT"}],
"route":{"default_domain_resolver":"a","rules":[{"type":"logical","mode":"and","rules":[{"ip_version":6},{"ip_is_private":true,"invert":true}],"action":"reject"}],"final":"DIRECT"}}`)); err != nil {
		t.Fatal(err)
	}
	if !ulaFilterEnabled(c.ctx) {
		t.Fatal("the filter is off")
	}
	if h, err := c.DNSHealth(); err != nil || !h.Fallback {
		t.Fatalf("DNS health: %+v %v", h, err)
	}
}

// internal/core repeats these names so that the Helper does not depend on
// the compiler.
func TestCoreNamesMatchTheCompiler(t *testing.T) {
	if core.TagDNSResolver != compile.TagDNSResolver || core.OwnerOutsideUser != compile.OwnerOutsideUser {
		t.Fatal("internal/core and internal/compile disagree")
	}
}

// Lines through the tailnet, WILDCARD policies and a named resolver whose
// line is gone: accepted by the core and by the Helper's policy.
func TestCheckTailnetLinesAndNamedDNSShapes(t *testing.T) {
	priv, pub := wgKey(t)
	y := fmt.Sprintf(`mode: rule
tun: true
tailscale: {}
proxies:
  - {name: T, type: trojan, server: nas.example, port: 443, password: pw}
  - {name: WG, type: wireguard, server: 192.0.2.7, port: 51820, wireguard: {private_key: %q, local_address: [10.0.0.2/32], peers: [{public_key: %q}]}}
via: {T: TAILNET, WG: TAILNET}
subscriptions: [{name: S, url: "https://sub.example/s"}]
groups: [{name: P, type: select, proxies: [T, WG], use: [S]}]
dns:
  servers:
    - {name: work, url: "https://192.0.2.1/dns-query", via: T}
    - {name: lost, url: "https://192.0.2.2/dns-query", via: Vanished}
  policy:
    - {match: "WILDCARD:*.wild.test", resolver: work}
    - {match: lost.test, resolver: lost}
rules: ["MATCH,P"]
`, priv, pub)
	cfg := compileProfile(t, y, compile.Options{Platform: compile.PlatformDarwin, TUNDNS: "127.0.0.1:53",
		Tailnet: compile.TailnetOptions{StateDir: t.TempDir(), TaildropDir: t.TempDir(), ReservedPorts: []int{9090}}})
	var m struct {
		Outbounds, Endpoints []map[string]any
		DNS                  struct{ Servers []map[string]any }
	}
	if err := json.Unmarshal(cfg, &m); err != nil {
		t.Fatal(err)
	}
	detour := map[any]any{}
	for _, l := range [][]map[string]any{m.Outbounds, m.Endpoints, m.DNS.Servers} {
		for _, o := range l {
			detour[o["tag"]] = o["detour"]
		}
	}
	if detour["T"] != "TAILNET" || detour["WG"] != "TAILNET" || detour[core.TagDNSResolver+"lost"] != "REJECT" || !strings.Contains(string(cfg), `"domain_regex"`) {
		t.Fatalf("not the shapes this test is about: %v\n%s", detour, cfg)
	}
	c := New()
	if err := c.Check(cfg); err != nil {
		t.Fatalf("core: %v\n%s", err, cfg)
	}
	filtered, err := helper.Sanitize(cfg, t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatalf("Helper policy: %v\n%s", err, cfg)
	}
	if err := c.Check(filtered); err != nil {
		t.Fatalf("core, after the Helper's policy: %v", err)
	}
}
