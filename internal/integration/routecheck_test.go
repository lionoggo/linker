package integration

import (
	"crypto/x509"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/sitecheck"
)

// route check visits a site for real through the core and reports the
// rule and line the core used, the latency and the status (a 403 is
// reached); a rejected site fails; Linker off is refused.
func TestRouteCheck(t *testing.T) {
	h := newHarness(t)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodHead || r.Header.Get("Cookie") != "" {
			t.Errorf("request: %s, cookie %q", r.Method, r.Header.Get("Cookie"))
		}
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	_, portStr, _ := net.SplitHostPort(srv.Listener.Addr().String())
	port, _ := strconv.Atoi(portStr)
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	h.svc.SetRouteCheckSites([]sitecheck.Site{{ID: "local", Name: "Local", Host: "127.0.0.1", Category: sitecheck.Global}},
		sitecheck.Options{Roots: roots, Port: port})

	if code, _, errs := h.run("route", "check"); code == 0 || !strings.Contains(errs, "Linker is off") {
		t.Fatalf("with Linker off: exit %d, %s", code, errs)
	}
	h.ok(nil, "rule", "add", "--rule", "IP-CIDR,127.0.0.1/32,Proxy,no-resolve")
	h.ok(nil, "core", "start")
	var rc api.RouteCheck
	h.ok(&rc, "route", "check")
	if len(rc.Results) != 1 {
		t.Fatalf("results: %+v", rc)
	}
	r := rc.Results[0]
	if !r.Reached || r.Status != http.StatusForbidden || r.Tries != 3 || r.Failed != 0 || r.LatencyMS <= 0 {
		t.Fatalf("reached: %+v", r)
	}
	if r.Rule != "IP-CIDR,127.0.0.1/32,Proxy,no-resolve" || strings.Join(r.Chain, ">") != "Proxy>DIRECT" {
		t.Fatalf("rule %q chain %v", r.Rule, r.Chain)
	}
	if r.Hint != "" || r.Predicted != "" {
		t.Fatalf("hint %q predicted %q", r.Hint, r.Predicted)
	}
	var last api.RouteCheck
	h.ok(&last, "route", "check", "--last")
	if len(last.Results) != 1 || last.Results[0].Rule != r.Rule || len(last.Sites) != 1 {
		t.Fatalf("last: %+v", last)
	}
	if code, _, _ := h.run("route", "check", "--site", "nope"); code == 0 {
		t.Fatal("an unknown site was accepted")
	}

	// Groups that pick per connection (load-balance) or per site (smart):
	// the real line need not be the one explain names, and that is no
	// reason for a "differs" hint; the rule and the group still match.
	h.ok(nil, "group", "set", "--name", "Inner", "--type", "select", "--proxies", "DIRECT")
	for _, typ := range []string{"load-balance", "smart", "select"} {
		name := "G-" + typ
		h.ok(nil, "group", "set", "--name", name, "--type", typ, "--proxies", "Inner,DIRECT")
		rule := "IP-CIDR,127.0.0.1/32," + name + ",no-resolve"
		h.ok(nil, "rule", "add", "--rule", rule, "--position", "0")
		var g api.RouteCheck
		h.ok(&g, "route", "check")
		r := g.Results[0]
		if !r.Reached || r.Rule != rule || len(r.Chain) == 0 || r.Chain[0] != name || r.Hint != "" {
			t.Fatalf("%s: %+v", typ, r)
		}
		t.Logf("%s: chain %v", typ, r.Chain)
		h.ok(nil, "rule", "remove", "--rule", rule)
	}

	// Rejected by a rule: not reached. The core does not track a rejected
	// connection, so the rule comes from the rules' prediction.
	h.ok(nil, "rule", "add", "--rule", "IP-CIDR,127.0.0.1/32,REJECT,no-resolve", "--position", "0")
	var rej api.RouteCheck
	h.ok(&rej, "route", "check")
	r = rej.Results[0]
	if r.Reached || r.Failed != 3 || r.Fail == "" || len(r.Chain) != 0 || r.Predicted != "REJECT" || r.PredictedRule != "IP-CIDR,127.0.0.1/32,REJECT,no-resolve" || r.Hint != "" {
		t.Fatalf("rejected: %+v", r)
	}
}
