package profile

import (
	"strings"
	"testing"
)

func listenerProfile() *Profile {
	p := Default()
	p.Proxies = []ProxyEntry{{URI: "ss://YWVzLTI1Ni1nY206cGFzcw@203.0.113.1:8388#Tokyo"}}
	p.Groups = []Group{{Name: "Proxy", Type: "select", Proxies: []string{"Tokyo", PolicyDirect}}}
	p.Rules = []string{
		"SUB-RULE,(AND,((NETWORK,tcp),(DOMAIN-SUFFIX,example.com))),work",
		"IN-NAME,game,Proxy",
		"MATCH,DIRECT",
	}
	p.SubRules = map[string][]string{
		"work":  {"DOMAIN-SUFFIX,corp.example.com,DIRECT", "IN-PORT,7900,Proxy", "MATCH,Proxy"},
		"other": {"IN-TYPE,socks,REJECT"},
	}
	p.Listeners = []Listener{
		{Name: "work", Type: ListenerMixed, Listen: "127.0.0.1:7900", Rules: "work"},
		{Name: "game", Type: ListenerSOCKS, Listen: "0.0.0.0:7901", Policy: "Proxy",
			Users: []ListenerUser{{Username: "u", Password: "p"}}},
	}
	return p
}

func TestListenersResolve(t *testing.T) {
	r, err := listenerProfile().Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Rules[0]; got.Type != RuleSubRule || got.Sub != "work" || len(got.Conditions) != 1 || got.Conditions[0].Type != RuleAnd {
		t.Fatalf("SUB-RULE parsed as %+v", got)
	}
	if len(r.SubRules["work"]) != 3 || len(r.SubRules["other"]) != 1 {
		t.Fatalf("sub rules %+v", r.SubRules)
	}
	if w := listenerProfile().ListenerWarnings(); len(w) != 0 {
		t.Fatalf("warnings for a listener with users: %v", w)
	}
	p := listenerProfile()
	p.Listeners[1].Users = nil
	if w := p.ListenerWarnings(); len(w) != 1 || !strings.Contains(w[0], "game") || strings.Contains(w[0], "\"p\"") {
		t.Fatalf("open listener warning %v", w)
	}
}

func TestListenersReject(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		edit       func(p *Profile)
	}{
		{"main port", "already used by listen", func(p *Profile) { p.Listeners[0].Listen = p.Listen }},
		{"browser port", "already used by browser_listen", func(p *Profile) { p.Listeners[0].Listen = "127.0.0.1:7891" }},
		{"each other", "already used by listener \"work\"", func(p *Profile) { p.Listeners[1].Listen = "0.0.0.0:7900" }},
		{"duplicate name", "already used by another listener", func(p *Profile) { p.Listeners[1].Name = "work" }},
		{"bad name", "name must be", func(p *Profile) { p.Listeners[1].Name = "a b" }},
		{"type", "want mixed, socks or http", func(p *Profile) { p.Listeners[0].Type = "tproxy" }},
		{"both", "not both", func(p *Profile) { p.Listeners[0].Policy = "Proxy" }},
		{"unknown table", "unknown sub-rule table \"nope\"", func(p *Profile) { p.Listeners[0].Rules = "nope" }},
		{"no password", "needs a username and a password", func(p *Profile) { p.Listeners[1].Users[0].Password = "" }},
		{"bad listen", "want host:port", func(p *Profile) { p.Listeners[0].Listen = "7900" }},
		{"IN-NAME", "unknown listener \"nope\"", func(p *Profile) { p.Rules[1] = "IN-NAME,nope,Proxy" }},
		{"SUB-RULE table", "unknown sub-rule table \"nope\"", func(p *Profile) { p.Rules[0] = "SUB-RULE,(NETWORK,tcp),nope" }},
		{"MATCH in table", "MATCH must be the last rule", func(p *Profile) { p.SubRules["other"] = []string{"MATCH,DIRECT", "NETWORK,udp,DIRECT"} }},
		{"table name", "name already used by group", func(p *Profile) { p.SubRules["Proxy"] = []string{"MATCH,DIRECT"} }},
		{"loop", "SUB-RULE loop work -> other -> work", func(p *Profile) {
			p.SubRules["work"] = []string{"SUB-RULE,(NETWORK,tcp),other"}
			p.SubRules["other"] = []string{"SUB-RULE,(NETWORK,tcp),work"}
		}},
		{"self", "SUB-RULE loop other -> other", func(p *Profile) { p.SubRules["other"] = []string{"SUB-RULE,(NETWORK,tcp),other"} }},
		{"IN-TYPE", "IN-TYPE must be", func(p *Profile) { p.SubRules["other"] = []string{"IN-TYPE,redir,DIRECT"} }},
		{"IN-PORT", "IN-PORT must be", func(p *Profile) { p.SubRules["other"] = []string{"IN-PORT,0,DIRECT"} }},
		{"SUB-RULE condition", "SUB-RULE cannot be a condition", func(p *Profile) {
			p.Rules[0] = "AND,((SUB-RULE,(NETWORK,tcp),work)),DIRECT"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := listenerProfile()
			tc.edit(p)
			_, err := p.Resolve(nil)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestSubRuleDepth(t *testing.T) {
	p := listenerProfile()
	p.SubRules = map[string][]string{"work": {"MATCH,DIRECT"}}
	prev := "work"
	for i := 0; i < MaxSubRuleDepth; i++ {
		name := "t" + string(rune('a'+i))
		p.SubRules[name] = []string{"SUB-RULE,(NETWORK,tcp)," + prev}
		prev = name
	}
	p.Rules[0] = "SUB-RULE,(NETWORK,tcp)," + prev
	if _, err := p.Resolve(nil); err == nil || !strings.Contains(err.Error(), "more than 8 tables deep") {
		t.Fatalf("got %v", err)
	}
}

func TestParseSubRule(t *testing.T) {
	for _, line := range []string{"SUB-RULE,(NETWORK,tcp)", "SUB-RULE,NETWORK,tcp,x", "SUB-RULE,(),x", "SUB-RULE,(NETWORK,tcp),a,b"} {
		if _, err := ParseRule(line); err == nil {
			t.Errorf("%s: no error", line)
		}
	}
	r, err := ParseRule("sub-rule, (IN-PORT,7900-7910) , work")
	if err != nil || r.Sub != "work" || r.Policy != "" || r.Conditions[0].Type != RuleInboundPort {
		t.Fatalf("%+v %v", r, err)
	}
}
