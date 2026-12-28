package rulematch

import "testing"

func TestCompare(t *testing.T) {
	domains := func(v ...string) []Rule { return []Rule{{Domain: v}} }
	suffixes := func(v ...string) []Rule { return []Rule{{DomainSuffix: v}} }
	ips := func(v ...string) []Rule { return []Rule{{IPCIDR: v}} }
	for _, c := range []struct {
		name     string
		old, new []Rule
		want     Diff
	}{
		{"same", domains("a.example", "b.example"), domains("b.example", "a.example"), Diff{Old: 2, Kept: 2, New: 2}},
		{"first copy", nil, domains("a.example"), Diff{New: 1}},
		{"case", []Rule{{Domain: []string{"A.Example"}, DomainSuffix: []string{"B.example"}, DomainKeyword: []string{"Ads"}}},
			[]Rule{{Domain: []string{"a.example"}, DomainSuffix: []string{"b.EXAMPLE"}, DomainKeyword: []string{"ads"}}}, Diff{Old: 3, Kept: 3, New: 3}},
		{"moved to another rule", []Rule{{Domain: []string{"a.example"}, IPCIDR: []string{"10.0.0.0/8"}}},
			[]Rule{{IPCIDR: []string{"10.0.0.0/8"}}, {Domain: []string{"a.example"}}}, Diff{Old: 2, Kept: 2, New: 2}},

		{"domain under a suffix", domains("a.b.example.com", "example.com"), suffixes("example.com"), Diff{Old: 2, Kept: 2, New: 1}},
		{"suffix under a suffix", suffixes("a.example.com"), suffixes("example.com"), Diff{Old: 1, Kept: 1, New: 1}},
		{"not a label boundary", domains("notexample.com"), suffixes("example.com"), Diff{Old: 1, New: 1}},
		{"suffix narrowed to the name", suffixes("example.com"), domains("example.com"), Diff{Old: 1, New: 1}},
		{"suffix narrowed to a subdomain", suffixes("example.com"), suffixes("a.example.com"), Diff{Old: 1, New: 1}},

		// ".example.com" is its subdomains only.
		{"subdomains only, same", suffixes(".example.com"), suffixes(".example.com"), Diff{Old: 1, Kept: 1, New: 1}},
		{"subdomains only, widened", suffixes(".example.com"), suffixes("example.com"), Diff{Old: 1, Kept: 1, New: 1}},
		{"suffix narrowed to subdomains only", suffixes("example.com"), suffixes(".example.com"), Diff{Old: 1, New: 1}},
		{"name lost, subdomain kept", domains("example.com", "a.example.com"), suffixes(".example.com"), Diff{Old: 2, Kept: 1, New: 1}},
		{"suffix written as two", suffixes("example.com"), []Rule{{Domain: []string{"example.com"}, DomainSuffix: []string{".example.com"}}}, Diff{Old: 1, Kept: 1, New: 2}},

		{"IPv4 in a wider range", ips("10.1.2.0/24", "10.1.3.4", "192.0.2.0/24"), ips("10.1.0.0/16", "192.0.2.0/24"), Diff{Old: 3, Kept: 3, New: 2}},
		{"IPv6 in a wider range", ips("2607:6bc0:11::/48"), ips("2607:6bc0::/32"), Diff{Old: 1, Kept: 1, New: 1}},
		{"IPv4 lost", ips("10.1.2.0/24", "10.1.3.0/24"), ips("10.1.2.0/24"), Diff{Old: 2, Kept: 1, New: 1, LostIP: 1}},
		{"IPv6 lost", ips("2001:db8::/32"), ips("2001:db9::/32", "0.0.0.0/0"), Diff{Old: 1, New: 2, LostIP: 1}},
		{"IP narrowed", ips("10.0.0.0/8"), ips("10.0.0.0/9"), Diff{Old: 1, New: 1, LostIP: 1}},

		{"nothing a host can be", []Rule{{Domain: []string{"*.foo.com", "<div>", "||ads^", "404:NotFound", "^$", ""}, DomainSuffix: []string{"a*b.com", "."}}},
			[]Rule{{Domain: []string{"</html>", "a b"}}}, Diff{}},
		{"keywords and regexes as written", []Rule{{DomainKeyword: []string{"google", "ads"}, DomainRegex: []string{`^a\d+\.`, `^b`}}},
			[]Rule{{DomainKeyword: []string{"goog", "ads"}, DomainRegex: []string{`^a\d+\.`, `^B`}}}, Diff{Old: 4, Kept: 2, New: 4}},
		{"keyword is not a domain", []Rule{{DomainKeyword: []string{"ads"}}}, domains("ads"), Diff{Old: 1, New: 1}},

		{"rules with other conditions", []Rule{{Domain: []string{"a.example"}, Other: true}, {Domain: []string{"b.example"}}},
			[]Rule{{Other: true}, {Domain: []string{"b.example"}}}, Diff{Old: 1, Kept: 1, New: 1, Other: true}},
		{"only the old copy has other conditions", []Rule{{Other: true}}, domains("a.example"), Diff{New: 1}},
	} {
		if got := Compare(c.old, c.new); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}
