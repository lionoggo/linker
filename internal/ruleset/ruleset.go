// Package ruleset reads the rule lists people subscribe to (Surge RULE-SET
// and DOMAIN-SET lists, Clash rule-providers, sing-box rule sets) and turns
// them into one sing-box rule set the core can load from a file. It is
// pure: no network, no core.
package ruleset

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net"
	"runtime/debug"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Formats of a converted list, as sing-box names them.
const (
	FormatBinary = "binary" // .srs, kept as is
	FormatSource = "source" // sing-box JSON
)

// List is a converted rule list.
type List struct {
	// Format is FormatBinary (Data is the .srs as fetched) or FormatSource.
	Format string
	// Data is what to write to the rule-set file.
	Data []byte
	// Kind names what was read: "sing-box binary", "sing-box", "clash",
	// "surge" (classical lines) or "domains" (a plain domain list).
	Kind string
	// Rules counts the entries kept; Skipped those Linker cannot express
	// (USER-AGENT, URL-REGEX, AND/OR, ...).
	Rules, Skipped int
}

// Set is a converted list as sing-box headless rules: within one rule,
// domain and IP fields match if any matches; a set matches if any of its
// rules matches.
type Set struct {
	Rules []SetRule
}

// SetRule is one headless rule.
type SetRule struct {
	Domain, DomainSuffix, DomainKeyword, DomainRegex, IPCIDR []string
	ProcessName, ProcessPath                                 []string
	Port                                                     []uint16
	PortRange                                                []string
}

// CompileBinary, when set, writes a Set as a sing-box binary rule set
// (.srs). The embedded core registers it (internal/core/singbox), so
// converted lists are stored in the binary form, which the core loads
// with a small fraction of the memory a JSON source rule set needs. This
// package stays free of sing-box.
var CompileBinary func(Set) ([]byte, error)

// CheckBinary, when set, reads a sing-box binary rule set (.srs) through
// and reports whether it is whole and well formed. The embedded core
// registers it too; without it a .srs is only recognised by its header.
var CheckBinary func([]byte) error

// Empty is a valid source rule set that matches nothing, used until a
// list's first download.
var Empty = []byte(`{"version":2,"rules":[{"domain":["linker.invalid"]}]}`)

// Convert reads a fetched list in any supported format.
func Convert(body []byte) (*List, error) {
	if len(body) > 1<<20 {
		// A large list (geosite-sized ones hold 100k entries) makes a
		// lot of short-lived garbage: collect it eagerly and hand the
		// memory back, so converting does not raise the process's peak
		// (a router may have 128 MB in all). It happens rarely.
		defer debug.SetGCPercent(debug.SetGCPercent(10))
		defer debug.FreeOSMemory()
	}
	b := bytes.TrimSpace(bytes.TrimPrefix(body, []byte("\xef\xbb\xbf")))
	if len(b) == 0 {
		return nil, fmt.Errorf("the list is empty")
	}
	if bytes.HasPrefix(b, []byte("SRS")) {
		if CheckBinary != nil {
			if err := CheckBinary(body); err != nil {
				return nil, fmt.Errorf("not a readable sing-box rule set: %w", err)
			}
		}
		return &List{Format: FormatBinary, Data: body, Kind: "sing-box binary", Rules: -1}, nil
	}
	if b[0] == '{' {
		var src struct {
			Version int               `json:"version"`
			Rules   []json.RawMessage `json:"rules"`
		}
		if err := json.Unmarshal(b, &src); err != nil {
			return nil, fmt.Errorf("JSON list: %w", err)
		}
		if src.Version == 0 || src.Rules == nil {
			return nil, fmt.Errorf("JSON list is not a sing-box rule set (no version and rules)")
		}
		return &List{Format: FormatSource, Data: b, Kind: "sing-box", Rules: len(src.Rules)}, nil
	}
	kind := "surge"
	var items []string
	if payload, ok := clashPayload(b); ok {
		kind, items = "clash", payload
	} else {
		for _, line := range strings.Split(string(b), "\n") {
			items = append(items, line)
		}
	}
	var a acc
	classical := false
	for _, it := range items {
		it = strings.TrimSpace(it)
		if i := strings.Index(it, "#"); i == 0 || (i > 0 && kind == "clash") {
			it = strings.TrimSpace(it[:i])
		}
		if strings.HasPrefix(it, "//") || strings.HasPrefix(it, ";") {
			continue
		}
		it = strings.Trim(it, `'"`)
		if it == "" {
			continue
		}
		if strings.Contains(it, ",") {
			classical = true
			a.classical(it)
			continue
		}
		a.bare(it)
	}
	if !classical && kind == "surge" {
		kind = "domains"
	}
	if a.rules() == 0 {
		return nil, fmt.Errorf("no rules Linker understands in the list (%d skipped)", a.skipped)
	}
	set := a.set()
	a.seen = nil // let the dedup map go before the output is built
	if CompileBinary != nil {
		data, err := CompileBinary(set)
		if err != nil {
			return nil, err
		}
		return &List{Format: FormatBinary, Data: data, Kind: kind, Rules: a.rules(), Skipped: a.skipped}, nil
	}
	data, err := set.json()
	if err != nil {
		return nil, err
	}
	return &List{Format: FormatSource, Data: data, Kind: kind, Rules: a.rules(), Skipped: a.skipped}, nil
}

