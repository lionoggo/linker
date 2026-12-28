// Package rulematch reads Linker's local rule-set copies for offline
// checks (route explain): which hosts and addresses a set contains. It is
// not part of the Linker Helper, so changing it never needs a Helper
// update.
package rulematch

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strings"

	"github.com/chenhg5/linker/internal/ruleset"
)

// Rule is one rule of a set: its domain and IP conditions, which the core
// matches if any matches. Other: it has another condition (logical,
// invert, port, process, network, ...), which offline checks leave
// undecided.
type Rule struct {
	Domain, DomainSuffix, DomainKeyword, DomainRegex, IPCIDR []string
	Other                                                    bool
}

// ReadBinary, when set, reads a sing-box binary rule set (.srs). The
// embedded core's reader registers it (internal/core/singbox/srsread);
// without it a .srs cannot be read for offline checks.
var ReadBinary func([]byte) ([]Rule, error)

// CompileSource, when set, writes a sing-box source rule set (JSON) as a
// binary one holding the same rules, the form the daemon stores lists in.
// Registered with ReadBinary, and for the same reason kept apart from the
// Helper.
var CompileSource func([]byte) ([]byte, error)

// Matcher is a local rule-set copy read for offline checks (route
// explain): which hosts and addresses it contains.
type Matcher struct {
	rules []matchRule
	// HasIP: some rule has IP ranges.
	HasIP bool
}

type matchRule struct {
	domain   map[string]bool
	suffix   map[string]bool // without the dot: the domain and its subdomains
	dotted   []string        // ".example.com": subdomains only
	keyword  []string
	regex    []*regexp.Regexp
	ip       []netip.Prefix
	hasAddr  bool
	other    bool // a condition that cannot be checked offline
	hasIPset bool
}

// Load reads a local copy in its format (FormatBinary or FormatSource).
func Load(data []byte, format string) (*Matcher, error) {
	set, err := Read(data, format)
	if err != nil {
		return nil, err
	}
	return NewMatcher(set), nil
}

// Read reads the rules of a copy in its format, as Load does.
func Read(data []byte, format string) ([]Rule, error) {
	switch {
	case format == ruleset.FormatSource || (len(bytes.TrimSpace(data)) > 0 && bytes.TrimSpace(data)[0] == '{'):
		return readSource(data)
	case ReadBinary == nil:
		return nil, errors.New("binary rule sets cannot be read here")
	}
	return ReadBinary(data)
}

// NewMatcher prepares a set's rules for matching.
func NewMatcher(rules []Rule) *Matcher {
	m := &Matcher{}
	for _, r := range rules {
		mr := matchRule{domain: map[string]bool{}, suffix: map[string]bool{}, other: r.Other}
		for _, k := range r.DomainKeyword {
			mr.keyword = append(mr.keyword, strings.ToLower(k))
		}
		for _, d := range r.Domain {
			mr.domain[strings.ToLower(d)] = true
		}
		for _, s := range r.DomainSuffix {
			s = strings.ToLower(s)
			if strings.HasPrefix(s, ".") {
				mr.dotted = append(mr.dotted, s)
			} else {
				mr.suffix[s] = true
			}
		}
		for _, re := range r.DomainRegex {
			c, err := regexp.Compile(re)
			if err != nil {
				mr.other = true // the core would not load it either
				continue
			}
			mr.regex = append(mr.regex, c)
		}
		for _, c := range r.IPCIDR {
			if p, err := netip.ParsePrefix(c); err == nil {
				mr.ip = append(mr.ip, p.Masked())
			} else if a, err := netip.ParseAddr(c); err == nil {
				mr.ip = append(mr.ip, netip.PrefixFrom(a, a.BitLen()))
			}
		}
		mr.hasIPset = len(r.IPCIDR) > 0
		mr.hasAddr = len(r.Domain)+len(r.DomainSuffix)+len(r.DomainKeyword)+len(r.DomainRegex) > 0 || mr.hasIPset
		m.HasIP = m.HasIP || mr.hasIPset
		m.rules = append(m.rules, mr)
	}
	return m
}

