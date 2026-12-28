package unlock

import (
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"
)

const okTarget = `  - id: svc
    name: Svc
    category: streaming
    steps:
      - request: {url: "https://www.svc.com/a"}
        rules:
          - {status: [200], result: available}
`

func list(targets string) string { return "version: 1\ntargets:\n" + targets }

// Every limit of section 4 refuses the whole list, saying why.
func TestLoaderLimits(t *testing.T) {
	if _, err := Parse([]byte(list(okTarget))); err != nil {
		t.Fatalf("a good list: %v", err)
	}
	rule := func(r string) string {
		return list(strings.Replace(okTarget, "{status: [200], result: available}", r, 1))
	}
	req := func(r string) string {
		return list(strings.Replace(okTarget, `{url: "https://www.svc.com/a"}`, r, 1))
	}
	many := func(n int, item string) string {
		var b strings.Builder
		for i := range n {
			fmt.Fprintf(&b, item, i)
		}
		return b.String()
	}
	steps := strings.Repeat(`      - request: {url: "https://www.svc.com/a"}
        rules:
          - {status: [200], next: true}
`, 9)
	cases := map[string]string{
		"other version":        strings.Replace(list(okTarget), "version: 1", "version: 2", 1),
		"no version":           strings.Replace(list(okTarget), "version: 1\n", "", 1),
		"unknown key":          list(okTarget + "    color: red\n"),
		"unknown rule key":     rule("{status: [200], result: available, cookie: x}"),
		"two documents":        list(okTarget) + "---\nversion: 1\n",
		"empty":                "",
		"no services":          "version: 1\ntargets: []\n",
		"POST":                 req(`{method: POST, url: "https://www.svc.com/a"}`),
		"http":                 req(`{url: "http://www.svc.com/a"}`),
		"port":                 req(`{url: "https://www.svc.com:8443/a"}`),
		"IP address":           req(`{url: "https://1.2.3.4/a"}`),
		"IPv6 address":         req(`{url: "https://[2001:db8::1]/a"}`),
		"localhost":            req(`{url: "https://localhost/a"}`),
		"private name":         req(`{url: "https://router.lan/a"}`),
		"link-local name":      req(`{url: "https://printer.local/a"}`),
		"single label":         req(`{url: "https://intranet/a"}`),
		"cookie header":        req(`{url: "https://www.svc.com/a", header: {Cookie: "a=b"}}`),
		"authorization header": req(`{url: "https://www.svc.com/a", header: {Authorization: "Bearer x"}}`),
		"header with newline":  req(`{url: "https://www.svc.com/a", header: {Referer: "a\nX-Evil: 1"}}`),
		"body over 1 MB":       req(`{url: "https://www.svc.com/a", max_body: 1048577}`),
		"bad expression":       rule(`{body: "(", result: available}`),
		"long expression":      rule(`{body: "` + strings.Repeat("a", MaxPattern+1) + `", result: available}`),
		// Short text, huge program: minutes on a 1 MB page.
		"big repeat":              rule(`{body: "` + strings.Repeat("[a-z]{999}", 45) + `X", result: available}`),
		"nested repeats":          rule(`{body: "(([a-z]{99}){99}){99}", result: available}`),
		"large program":           rule(`{body: "` + strings.Repeat("[a-z]{60}", 3) + `", result: available}`),
		"no condition":            rule(`{result: available}`),
		"result and next":         rule(`{status: [200], result: available, next: true}`),
		"neither result nor next": rule(`{status: [200]}`),
		"unknown result":          rule(`{status: [200], result: maybe}`),
		"bad status":              rule(`{status: [42], result: available}`),
		"region without group":    rule(`{status: [200], result: available, region: {from: body, pattern: "[A-Z]{2}"}}`),
		"region from nowhere":     rule(`{status: [200], result: available, region: {from: cookie, pattern: "([A-Z]{2})"}}`),
		"region on unknown":       rule(`{status: [200], result: unknown, region: {from: body, pattern: "([A-Z]{2})"}}`),
		"header without name":     rule(`{header: {pattern: "x"}, result: available}`),
		"too many steps":          list(strings.Replace(okTarget, "    steps:\n", "    steps:\n"+steps, 1)),
		"too many services":       list(many(MaxTargets+1, strings.Replace(okTarget, "id: svc", "id: svc%d", 1))),
		"duplicate id":            list(okTarget + okTarget),
		"bad id":                  list(strings.Replace(okTarget, "id: svc", "id: Svc!", 1)),
		"bad category":            list(strings.Replace(okTarget, "category: streaming", "category: games", 1)),
		"too many lookups":        list(okTarget + "    region:\n" + strings.Repeat(`      - {request: {url: "https://www.svc.com/r"}, from: body, pattern: "([A-Z]{2})"}`+"\n", MaxLookups+1)),
		"lookup to an address":    list(okTarget + "    region:\n      - {request: {url: \"https://10.0.0.1/r\"}, from: body, pattern: \"([A-Z]{2})\"}\n"),
		"lowercase region":        list(okTarget + "    supported_regions: [us]\n"),
		"both region lists":       list(okTarget + "    supported_regions: [US]\n    blocked_regions: [CN]\n"),
		"over 256 KB":             list(okTarget) + "# " + strings.Repeat("x", MaxListBytes),
	}
	for name, text := range cases {
		if _, err := Parse([]byte(text)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestNormRegion(t *testing.T) {
	for in, want := range map[string]string{"us": "US", "JP": "JP", "uk": "GB", "USA": "US", "HKG": "HK", "GBR": "GB", "T1": "", "XX1": "", "": "", "ZZZ": ""} {
		if got := normRegion(in); got != want {
			t.Errorf("normRegion(%q) = %q, want %q", in, got, want)
		}
	}
	if len(alpha3) < 245 {
		t.Fatalf("alpha3 has %d codes", len(alpha3))
	}
	seen := map[string]string{}
	for a3, a2 := range alpha3 {
		if prev, ok := seen[a2]; ok {
			t.Errorf("%s and %s both map to %s", prev, a3, a2)
		}
		seen[a2] = a3
	}
}

// The largest expression a list may hold costs about as much as ten small
// ones: matching time grows with the compiled program (about 3 ms a step
// on 330 KB without the race detector, so 0.4 s for the largest, 1.3 s on
// a full 1 MB page; a 500-step program took 5.6 s). The test compares it
// with a small reference expression timed on the same machine and build,
// since a fixed time limit depends on the runner and the race detector
// (15-50× slower): a 20 s limit failed on a slower Mac.
func TestLargestAllowedExpressionIsCheap(t *testing.T) {
	// Grow the expression until the next step would be refused.
	var p string
	for n := 1; ; n++ {
		q := strings.Repeat("[a-z]{9}", n) + "X"
		if _, err := pattern(q); err != nil {
			break
		}
		p = q
	}
	re, err := pattern(p)
	if err != nil || re == nil {
		t.Fatalf("%q: %v", p, err)
	}
	ref, err := pattern("[a-z]{9}X") // 12 steps
	if err != nil {
		t.Fatal(err)
	}
	page := []byte(strings.Repeat("abcdefghij", 1<<13)) // 82 KB, no match
	cost := func(re *regexp.Regexp) time.Duration {
		best := time.Duration(1<<63 - 1)
		for i := 0; i < 2; i++ {
			start := time.Now()
			re.Find(page)
			best = min(best, time.Since(start))
		}
		return best
	}
	small, large := cost(ref), cost(re)
	// About 10× today (120 steps); 25× leaves room for noise and fails
	// once the limit allows programs more than about twice as large.
	if ratio := float64(large) / float64(small); ratio > 25 {
		t.Fatalf("%d-byte expression took %v on 82 KB, %.0f× the reference's %v", len(p), large, ratio, small)
	} else {
		t.Logf("%d-byte expression: %v on 82 KB, %.1f× the reference's %v", len(p), large, ratio, small)
	}
}

// Many expressions each within the limit still add up to a refused list.
func TestListProgramBudget(t *testing.T) {
	var b strings.Builder
	b.WriteString("version: 1\ntargets:\n")
	for i := 0; i < 10; i++ {
		fmt.Fprintf(&b, "  - id: s%d\n    name: S%d\n    category: other\n    steps:\n      - request: {url: \"https://www.svc%d.com/\"}\n        rules:\n", i, i, i)
		for j := 0; j < 16; j++ { // 10 services × 16 rules × about 23 steps
			fmt.Fprintf(&b, "          - {body: \"%s%d\", result: available}\n", strings.Repeat("[a-z]", 20), j)
		}
	}
	if _, err := Parse([]byte(b.String())); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("over budget: %v", err)
	}
	bl, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	if n := bl.programSize(); n > MaxListProgram/2 {
		t.Fatalf("built-in list uses %d of %d", n, MaxListProgram)
	}
}