// clashPayload reads a Clash rule-provider file (YAML with payload:).
func clashPayload(b []byte) ([]string, bool) {
	if !bytes.Contains(b, []byte("payload:")) {
		return nil, false
	}
	var y struct {
		Payload []string `yaml:"payload"`
	}
	if err := yaml.Unmarshal(b, &y); err != nil || y.Payload == nil {
		return nil, false
	}
	return y.Payload, true
}

type acc struct {
	domain, suffix, keyword, regex, cidr, process, processPath []string
	ports                                                      []int
	portRanges                                                 []string
	skipped                                                    int
	seen                                                       map[seenKey]struct{}
}

// seenKey is one value in one of acc's lists, for dropping duplicates
// without building a key string per entry.
type seenKey struct {
	list *[]string
	v    string
}

func (a *acc) add(list *[]string, v string) {
	if a.seen == nil {
		a.seen = map[seenKey]struct{}{}
	}
	k := seenKey{list, v}
	if _, ok := a.seen[k]; ok {
		return
	}
	a.seen[k] = struct{}{}
	*list = append(*list, v)
}

func (a *acc) rules() int {
	return len(a.domain) + len(a.suffix) + len(a.keyword) + len(a.regex) + len(a.cidr) +
		len(a.process) + len(a.processPath) + len(a.ports) + len(a.portRanges)
}

// bare is a DOMAIN-SET line, a Clash domain/ipcidr payload item, or a CIDR.
func (a *acc) bare(v string) {
	if c, ok := cidr(v); ok {
		a.add(&a.cidr, c)
		return
	}
	switch {
	case strings.HasPrefix(v, "+."):
		a.add(&a.suffix, v[2:])
	case strings.HasPrefix(v, "*."):
		a.add(&a.suffix, v[2:])
	case strings.HasPrefix(v, "."):
		a.add(&a.suffix, v[1:])
	case strings.ContainsAny(v, "*/ "):
		a.skipped++
	default:
		a.add(&a.domain, v)
	}
}