// Match reports whether a connection to host (a lowercase domain, or ""
// when the destination is an address) with the destination addresses ips
// is in the set: "match", "no-match" or "unknown". ipsKnown says whether
// ips are all the addresses the core would see; when false, a rule that
// could match only by address is unknown. As in sing-box, a rule's domain
// and IP conditions match if any matches; any other condition makes the
// rule unknown here, never a guess. When unknown, why says which:
// "addresses" or "conditions".
func (m *Matcher) Match(host string, ips []netip.Addr, ipsKnown bool) (res, why string) {
	res = "no-match"
	for _, r := range m.rules {
		var addr string
		switch {
		case !r.hasAddr:
			addr = "match"
		case host != "" && r.matchDomain(host):
			addr = "match"
		case r.matchIP(ips):
			addr = "match"
		case r.hasIPset && !ipsKnown:
			addr = "unknown"
		default:
			addr = "no-match"
		}
		switch {
		case addr == "no-match":
		case r.other:
			res, why = "unknown", "conditions"
		case !r.hasAddr:
			// No conditions at all: matches nothing the core would load.
		case addr == "unknown":
			if res != "unknown" {
				res, why = "unknown", "addresses"
			}
		default:
			return "match", ""
		}
	}
	return res, why
}

func (r *matchRule) matchDomain(host string) bool {
	if r.domain[host] {
		return true
	}
	for h := host; h != ""; {
		if r.suffix[h] {
			return true
		}
		i := strings.IndexByte(h, '.')
		if i < 0 {
			break
		}
		h = h[i+1:]
	}
	for _, d := range r.dotted {
		if strings.HasSuffix(host, d) {
			return true
		}
	}
	for _, k := range r.keyword {
		if strings.Contains(host, k) {
			return true
		}
	}
	for _, re := range r.regex {
		if re.MatchString(host) {
			return true
		}
	}
	return false
}

func (r *matchRule) matchIP(ips []netip.Addr) bool {
	for _, ip := range ips {
		ip = ip.Unmap()
		for _, p := range r.ip {
			if p.Contains(ip) {
				return true
			}
		}
	}
	return false
}

// readSource reads a sing-box source rule set (.json). Only domain and
// ip_cidr conditions are kept; any other one marks its rule Other.
func readSource(data []byte) ([]Rule, error) {
	var doc struct {
		Rules []map[string]json.RawMessage `json:"rules"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("not a sing-box rule set: %w", err)
	}
	var set []Rule
	for _, raw := range doc.Rules {
		var r Rule
		for k, v := range raw {
			var err error
			switch k {
			case "domain":
				r.Domain, err = listable(v)
			case "domain_suffix":
				r.DomainSuffix, err = listable(v)
			case "domain_keyword":
				r.DomainKeyword, err = listable(v)
			case "domain_regex":
				r.DomainRegex, err = listable(v)
			case "ip_cidr":
				r.IPCIDR, err = listable(v)
			case "type":
				var t string
				_ = json.Unmarshal(v, &t)
				r.Other = r.Other || (t != "" && t != "default")
			case "invert":
				var inv bool
				_ = json.Unmarshal(v, &inv)
				r.Other = r.Other || inv
			default:
				r.Other = true
			}
			if err != nil {
				return nil, fmt.Errorf("rule set %s: %w", k, err)
			}
		}
		set = append(set, r)
	}
	return set, nil
}

// listable reads a string or a list of strings, as sing-box accepts.
func listable(v json.RawMessage) ([]string, error) {
	var one string
	if json.Unmarshal(v, &one) == nil {
		return []string{one}, nil
	}
	var many []string
	err := json.Unmarshal(v, &many)
	return many, err
}
