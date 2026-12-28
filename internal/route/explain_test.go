package route

import (
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/profile"
)

const prof = `
proxies:
  - uri: "trojan://pw@hk.example.com:443#HK"
  - uri: "trojan://pw@us.example.com:443#US"
groups:
  - {name: Proxy, type: select, proxies: [AI, HK]}
  - {name: AI, type: select, proxies: [US, HK]}
rules:
  - DOMAIN-SUFFIX,openai.com,AI
  - PROCESS-NAME,Telegram,HK
  - IN-USER,work,US
  - DST-PORT,22,DIRECT
  - GEOSITE,cn,DIRECT
  - IP-CIDR,10.0.0.0/8,DIRECT
  - GEOIP,private,DIRECT,no-resolve
  - MATCH,Proxy
`

func resolved(t *testing.T, y string) *profile.Resolved {
	t.Helper()
	p, err := profile.Parse([]byte(y))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestExplain(t *testing.T) {
	r := resolved(t, prof)
	sel := func(g string) string {
		if g == "AI" {
			return "HK"
		}
		return ""
	}
	cases := []struct {
		req       Request
		rule      string
		node      string
		uncertain int
	}{
		{Request{Host: "api.openai.com"}, "DOMAIN-SUFFIX,openai.com,AI", "HK", 0},
		{Request{Host: "notopenai.com"}, "MATCH,Proxy", "HK", 2}, // Proxy -> AI -> HK; GEOSITE and unresolved IP-CIDR are uncertain
		{Request{Host: "x.com", Process: "/Applications/Telegram.app/Contents/MacOS/Telegram"}, "PROCESS-NAME,Telegram,HK", "HK", 0},
		{Request{Host: "x.com", User: "work"}, "IN-USER,work,US", "US", 0},
		{Request{Host: "git.example.com", Port: 22}, "DST-PORT,22,DIRECT", "DIRECT", 0},
		{Request{Host: "10.1.2.3"}, "IP-CIDR,10.0.0.0/8,DIRECT", "DIRECT", 1},
		{Request{Host: "intranet.example.com", IPs: []string{"10.9.9.9"}}, "IP-CIDR,10.0.0.0/8,DIRECT", "DIRECT", 1},
		{Request{Host: "192.168.1.1"}, "GEOIP,private,DIRECT,no-resolve", "DIRECT", 1},
	}
	for _, tc := range cases {
		ex, err := Explain(r, tc.req, sel, false)
		if err != nil {
			t.Fatal(err)
		}
		if ex.Rule != tc.rule || ex.Node != tc.node || len(ex.Uncertain) != tc.uncertain {
			t.Errorf("%+v: got rule=%q node=%q uncertain=%d chain=%v", tc.req, ex.Rule, ex.Node, len(ex.Uncertain), ex.Chain)
		}
	}
}

func TestExplainUnresolvedDomainIsUncertain(t *testing.T) {
	r := resolved(t, prof)
	ex, _ := Explain(r, Request{Host: "unknown.example"}, nil, true)
	// GEOSITE and the IP-CIDR rule (domain not resolved) are uncertain.
	if len(ex.Uncertain) != 2 || ex.Node != "US" || len(ex.Steps) != 8 {
		t.Fatalf("got %+v", ex)
	}
}

func TestExplainModes(t *testing.T) {
	r := resolved(t, "mode: global\n"+prof)
	ex, _ := Explain(r, Request{Host: "a.com"}, nil, false)
	if ex.Policy != "Proxy" || ex.Rule != "" {
		t.Fatalf("global: %+v", ex)
	}
	r = resolved(t, "mode: direct\n"+prof)
	ex, _ = Explain(r, Request{Host: "a.com"}, nil, false)
	if ex.Node != "DIRECT" {
		t.Fatalf("direct: %+v", ex)
	}
	if _, err := Explain(r, Request{}, nil, false); err == nil {
		t.Fatal("expected error for empty host")
	}
}

func TestExplainLogical(t *testing.T) {
	p := profile.Default()
	p.Rules = []string{
		"AND,((DOMAIN-SUFFIX,example.com),(NETWORK,udp)),REJECT",
		"OR,((PROCESS-NAME,curl),(DST-PORT,8443)),DIRECT",
		"NOT,((DOMAIN-SUFFIX,cn)),Proxy",
		"MATCH,DIRECT",
	}
	r, err := p.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		req  Request
		rule string
	}{
		{Request{Host: "a.example.com", Network: "udp"}, p.Rules[0]},
		{Request{Host: "a.example.com", Port: 8443}, p.Rules[1]},
		{Request{Host: "x.org", Process: "/usr/bin/curl"}, p.Rules[1]},
		{Request{Host: "x.org"}, p.Rules[2]},
		{Request{Host: "baidu.cn"}, p.Rules[3]},
	}
	for _, c := range cases {
		ex, err := Explain(r, c.req, nil, false)
		if err != nil || ex.Rule != c.rule {
			t.Errorf("%+v: got rule %q, want %q (%v)", c.req, ex.Rule, c.rule, err)
		}
	}
	// An undecidable condition makes AND unknown only when the rest matched.
	p.Rules = []string{"AND,((GEOSITE,google),(NETWORK,udp)),REJECT", "MATCH,DIRECT"}
	r, _ = p.Resolve(nil)
	if ex, _ := Explain(r, Request{Host: "google.com"}, nil, false); len(ex.Uncertain) != 0 {
		t.Errorf("tcp request: AND with a failing condition reported uncertain: %+v", ex.Uncertain)
	}
	if ex, _ := Explain(r, Request{Host: "google.com", Network: "udp"}, nil, false); len(ex.Uncertain) != 1 {
		t.Errorf("udp request: want one uncertain rule, got %+v", ex.Uncertain)
	}
}

