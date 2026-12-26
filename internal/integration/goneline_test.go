package integration

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/route"
)

// A subscription drops a line that a rule names: the profile stays valid,
// the rule's traffic goes to the main group (never DIRECT; REJECT when the
// main group has no line left), the core stops and starts, and the rule
// uses the line again once it is back.
func TestRuleLineGone(t *testing.T) {
	h := newHarness(t)
	var lines atomic.Value // the lines the subscription serves
	lines.Store("AB")
	sub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "proxies:\n")
		for _, n := range lines.Load().(string) {
			io.WriteString(w, "  - {name: "+string(n)+", type: ss, server: "+strings.ToLower(string(n))+".example.com, port: 8388, cipher: aes-128-gcm, password: pw}\n")
		}
		if lines.Load().(string) == "" {
			// A subscription with no usable line: port 0 is skipped.
			io.WriteString(w, "  - {name: X, type: ss, server: x.example.com, port: 0, cipher: aes-128-gcm, password: pw}\n")
		}
	}))
	defer sub.Close()
	const rule = "SRC-IP-CIDR,192.168.1.50/32,B"
	explain := func() route.Explanation {
		t.Helper()
		var ex route.Explanation
		h.ok(&ex, "route", "explain", "--host", "example.org", "--src-ip", "192.168.1.50")
		return ex
	}
	update := func() []api.SubscriptionUpdateResult {
		t.Helper()
		var res []api.SubscriptionUpdateResult
		h.ok(&res, "sub", "update", "--name", "S")
		if len(res) != 1 || res[0].Error != "" {
			t.Fatalf("update: %+v", res)
		}
		return res
	}
	h.ok(nil, "sub", "add", "--name", "S", "--url", sub.URL, "--group", "Proxy")
	h.ok(nil, "device", "route", "--ip", "192.168.1.50", "--via", "node:B")
	h.ok(nil, "core", "start")
	if ex := explain(); ex.Rule != rule || ex.Node != "B" {
		t.Fatalf("with B: %+v", ex)
	}

	// 1. The provider drops B: the update succeeds and says what it left
	// without its line.
	lines.Store("A")
	res := update()
	if w := strings.Join(res[0].Warnings, "\n"); !strings.Contains(w, rule) || !strings.Contains(w, `line "B" is gone`) || !strings.Contains(w, "using Proxy") {
		t.Fatalf("update warnings: %q", res[0].Warnings)
	}
	// The rule stays as written; its traffic goes to Proxy, which uses A.
	if ex := explain(); ex.Rule != rule || ex.Policy != "Proxy" || ex.Node != "A" || !strings.Contains(ex.Note, "gone") {
		t.Fatalf("B gone: %+v", ex)
	}
	var compiled map[string]any
	h.ok(&compiled, "profile", "compile")
	if out := sourceRuleOutbound(t, compiled, "192.168.1.50/32"); out != "Proxy" {
		t.Fatalf("compiled outbound %q, want Proxy", out)
	}
	var st api.Status
	h.ok(&st, "status")
	if !st.Running || !strings.Contains(strings.Join(st.Warnings, "\n"), rule) {
		t.Fatalf("status: running %v, warnings %q", st.Running, st.Warnings)
	}
	var check api.Change
	h.ok(&check, "profile", "check")
	if !strings.Contains(strings.Join(check.Warnings, "\n"), `line "B" is gone`) {
		t.Fatalf("profile check warnings: %q", check.Warnings)
	}
	var rules api.RuleList
	h.ok(&rules, "rule", "list")
	if g := rules.Rules[0].Gone; rules.Rules[0].Line != rule || g == nil || g.Line != "B" || g.Using != "Proxy" {
		t.Fatalf("rule list: %+v", rules.Rules[0])
	}
	var devs api.DeviceList
	h.ok(&devs, "device", "list")
	found := false
	for _, d := range devs.Devices {
		if d.IP == "192.168.1.50" {
			found = true
			if d.Route != "node:B" || d.Gone == nil || d.Gone.Using != "Proxy" {
				t.Fatalf("device: %+v", d)
			}
		}
	}
	if !found {
		t.Fatalf("device not listed: %+v", devs.Devices)
	}
	// A new rule naming the gone line is still refused (a typo is caught).
	if code, _, _ := h.run("rule", "add", "--rule", "DOMAIN,new.example,B"); code == 0 {
		t.Fatal("a new rule naming a gone line was accepted")
	}

	// 2. Stop and start: the profile still builds.
	h.ok(nil, "core", "stop")
	h.ok(nil, "core", "start")

	// 3. Proxy has no line left (only DIRECT): the rule's traffic is
	// rejected, never sent out directly.
	lines.Store("")
	update()
	if ex := explain(); ex.Policy != "REJECT" || ex.Node != "REJECT" {
		t.Fatalf("no line left: %+v", ex)
	}
	if out := sourceRuleOutbound(t, compiledConfig(t, h), "192.168.1.50/32"); out == "DIRECT" || out == "direct" {
		t.Fatalf("compiled outbound %q: sent out directly", out)
	}

	// 4. B is back: the rule uses it again, and nothing is gone.
	lines.Store("AB")
	res = update()
	if len(res[0].Warnings) != 0 {
		t.Fatalf("warnings with B back: %q", res[0].Warnings)
	}
	if ex := explain(); ex.Rule != rule || ex.Policy != "B" || ex.Node != "B" || ex.Note != "" {
		t.Fatalf("B back: %+v", ex)
	}
	var st2 api.Status
	h.ok(&st2, "status")
	if strings.Contains(strings.Join(st2.Warnings, "\n"), "gone") {
		t.Fatalf("status still warns: %q", st2.Warnings)
	}
	if out := sourceRuleOutbound(t, compiledConfig(t, h), "192.168.1.50/32"); out != "B" {
		t.Fatalf("compiled outbound %q, want B", out)
	}
}

func compiledConfig(t *testing.T, h *harness) map[string]any {
	t.Helper()
	var c map[string]any
	h.ok(&c, "profile", "compile")
	return c
}

// sourceRuleOutbound is the outbound (or action) of the compiled route
// rule matching source cidr.
func sourceRuleOutbound(t *testing.T, cfg map[string]any, cidr string) string {
	t.Helper()
	b, _ := json.Marshal(cfg["route"])
	var rt struct {
		Rules []map[string]any `json:"rules"`
	}
	if err := json.Unmarshal(b, &rt); err != nil {
		t.Fatal(err)
	}
	for _, r := range rt.Rules {
		src, _ := json.Marshal(r["source_ip_cidr"])
		if !strings.Contains(string(src), cidr) {
			continue
		}
		if o, ok := r["outbound"].(string); ok {
			return o
		}
		if a, ok := r["action"].(string); ok {
			return a
		}
	}
	t.Fatalf("no rule for %s in %s", cidr, b)
	return ""
}
