package route

import "testing"

func TestExplainMACUnknownDoesNotMatch(t *testing.T) {
	r := resolved(t, "rules: [\"SRC-MAC,02:00:00:00:00:01,REJECT\", \"MATCH,DIRECT\"]\n")
	for _, tc := range []struct{ mac, node string }{{"", "DIRECT"}, {"02:00:00:00:00:02", "DIRECT"}, {"02-00-00-00-00-01", "REJECT"}} {
		ex, err := Explain(r, Request{Host: "example.test", SrcMAC: tc.mac}, nil, false)
		if err != nil || ex.Node != tc.node {
			t.Fatal(tc, ex, err)
		}
	}
}
