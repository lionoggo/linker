package srsread

import (
	"bytes"
	"testing"

	"github.com/sagernet/sing-box/common/srs"
)

// A source (JSON) rule set is written as a binary one with the same rules.
func TestCompile(t *testing.T) {
	src := []byte(`{"version":2,"rules":[
		{"domain":["claude.ai"],"domain_suffix":["openai.com"],"domain_keyword":["nflx"],"domain_regex":["^cdn\\."]},
		{"ip_cidr":["10.0.0.0/8"],"port":[443],"port_range":["1000:2000"],"process_name":["curl"],"invert":true},
		{"type":"logical","mode":"and","rules":[{"network":"udp"},{"domain_suffix":["example.com"]}]}]}`)
	out, err := Compile(src)
	if err != nil {
		t.Fatal(err)
	}
	// The same bytes each time: an unchanged download reloads nothing.
	if again, err := Compile(src); err != nil || !bytes.Equal(again, out) {
		t.Fatalf("compiling twice gave different bytes: %v", err)
	}
	set, err := srs.Read(bytes.NewReader(out), true)
	if err != nil {
		t.Fatal(err)
	}
	rules := set.Options.Rules
	if set.Version != 2 || len(rules) != 3 {
		t.Fatalf("version %d, %d rules", set.Version, len(rules))
	}
	if d := rules[0].DefaultOptions; len(d.Domain) != 1 || len(d.DomainSuffix) != 1 || len(d.DomainKeyword) != 1 || len(d.DomainRegex) != 1 {
		t.Errorf("domain rule: %+v", d)
	}
	if d := rules[1].DefaultOptions; !d.Invert || len(d.IPCIDR) != 1 || len(d.Port) != 1 || len(d.PortRange) != 1 || len(d.ProcessName) != 1 {
		t.Errorf("address rule: %+v", d)
	}
	if l := rules[2].LogicalOptions; l.Mode != "and" || len(l.Rules) != 2 {
		t.Errorf("logical rule: %+v", l)
	}
}

// What the binary form cannot hold is refused, so the source is kept.
func TestCompileRefuses(t *testing.T) {
	for _, src := range []string{
		`{"version":2,"rules":[{"no_such_condition":["x"]}]}`,
		`{"version":2,"rules":[{"network_is_expensive":true}]}`, // needs version 3
		`{"version":2,"rules":`,
	} {
		if _, err := Compile([]byte(src)); err == nil {
			t.Errorf("%s: compiled", src)
		}
	}
}