// classical is TYPE,VALUE[,POLICY][,no-resolve]; a policy is ignored (the
// rule that references the list sets it).
func (a *acc) classical(line string) {
	f := strings.Split(line, ",")
	typ, v := strings.ToUpper(strings.TrimSpace(f[0])), strings.TrimSpace(f[1])
	if v == "" {
		a.skipped++
		return
	}
	switch typ {
	case "DOMAIN":
		a.add(&a.domain, v)
	case "DOMAIN-SUFFIX", "HOST-SUFFIX":
		a.add(&a.suffix, strings.TrimPrefix(v, "."))
	case "DOMAIN-KEYWORD", "HOST-KEYWORD":
		a.add(&a.keyword, v)
	case "DOMAIN-REGEX":
		a.add(&a.regex, v)
	case "DOMAIN-WILDCARD":
		if strings.HasPrefix(v, "*.") && !strings.Contains(v[2:], "*") {
			a.add(&a.suffix, v[2:])
		} else {
			a.skipped++
		}
	case "IP-CIDR", "IP-CIDR6", "IP6-CIDR":
		if c, ok := cidr(v); ok {
			a.add(&a.cidr, c)
		} else {
			a.skipped++
		}
	case "PROCESS-NAME":
		a.add(&a.process, v)
	case "PROCESS-PATH":
		a.add(&a.processPath, v)
	case "DST-PORT", "DEST-PORT":
		lo, hi, ok := strings.Cut(v, "-")
		if !ok {
			lo, hi, ok = strings.Cut(v, ":")
		}
		if ok {
			l, e1 := strconv.Atoi(lo)
			h, e2 := strconv.Atoi(hi)
			if e1 == nil && e2 == nil && l > 0 && l <= h && h < 65536 {
				a.portRanges = append(a.portRanges, fmt.Sprintf("%d:%d", l, h))
				return
			}
		} else if n, err := strconv.Atoi(v); err == nil && n > 0 && n < 65536 {
			a.ports = append(a.ports, n)
			return
		}
		a.skipped++
	default:
		a.skipped++
	}
}

func cidr(v string) (string, bool) {
	if _, n, err := net.ParseCIDR(v); err == nil {
		return n.String(), true
	}
	if ip := net.ParseIP(v); ip != nil {
		if ip.To4() != nil {
			return ip.String() + "/32", true
		}
		return ip.String() + "/128", true
	}
	return "", false
}

// set builds the rule set. Within one sing-box rule, domain and IP fields
// match if any matches, but process and port fields must all match too, so
// those go into rules of their own (rules of a set match if any matches).
func (a *acc) set() Set {
	var out Set
	if dest := (SetRule{Domain: a.domain, DomainSuffix: a.suffix, DomainKeyword: a.keyword, DomainRegex: a.regex, IPCIDR: a.cidr}); len(a.domain)+len(a.suffix)+len(a.keyword)+len(a.regex)+len(a.cidr) > 0 {
		out.Rules = append(out.Rules, dest)
	}
	if len(a.process) > 0 {
		out.Rules = append(out.Rules, SetRule{ProcessName: a.process})
	}
	if len(a.processPath) > 0 {
		out.Rules = append(out.Rules, SetRule{ProcessPath: a.processPath})
	}
	if len(a.ports) > 0 {
		ports := make([]uint16, len(a.ports))
		for i, p := range a.ports {
			ports[i] = uint16(p)
		}
		out.Rules = append(out.Rules, SetRule{Port: ports})
	}
	if len(a.portRanges) > 0 {
		out.Rules = append(out.Rules, SetRule{PortRange: a.portRanges})
	}
	return out
}

// json writes the set as a sing-box source rule set (version 2).
func (set Set) json() ([]byte, error) {
	type obj = map[string]any
	rules := make([]obj, 0, len(set.Rules))
	for _, r := range set.Rules {
		m := obj{}
		put := func(k string, v []string) {
			if len(v) > 0 {
				m[k] = v
			}
		}
		put("domain", r.Domain)
		put("domain_suffix", r.DomainSuffix)
		put("domain_keyword", r.DomainKeyword)
		put("domain_regex", r.DomainRegex)
		put("ip_cidr", r.IPCIDR)
		put("process_name", r.ProcessName)
		put("process_path", r.ProcessPath)
		if len(r.Port) > 0 {
			m["port"] = r.Port
		}
		put("port_range", r.PortRange)
		rules = append(rules, m)
	}
	return json.Marshal(obj{"version": 2, "rules": rules})
}
