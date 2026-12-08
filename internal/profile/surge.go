package profile

import (
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/chenhg5/linker/internal/node"
	"github.com/chenhg5/linker/internal/surgeconf"
)

// FromSurge converts a Surge profile without reading files or fetching URLs.
func FromSurge(body []byte) (*Profile, []ImportWarning, error) {
	p, warns, err := SurgeForImport(body)
	if err != nil {
		return nil, nil, err
	}
	p.Mode = ModeRule
	if p.TestURL == "" {
		p.TestURL = DefaultTestURL
	}
	return p, warns, nil
}

// SurgeForImport is FromSurge for a whole-config import: mode and test URL
// are left empty unless the config sets them, for ImportLocal.
func SurgeForImport(body []byte) (*Profile, []ImportWarning, error) {
	entries, err := surgeconf.Parse(string(body))
	if err != nil {
		return nil, nil, err
	}
	if !surgeconf.LooksLike(string(body)) {
		return nil, nil, fmt.Errorf("not a Surge configuration")
	}
	p := Default()
	p.Proxies = nil
	p.Groups = nil
	p.Rules = nil
	p.DNS = DNS{}
	p.Mode = ""    // Surge configs do not set one
	p.TestURL = "" // only what the config sets: see ImportLocal
	p.Via = map[string]string{}
	var warns []ImportWarning
	warn := func(e surgeconf.Entry, reason string) {
		warns = append(warns, ImportWarning{Item: fmt.Sprintf("[%s] line %d", e.Section, e.Line), Reason: reason})
	}
	followDNS := false
	for _, e := range entries {
		if e.Section == "general" && strings.EqualFold(e.Key, "encrypted-dns-follow-outbound-mode") {
			v := surgeconf.Value(e.Value)
			followDNS = !strings.EqualFold(v, "false") && v != "0"
		}
	}
	known := map[string]bool{PolicyDirect: true, PolicyReject: true}
	groupEntries := []surgeconf.Entry{}
	for _, e := range entries {
		switch e.Section {
		case "proxy":
			n, via, notes, err := node.FromSurge(e.Key, e.Value)
			if err != nil {
				warn(e, err.Error())
				continue
			}
			if known[n.Name] {
				warn(e, "duplicate proxy name")
				continue
			}
			known[n.Name] = true
			p.Proxies = append(p.Proxies, ProxyEntry{Node: *n})
			if via != "" {
				p.Via[n.Name] = via
			}
			for _, note := range notes {
				warn(e, note)
			}
		case "proxy group":
			groupEntries = append(groupEntries, e)
		}
	}
	for _, e := range groupEntries {
		f, err := surgeconf.Fields(e.Value)
		if err != nil {
			warn(e, err.Error())
			continue
		}
		if len(f) == 0 {
			continue
		}
		g := Group{Name: e.Key, Type: strings.ToLower(f[0])}
		switch g.Type {
		case GroupSelect, GroupURLTest, GroupFallback, GroupLoadBalance, GroupSmart:
		default:
			warn(e, "unsupported group type")
			continue
		}
		if known[g.Name] {
			warn(e, "duplicate policy name")
			continue
		}
		known[g.Name] = true
		updateInterval := "24h"
		valid := true
		for _, part := range f[1:] {
			k, v, option := strings.Cut(part, "=")
			if !option {
				g.Proxies = append(g.Proxies, normalizePolicy(surgeconf.Value(part)))
				continue
			}
			k = strings.ToLower(strings.TrimSpace(k))
			v = surgeconf.Value(v)
			switch k {
			case "policy-path":
				if !surgeHTTP(v) {
					warn(e, "policy-path requires an HTTP(S) URL; local files are not imported")
					continue
				}
				name := fmt.Sprintf("Surge subscription %d", len(p.Subscriptions)+1)
				p.Subscriptions = append(p.Subscriptions, Subscription{Name: name, URL: v, Interval: "24h"})
				g.Use = append(g.Use, name)
			case "url":
				g.URL = v
			case "interval":
				if n, err := strconv.Atoi(v); err == nil && n > 0 {
					g.Interval = (time.Duration(n) * time.Second).String()
				} else {
					warn(e, "invalid interval")
					valid = false
				}
			case "timeout":
				// Surge: seconds per health check; Linker: milliseconds.
				if n, err := strconv.ParseFloat(v, 64); err == nil && n > 0 {
					if g.Type == GroupFallback || g.Type == GroupSmart {
						g.Timeout = int(n * 1000)
					}
				} else {
					warn(e, "invalid timeout")
				}
			case "tolerance":
				n, err := strconv.Atoi(v)
				if err != nil || n < 0 {
					warn(e, "invalid tolerance")
					valid = false
				} else {
					g.Tolerance = n
				}
			case "policy-regex-filter":
				if _, err := regexp.Compile(v); err != nil {
					warn(e, "invalid policy-regex-filter")
					valid = false
				} else {
					g.Filter = v
				}
			case "include-all-proxies":
				if v == "true" || v == "1" {
					g.IncludeAll = true
				} else if v != "false" && v != "0" {
					warn(e, "invalid include-all-proxies")
					valid = false
				}
			case "update-interval":
				if n, err := strconv.Atoi(v); err == nil && n > 0 {
					updateInterval = (time.Duration(n) * time.Second).String()
				} else {
					warn(e, "invalid update-interval")
				}

			default:
				warn(e, "group parameter "+k+" is not imported")
			}
		}
		for i := range p.Subscriptions {
			if containsName(g.Use, p.Subscriptions[i].Name) {
				p.Subscriptions[i].Interval = updateInterval
			}
		}
		if valid {
			p.Groups = append(p.Groups, g)
		} else {
			delete(known, g.Name)
		}
	}
	for changed := true; changed; {
		changed = false
		for name, via := range p.Via {
			if !known[via] {
				delete(p.Via, name)
				delete(known, name)
				changed = true
				for i, n := range p.Proxies {
					if n.Name == name {
						p.Proxies = append(p.Proxies[:i], p.Proxies[i+1:]...)
						break
					}
				}
				warns = append(warns, ImportWarning{Item: "proxy " + name, Reason: "underlying policy was not imported; proxy skipped"})
			}
		}
	}
	// Resolve group references only after every supported policy is known.
	for i := range p.Groups {
		g := &p.Groups[i]
		var kept []string
		for _, m := range g.Proxies {
			if known[m] {
				kept = append(kept, m)
			} else {
				warns = append(warns, ImportWarning{Item: "group " + g.Name, Reason: "member not imported"})
			}
		}
		g.Proxies = kept
		if len(g.Proxies) == 0 && len(g.Use) == 0 && !g.IncludeAll {
			g.Proxies = []string{PolicyReject}
			warns = append(warns, ImportWarning{Item: "group " + g.Name, Reason: "empty group rejects traffic until configured"})
		}
	}

	sets := map[string]string{}
	listRef := regexp.MustCompile(`(?i)(RULE-SET|DOMAIN-SET),([^,()]+)`)
	convertRule := func(line string) string {
		return listRef.ReplaceAllStringFunc(line, func(s string) string {
			typ, resource, _ := strings.Cut(s, ",")
			resource = surgeconf.Value(resource)
			if !surgeHTTP(resource) {
				return s
			}
			name := sets[resource]
			if name == "" {
				name = fmt.Sprintf("Surge list %d", len(sets)+1)
				sets[resource] = name
				p.RuleSets = append(p.RuleSets, RuleSet{Name: name, URL: resource, Format: RuleSetList})
			}
			_ = typ
			return "RULE-SET," + name
		})
	}
	seenFinal := false
	for _, e := range entries {
		switch e.Section {
		case "proxy", "proxy group":
			continue
		case "rule":
			if seenFinal {
				warn(e, "rule after FINAL skipped")
				continue
			}
			line := convertRule(e.Value)
			r, err := ParseRule(line)
			if err != nil {
				if strings.HasPrefix(strings.ToUpper(line), "USER-AGENT,") {
					warn(e, "USER-AGENT requires MITM, which Linker does not support; use PROCESS-NAME, DOMAIN or IN-USER")
				} else {
					warn(e, "unsupported or invalid rule (including its options)")
				}
				continue
			}
			if !known[r.Policy] {
				warn(e, "rule policy was not imported")
				continue
			}
			bad := false
			r.Walk(func(c Rule) {
				if c.Type == RuleRuleSet && !strings.HasPrefix(c.Value, "Surge list ") {
					bad = true
				}
			})
			if bad {
				warn(e, "rule list requires an HTTP(S) URL")
				continue
			}
			if r.Type == RuleMatch {
				line = "MATCH," + r.Policy
				seenFinal = true
			}
			p.Rules = append(p.Rules, line)
		case "general":
			if strings.EqualFold(e.Key, "dns-server") {
				f, err := surgeconf.Fields(e.Value)
				if err != nil {
					warn(e, "invalid dns-server list")
					continue
				}
				for _, v := range f {
					v = surgeconf.Value(v)
					if !importableDNSAddress(v) {
						warn(e, "unsupported DNS server")
						continue
					}
					p.DNS.Direct = append(p.DNS.Direct, v)
				}
			} else if strings.EqualFold(e.Key, "encrypted-dns-server") {
				warn(e, "global encrypted DNS servers are not imported; configure the intended DNS settings explicitly")
			} else if strings.EqualFold(e.Key, "encrypted-dns-follow-outbound-mode") {
				if followDNS {
					warn(e, "encrypted DNS following the outbound mode is not imported; use a named resolver with an explicit via")
				}
			} else if strings.EqualFold(e.Key, "proxy-test-url") {
				v := surgeconf.Value(strings.TrimSpace(e.Value))
				if u, err := url.Parse(v); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
					warn(e, "proxy-test-url is not an http(s) URL")
					continue
				}
				p.TestURL = v
			} else {
				warn(e, "General setting "+e.Key+" is not imported")
			}
		case "host":
			f, err := surgeconf.Fields(e.Value)
			if err != nil {
				warn(e, "invalid Host value")
				continue
			}
			if len(f) > 0 && strings.HasPrefix(strings.ToLower(f[0]), "server:") {
				if len(f) != 1 {
					warn(e, "per-domain DNS server lists are not imported")
					continue
				}
				server := normSurgeDNSServer(strings.TrimSpace(f[0][len("server:"):]))
				if !importableDNSAddress(server) {
					warn(e, "unsupported per-domain DNS server")
					continue
				}
				scheme := dnsURLScheme(server)
				if followDNS && (scheme == "https" || scheme == "h3" || scheme == "tls" || scheme == "quic") {
					warn(e, "per-domain DNS would follow the outbound mode; entry not imported as DIRECT")
					continue
				}
				if !validDomain(NormalizeDNSMatch(e.Key)) {
					warn(e, "only a domain suffix is supported for this per-domain DNS server")
					continue
				}
				p.DNS.Policy = append(p.DNS.Policy, DNSPolicy{Match: NormalizeDNSMatch(e.Key), Server: server})
				continue
			}
			vals := HostValue{}
			for _, v := range f {
				vals = append(vals, surgeconf.Value(v))
			}
			if _, errs := hostEntries(map[string]HostValue{normalizeHostName(e.Key): vals}); len(errs) > 0 {
				warn(e, "unsupported Host mapping")
				continue
			}
			if p.DNS.Hosts == nil {
				p.DNS.Hosts = map[string]HostValue{}
			}
			p.DNS.Hosts[normalizeHostName(e.Key)] = vals
		default:
			warn(e, "section is not supported; entry skipped")
		}
	}
	final := false
	for _, line := range p.Rules {
		r, _ := ParseRule(line)
		if r.Type == RuleMatch {
			final = true
		}
	}
	if !final {
		policy := PolicyDirect
		if len(p.Groups) > 0 {
			policy = p.Groups[0].Name
		} else if len(p.Proxies) > 0 {
			policy = p.Proxies[0].Name
		}
		p.Rules = append(p.Rules, "MATCH,"+policy)
		warns = append(warns, ImportWarning{Item: "[rule]", Reason: "missing FINAL; added a default MATCH policy"})
	}
	if len(p.Proxies) == 0 && len(p.Groups) == 0 {
		return nil, warns, fmt.Errorf("Surge configuration has no supported proxies or groups")
	}
	return p, warns, nil
}

func normSurgeDNSServer(s string) string {
	switch {
	case strings.EqualFold(s, "syslib"):
		return "system"
	case dnsURLScheme(s) == "doh3":
		return "h3://" + s[len("doh3://"):]
	default:
		return s
	}
}
func surgeHTTP(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}
func containsName(list []string, name string) bool {
	for _, v := range list {
		if v == name {
			return true
		}
	}
	return false
}
