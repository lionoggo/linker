package compile

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/profile"
)

const listenerYAML = base + `listen: 127.0.0.1:7890
listeners:
  - {name: work, type: mixed, listen: 127.0.0.1:7900, rules: work}
  - {name: game, type: socks, listen: 0.0.0.0:7901, policy: Proxy, users: [{username: u, password: secret-pw}]}
  - {name: open, type: http, listen: 0.0.0.0:7902}
sub_rules:
  work:
    - DOMAIN-SUFFIX,corp.example.com,Proxy
    - SUB-RULE,(NETWORK,udp),inner
  inner:
    - DOMAIN,u.example.com,REJECT
    - MATCH,Proxy
rules:
  - SUB-RULE,(DOMAIN-SUFFIX,example.io),inner
  - IN-PORT,7900-7901,REJECT
  - IN-TYPE,http,REJECT
  - MATCH,DIRECT
`

func compact(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func TestListenersCompile(t *testing.T) {
	p, err := profile.Parse([]byte(listenerYAML))
	if err != nil {
		t.Fatal(err)
	}
	r, err := p.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := SingBox(r, Options{})
	if err != nil {
		t.Fatal(err)
	}
	var ins []string
	for _, in := range res.Config["inbounds"].([]any) {
		ins = append(ins, compact(in))
	}
	all := strings.Join(ins, "\n")
	for _, want := range []string{
		`{"listen":"127.0.0.1","listen_port":7900,"tag":"listener:work","type":"mixed"}`,
		`{"listen":"0.0.0.0","listen_port":7901,"tag":"listener:game","type":"socks","users":[{"password":"secret-pw","username":"u"}]}`,
		`{"listen":"0.0.0.0","listen_port":7902,"tag":"listener:open","type":"http"}`,
	} {
		if !strings.Contains(all, want) {
			t.Errorf("inbounds lack %s:\n%s", want, all)
		}
	}
	var got []string
	for i, rule := range rules(res.Config)[2:] {
		layer := ""
		if res.RuleLayer != nil {
			layer = res.RuleLayer[i+2]
		}
		got = append(got, compact(rule)+" "+layer)
	}
	want := []string{
		// The work listener's table, then its SUB-RULE's table; no MATCH in
		// work, so what it leaves goes on to the main rules.
		`{"action":"route","mode":"and","outbound":"Proxy","rules":[{"inbound":["listener:work"]},{"domain_suffix":"corp.example.com"}],"type":"logical"} sub_rules:work`,
		`{"action":"reject","mode":"and","rules":[{"inbound":["listener:work"]},{"network":"udp"},{"domain":"u.example.com"}],"type":"logical"} sub_rules:inner`,
		`{"action":"route","mode":"and","outbound":"Proxy","rules":[{"inbound":["listener:work"]},{"network":"udp"}],"type":"logical"} sub_rules:inner`,
		`{"action":"route","inbound":["listener:game"],"outbound":"Proxy"} `,
		// The main rules: SUB-RULE in place.
		`{"action":"reject","mode":"and","rules":[{"domain_suffix":"example.io"},{"domain":"u.example.com"}],"type":"logical"} sub_rules:inner`,
		`{"action":"route","mode":"and","outbound":"Proxy","rules":[{"domain_suffix":"example.io"}],"type":"logical"} sub_rules:inner`,
		`{"action":"reject","inbound":["listener:work","listener:game"]} `,
		`{"action":"reject","inbound":["listener:open"]} `,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("route rules:\n%s", strings.Join(got, "\n"))
	}
	if !strings.Contains(strings.Join(res.Warnings, "\n"), "listener open listens on 0.0.0.0:7902 without a password") {
		t.Errorf("warnings %v", res.Warnings)
	}
	if strings.Contains(strings.Join(res.Warnings, "\n"), "secret-pw") {
		t.Error("a warning shows a password")
	}
	// Phones: no listener inbounds, IN-* rules never match.
	mres, err := SingBox(r, Options{Platform: PlatformIOS})
	if err != nil {
		t.Fatal(err)
	}
	if b := string(mres.JSON()); strings.Contains(b, "listener:") {
		t.Fatalf("iOS config has listeners:\n%s", b)
	}
	if !strings.Contains(strings.Join(mres.Warnings, "\n"), "listeners are not opened on phones") {
		t.Errorf("iOS warnings %v", mres.Warnings)
	}
}
