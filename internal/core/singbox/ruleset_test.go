package singbox

import (
	"bytes"
	"fmt"
	"math/rand"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/sagernet/sing-box/common/srs"

	"github.com/chenhg5/linker/internal/ruleset"
)

func TestConvertedListsAreBinary(t *testing.T) {
	l, err := ruleset.Convert([]byte("DOMAIN-SUFFIX,openai.com\nDOMAIN,chat.example\nIP-CIDR,1.2.3.0/24\nPROCESS-NAME,ChatGPT\nDST-PORT,443\n"))
	if err != nil {
		t.Fatal(err)
	}
	if l.Format != ruleset.FormatBinary || l.Rules != 5 {
		t.Fatalf("format %s, rules %d", l.Format, l.Rules)
	}
	compat, err := srs.Read(bytes.NewReader(l.Data), false)
	if err != nil {
		t.Fatal(err)
	}
	set, err := compat.Upgrade()
	if err != nil {
		t.Fatal(err)
	}
	// Domains come back as a matcher and addresses as an IP set.
	var matches []string
	var process []string
	var ports []uint16
	for _, r := range set.Rules {
		o := r.DefaultOptions
		if o.DomainMatcher != nil {
			for _, d := range []string{"openai.com", "api.openai.com", "chat.example", "other.example"} {
				if o.DomainMatcher.Match(d) {
					matches = append(matches, d)
				}
			}
		}
		if o.IPSet != nil && o.IPSet.Contains(netip.MustParseAddr("1.2.3.4")) && !o.IPSet.Contains(netip.MustParseAddr("1.2.4.4")) {
			matches = append(matches, "1.2.3.4")
		}
		process = append(process, o.ProcessName...)
		ports = append(ports, o.Port...)
	}
	if !slices.Equal(matches, []string{"openai.com", "api.openai.com", "chat.example", "1.2.3.4"}) ||
		!slices.Equal(process, []string{"ChatGPT"}) || !slices.Equal(ports, []uint16{443}) {
		t.Fatalf("read back: %v %v %v", matches, process, ports)
	}
	if len(set.Rules) != 3 {
		t.Fatalf("%d rules: process and port must be rules of their own", len(set.Rules))
	}
}

// TestLargeListMemory guards the reason lists are binary: a core loads a
// geosite-sized list (100k domains, 8k CIDRs) at every start and reload,
// and from JSON that costs about 300 MB of allocations, which a 128 MB
// router cannot afford; from the binary form under 10 MB. Converting is
// rarer and costs more than the JSON form did (sing's domain index builder
// keeps a node per character while it runs), so it is only bounded.
func TestLargeListMemory(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	var b strings.Builder
	for i := 0; i < 100000; i++ {
		fmt.Fprintf(&b, "DOMAIN-SUFFIX,%08x%d.example\n", r.Uint32(), i)
	}
	for i := 0; i < 8000; i++ {
		fmt.Fprintf(&b, "IP-CIDR,%d.%d.%d.0/24\n", 1+i/65536, (i/256)%256, i%256)
	}
	body := []byte(b.String())
	allocated := func(fn func()) uint64 {
		runtime.GC()
		var m0, m1 runtime.MemStats
		runtime.ReadMemStats(&m0)
		fn()
		runtime.ReadMemStats(&m1)
		return (m1.TotalAlloc - m0.TotalAlloc) >> 20
	}
	var l *ruleset.List
	var err error
	conv := allocated(func() { l, err = ruleset.Convert(body) })
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "big.srs")
	if err := os.WriteFile(path, l.Data, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := fmt.Sprintf(`{"log":{"level":"error"},"inbounds":[{"type":"mixed","listen":"127.0.0.1","listen_port":%d}],
"outbounds":[{"type":"direct","tag":"DIRECT"}],
"route":{"rule_set":[{"type":"local","tag":"big","format":"binary","path":%q}],"rules":[{"rule_set":"big","action":"route","outbound":"DIRECT"}],"final":"DIRECT"}}`, freePort(t), path)
	c := New()
	start := allocated(func() { err = c.Start([]byte(cfg)) })
	if err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	t.Logf("convert: %d MB allocated, %d KB written; core start: %d MB allocated", conv, len(l.Data)/1024, start)
	if conv > 300 || start > 40 {
		t.Fatalf("too much memory: convert %d MB, core start %d MB", conv, start)
	}
}

// A .srs cut short or damaged is not taken for a rule set: Convert, which
// checks every download, refuses it (the copy from before is kept).
func TestConvertChecksBinaryRuleSets(t *testing.T) {
	good, err := ruleset.Convert([]byte("DOMAIN-SUFFIX,example.com\nDOMAIN,a.example.org\n"))
	if err != nil || good.Format != ruleset.FormatBinary {
		t.Fatalf("convert: %v %+v", err, good)
	}
	if l, err := ruleset.Convert(good.Data); err != nil || l.Kind != "sing-box binary" {
		t.Fatalf("a whole .srs: %v %+v", err, l)
	}
	for name, bad := range map[string][]byte{
		"cut short": good.Data[:len(good.Data)/2],
		"damaged":   append(append([]byte{}, good.Data[:8]...), bytes.Repeat([]byte{0xff}, 64)...),
		"header":    []byte("SRS"),
	} {
		if _, err := ruleset.Convert(bad); err == nil {
			t.Errorf("%s .srs accepted", name)
		}
	}
}
