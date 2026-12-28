package srsread

import (
	"testing"

	"github.com/chenhg5/linker/internal/rulematch"
	"github.com/chenhg5/linker/internal/ruleset"
)

// Rule list copies are compared in the binary form (daemon, before an
// update replaces a copy). It merges adjacent IP ranges, so ranges written
// differently are not lost, and a missing one still is.
func TestCompareBinaryCopies(t *testing.T) {
	list := func(body string) []rulematch.Rule {
		t.Helper()
		l, err := ruleset.Convert([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		if l.Format != ruleset.FormatBinary {
			t.Fatalf("format %s", l.Format)
		}
		rules, err := rulematch.Read(l.Data, l.Format)
		if err != nil {
			t.Fatal(err)
		}
		return rules
	}
	source := func(src string) []rulematch.Rule {
		t.Helper()
		b, err := Compile([]byte(src))
		if err != nil {
			t.Fatal(err)
		}
		rules, err := rulematch.Read(b, ruleset.FormatBinary)
		if err != nil {
			t.Fatal(err)
		}
		return rules
	}
	const halves = "IP-CIDR,1.2.2.0/24\nIP-CIDR,1.2.3.0/24\nIP-CIDR6,2001:db8::/33\nIP-CIDR6,2001:db8:8000::/33\n"
	const whole = "IP-CIDR,1.2.2.0/23\nIP-CIDR6,2001:db8::/32\n"
	for _, c := range []struct {
		name     string
		old, new []rulematch.Rule
		want     rulematch.Diff
	}{
		{"halves merged", list(halves), list(whole), rulematch.Diff{Old: 2, Kept: 2, New: 2}},
		{"range split", list(whole), list(halves), rulematch.Diff{Old: 2, Kept: 2, New: 2}},
		// 1.2.1.0-1.2.4.255 is written as three ranges, none of them 1.2.2.0/24.
		{"inside a longer run", list("IP-CIDR,1.2.2.0/24\n"), list("IP-CIDR,1.2.1.0/24\nIP-CIDR,1.2.2.0/24\nIP-CIDR,1.2.3.0/24\nIP-CIDR,1.2.4.0/24\n"), rulematch.Diff{Old: 1, Kept: 1, New: 3}},
		{"half lost", list(halves), list("IP-CIDR,1.2.2.0/24\nIP-CIDR6,2001:db8::/32\n"), rulematch.Diff{Old: 2, Kept: 1, New: 2, LostIP: 1}},
		{"list and sing-box source", list("DOMAIN,a.example\nDOMAIN-SUFFIX,b.example\nDOMAIN-KEYWORD,ads\n" + halves),
			source(`{"version":2,"rules":[{"domain":["a.example","b.example"],"domain_suffix":[".b.example"],"domain_keyword":["ads"]},{"ip_cidr":["1.2.2.0/23","2001:db8::/32"]}]}`),
			rulematch.Diff{Old: 5, Kept: 5, New: 5}},
		{"process rules", list("DOMAIN,a.example\n"), list("DOMAIN,a.example\nPROCESS-NAME,curl\nDST-PORT,443\n"), rulematch.Diff{Old: 1, Kept: 1, New: 1, Other: true}},
	} {
		if got := rulematch.Compare(c.old, c.new); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}