func TestExplainProxyChain(t *testing.T) {
	y := `
proxies:
  - uri: "trojan://pw@hk.example.com:443#HK"
  - uri: "trojan://pw@jp.example.com:443#JP"
  - uri: "trojan://pw@us.example.com:443#US"
groups:
  - {name: Relay, type: load-balance, proxies: [JP, HK]}
via:
  US: Relay
  JP: HK
rules:
  - MATCH,US
`
	ex, err := Explain(resolved(t, y), Request{Host: "example.com"}, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if ex.Node != "US" || strings.Join(ex.Via, ",") != "HK,JP" {
		t.Fatalf("node %s via %v", ex.Node, ex.Via)
	}
}

func TestExplainTailnet(t *testing.T) {
	p, err := profile.Parse([]byte("mode: direct\ntailscale: {}\nrules: [\"MATCH,DIRECT\"]\n"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		req       Request
		policy    string
		uncertain bool
	}{
		{Request{Host: "100.101.102.103"}, "TAILNET", false},
		{Request{Host: "fd7a:115c:a1e0::5"}, "TAILNET", false},
		{Request{Host: "nas", IPs: []string{"100.64.0.9"}}, "TAILNET", false},
		{Request{Host: "nas.tail1234.ts.net", TailnetSuffix: "tail1234.ts.net"}, "TAILNET", false},
		{Request{Host: "other.tail9.ts.net", TailnetSuffix: "tail1234.ts.net"}, "DIRECT", true},
		{Request{Host: "example.com"}, "DIRECT", false},
		{Request{Host: "192.168.1.2"}, "DIRECT", false},
	} {
		ex, err := Explain(r, tc.req, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		if ex.Policy != tc.policy || (len(ex.Uncertain) > 0) != tc.uncertain {
			t.Errorf("%s: policy %s, uncertain %v", tc.req.Host, ex.Policy, ex.Uncertain)
		}
		if tc.policy == "TAILNET" && ex.Rule != TailnetRule {
			t.Errorf("%s: rule %q", tc.req.Host, ex.Rule)
		}
	}
}

// route explain agrees with the compiled config in global mode (#415).
func TestExplainGlobalUsesHomeGroup(t *testing.T) {
	r := resolved(t, `mode: global
proxies:
  - uri: "trojan://pw@hk.example.com:443#HK"
groups:
  - {name: Auto, type: smart, proxies: [HK]}
  - {name: Proxy, type: select, proxies: [Auto, HK]}
rules: ["MATCH,Proxy"]
`)
	ex, _ := Explain(r, Request{Host: "a.com"}, nil, false)
	if ex.Policy != "Proxy" {
		t.Fatalf("global: %+v", ex)
	}
}
