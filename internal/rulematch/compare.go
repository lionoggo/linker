package rulematch

import (
	"net/netip"
	"strings"
	"unicode"
)

// Diff says how much of an old copy of a rule list a new copy still holds.
type Diff struct {
	// Old counts the entries of the old copy, Kept those of them the new
	// copy still covers.
	Old, Kept int
	// New counts the entries of the new copy.
	New int
	// LostIP counts the IP ranges of the old copy the new one does not cover.
	LostIP int
	// Other: the new copy has rules with a condition that is not compared
	// (process, port, logical, ...).
	Other bool
}

// Compare compares two copies of a rule list by what their domain and IP
// conditions match, not by how they are written: an entry is kept when the
// new copy has it, a suffix at or above it, or an IP range around it.
// Keywords and regular expressions are compared as written. Entries that
// match no host (web page code, wildcards read as plain names) count on
// neither side, nor do rules with other conditions.
//
// Adjacent IP ranges may be merged in one copy and not in the other: give
// both in the binary form, which merges them.
func Compare(old, new []Rule) Diff {
	var d Diff
	type set map[string]struct{}
	domain, suffix, dotted, text := set{}, set{}, set{}, set{}
	ips := map[netip.Prefix]struct{}{}
	each(new, func(kind entryKind, v string, p netip.Prefix) {
		d.New++
		switch kind {
		case entryDomain:
			domain[v] = struct{}{}
		case entrySuffix:
			suffix[v] = struct{}{}
		case entryDotted:
			dotted[v] = struct{}{}
		case entryIP:
			ips[p] = struct{}{}
		default:
			text[string(kind)+v] = struct{}{}
		}
	})
	for _, r := range new {
		d.Other = d.Other || r.Other
	}
	has := func(s set, k string) bool { _, ok := s[k]; return ok }
	// under: every host at or below h is in the new copy.
	under := func(h string) bool {
		if has(suffix, h) || has(domain, h) && has(dotted, h) {
			return true
		}
		for i := strings.IndexByte(h, '.'); i >= 0; i = strings.IndexByte(h, '.') {
			h = h[i+1:]
			if has(suffix, h) || has(dotted, h) {
				return true
			}
		}
		return false
	}
	around := func(p netip.Prefix) bool {
		for bits := p.Bits(); bits >= 0; bits-- {
			wider, err := p.Addr().Prefix(bits)
			if err != nil {
				return false
			}
			if _, ok := ips[wider]; ok {
				return true
			}
		}
		return false
	}
	each(old, func(kind entryKind, v string, p netip.Prefix) {
		d.Old++
		var kept bool
		switch kind {
		case entryDomain:
			kept = has(domain, v) || under(v)
		case entrySuffix:
			kept = under(v)
		case entryDotted:
			kept = has(dotted, v) || under(v)
		case entryIP:
			if kept = around(p); !kept {
				d.LostIP++
			}
		default:
			kept = has(text, string(kind)+v)
		}
		if kept {
			d.Kept++
		}
	})
	return d
}

type entryKind string

const (
	entryDomain  entryKind = "domain"
	entrySuffix  entryKind = "suffix"  // a domain and its subdomains
	entryDotted  entryKind = "dotted"  // its subdomains only (".example.com"), without the dot
	entryKeyword entryKind = "keyword" // text, compared as written
	entryRegex   entryKind = "regex"
	entryIP      entryKind = "ip"
)

// each calls f for every entry of rules that is compared.
func each(rules []Rule, f func(kind entryKind, v string, p netip.Prefix)) {
	var none netip.Prefix
	for _, r := range rules {
		if r.Other {
			continue
		}
		for _, v := range r.Domain {
			if hostLike(v) {
				f(entryDomain, strings.ToLower(v), none)
			}
		}
		for _, v := range r.DomainSuffix {
			kind := entrySuffix
			if strings.HasPrefix(v, ".") {
				kind, v = entryDotted, v[1:]
			}
			if hostLike(v) {
				f(kind, strings.ToLower(v), none)
			}
		}
		for _, v := range r.DomainKeyword {
			f(entryKeyword, strings.ToLower(v), none)
		}
		for _, v := range r.DomainRegex {
			f(entryRegex, v, none)
		}
		for _, v := range r.IPCIDR {
			if p, err := netip.ParsePrefix(v); err == nil {
				f(entryIP, "", p.Masked())
			} else if a, err := netip.ParseAddr(v); err == nil {
				f(entryIP, "", netip.PrefixFrom(a, a.BitLen()))
			}
		}
	}
}

// hostLike: v can be a host name or the end of one.
func hostLike(v string) bool {
	return v != "" && !strings.ContainsFunc(v, func(r rune) bool {
		return r != '.' && r != '-' && r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}
