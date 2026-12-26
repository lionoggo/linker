package profile

import (
	"fmt"
	"net"
	"net/netip"

	"regexp"
	"strconv"
	"strings"
)

// Rule types (Surge/Clash names).
const (
	RuleDomain        = "DOMAIN"
	RuleDomainSuffix  = "DOMAIN-SUFFIX"
	RuleDomainKeyword = "DOMAIN-KEYWORD"
	RuleDomainRegex   = "DOMAIN-REGEX"
	RuleIPCIDR        = "IP-CIDR"
	RuleSrcIPCIDR     = "SRC-IP-CIDR"
	RuleSrcMAC        = "SRC-MAC"
	RuleGeoIP         = "GEOIP"
	RuleGeoSite       = "GEOSITE"
	RuleProcessName   = "PROCESS-NAME"
	RuleProcessPath   = "PROCESS-PATH"
	RuleDstPort       = "DST-PORT"
	RuleSrcPort       = "SRC-PORT"
	RuleProtocol      = "PROTOCOL"
	RuleIPASN         = "IP-ASN"
	RuleSubnet        = "SUBNET"
	RuleNetwork       = "NETWORK"
	RuleRuleSet       = "RULE-SET"
	RuleInboundUser   = "IN-USER" // proxy username of the local inbound (per-browser routing)
	RuleInboundName   = "IN-NAME" // the listener a connection came in on
	RuleInboundPort   = "IN-PORT" // the local port a connection came in on
	RuleInboundType   = "IN-TYPE" // the kind of local port: mixed, socks, http or tun
	// RuleSubRule is SUB-RULE,(CONDITION),TABLE: when the condition
	// matches, the rules of sub_rules TABLE decide; when none of them
	// matches, the next main rule does.
	RuleSubRule = "SUB-RULE"
	RuleMatch   = "MATCH"
)

// RuleTypes lists supported rule types, in documentation order.
var RuleTypes = []string{
	RuleDomain, RuleDomainSuffix, RuleDomainKeyword, RuleDomainRegex,
	RuleIPCIDR, RuleSrcIPCIDR, RuleSrcMAC, RuleGeoIP, RuleGeoSite,
	RuleProcessName, RuleProcessPath, RuleDstPort, RuleSrcPort, RuleProtocol, RuleIPASN, RuleSubnet, RuleNetwork,
	RuleRuleSet, RuleInboundUser, RuleInboundName, RuleInboundPort, RuleInboundType,
	RuleAnd, RuleOr, RuleNot, RuleSubRule, RuleMatch,
}

// RuleTypeInfo describes a rule type for editors: what its value is, an
// example, and which options it takes.
type RuleTypeInfo struct {
	Type string `json:"type"`
	// Kind is what the value is: domain, keyword, regex, cidr, country,
	// category, process, path, port, protocol, asn, subnet, network, ruleset,
	// user, listener, intype, subrule, logical, final or text (a type without a more specific
	// description).
	Kind    string `json:"kind"`
	Example string `json:"example,omitempty"`
	// NoResolve is true for IP types, where no-resolve skips DNS lookups.
	NoResolve bool `json:"no_resolve,omitempty"`
	// Logical types (AND, OR, NOT) take conditions instead of a value;
	// MaxConditions is 1 for NOT and 0 (no limit) otherwise.
	Logical       bool `json:"logical,omitempty"`
	MaxConditions int  `json:"max_conditions,omitempty"`
}

var ruleTypeInfo = map[string]RuleTypeInfo{
	RuleDomain:        {Kind: "domain", Example: "www.example.com"},
	RuleDomainSuffix:  {Kind: "domain", Example: "example.com"},
	RuleDomainKeyword: {Kind: "keyword", Example: "google"},
	RuleDomainRegex:   {Kind: "regex", Example: `^api\d*\.example\.com$`},
	RuleIPCIDR:        {Kind: "cidr", Example: "10.0.0.0/8", NoResolve: true},
	RuleSrcIPCIDR:     {Kind: "cidr", Example: "192.168.1.20/32"},
	RuleSrcMAC:        {Kind: "mac", Example: "02:00:00:00:00:01"},
	RuleGeoIP:         {Kind: "country", Example: "cn", NoResolve: true},
	RuleGeoSite:       {Kind: "category", Example: "google"},
	RuleProcessName:   {Kind: "process", Example: "Telegram"},
	RuleProcessPath:   {Kind: "path", Example: "/Applications/Telegram.app/Contents/MacOS/Telegram"},
	RuleDstPort:       {Kind: "port", Example: "443"},
	RuleSrcPort:       {Kind: "port", Example: "50000-51000"},
	RuleProtocol:      {Kind: "protocol", Example: "QUIC"},
	RuleIPASN:         {Kind: "asn", Example: "13335", NoResolve: true},
	RuleSubnet:        {Kind: "subnet", Example: "ROUTER:192.168.1.1"},
	RuleNetwork:       {Kind: "network", Example: "udp"},
	RuleRuleSet:       {Kind: "ruleset"},
	RuleInboundUser:   {Kind: "user", Example: "work"},
	RuleInboundName:   {Kind: "listener", Example: "work"},
	RuleInboundPort:   {Kind: "port", Example: "7920"},
	RuleInboundType:   {Kind: "intype", Example: "socks"},
	RuleSubRule:       {Kind: "subrule", MaxConditions: 1},
	RuleAnd:           {Kind: "logical", Logical: true},
	RuleOr:            {Kind: "logical", Logical: true},
	RuleNot:           {Kind: "logical", Logical: true, MaxConditions: 1},
	RuleMatch:         {Kind: "final"},
}

// RuleTypeDetails describes every supported rule type, in RuleTypes order.
// A type without a description is listed with kind "text".
func RuleTypeDetails() []RuleTypeInfo {
	out := make([]RuleTypeInfo, 0, len(RuleTypes))
	for _, t := range RuleTypes {
		info, ok := ruleTypeInfo[t]
		if !ok {
			info = RuleTypeInfo{Kind: "text"}
		}
		info.Type = t
		out = append(out, info)
	}
	return out
}

var ruleAliases = map[string]string{
	"IP-CIDR6":  RuleIPCIDR,
	"FINAL":     RuleMatch,
	"DEST-PORT": RuleDstPort,
	"PROCESS":   RuleProcessName,
}

// Rule is one parsed rule line.
type Rule struct {
	Type   string `json:"type"`
	Value  string `json:"value,omitempty"`
	Policy string `json:"policy"`
	// NoResolve skips DNS resolution for IP rules on domain requests.
	NoResolve bool   `json:"no_resolve,omitempty"`
	Line      string `json:"line"`
	// Conditions are an AND, OR or NOT rule's parts (rules without policy),
	// or a SUB-RULE's one condition.
	Conditions []Rule `json:"conditions,omitempty"`
	// Sub is the sub_rules table a SUB-RULE rule enters (its Policy is
	// empty).
	Sub string `json:"sub,omitempty"`
}

// ParseRule parses TYPE,VALUE,POLICY[,no-resolve] (MATCH,POLICY for the final rule).
func ParseRule(line string) (Rule, error) {
	parts := strings.Split(line, ",")
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	typ := strings.ToUpper(parts[0])
	if a, ok := ruleAliases[typ]; ok {
		typ = a
	}
	if isLogical(typ) {
		return parseLogical(typ, line)
	}
	if typ == RuleSubRule {
		return parseSubRule(line)
	}
	r := Rule{Type: typ, Line: strings.TrimSpace(line)}
	if typ == "USER-AGENT" {
		return r, fmt.Errorf("USER-AGENT is unsupported: HTTPS User-Agent matching requires MITM, which Linker does not provide; use PROCESS-NAME, DOMAIN or IN-USER instead")
	}
	if typ == RuleMatch {
		if len(parts) != 2 || parts[1] == "" {
			return r, fmt.Errorf("want MATCH,POLICY")
		}
		r.Policy = normalizePolicy(parts[1])
		return r, nil
	}
	if len(parts) < 3 || parts[1] == "" || parts[2] == "" {
		return r, fmt.Errorf("want TYPE,VALUE,POLICY")
	}
	r.Value, r.Policy = parts[1], normalizePolicy(parts[2])
	for _, opt := range parts[3:] {
		switch strings.ToLower(opt) {
		case "no-resolve":
			r.NoResolve = true
		case "":
		default:
			return r, fmt.Errorf("unknown option %q", opt)
		}
	}
	switch typ {
	case RuleDomain, RuleDomainSuffix, RuleDomainKeyword, RuleProcessName, RuleProcessPath, RuleRuleSet, RuleInboundUser, RuleInboundName:
	case RuleInboundPort:
		lo, _, err := parsePortRange(r.Value)
		if err != nil {
			return r, err
		}
		if lo == 0 {
			return r, fmt.Errorf("IN-PORT must be between 1 and 65535")
		}
	case RuleInboundType:
		r.Value = strings.ToLower(r.Value)
		switch r.Value {
		case ListenerMixed, ListenerSOCKS, ListenerHTTP, InTypeTUN:
		default:
			return r, fmt.Errorf("IN-TYPE must be mixed, socks, http or tun")
		}
	case RuleGeoIP, RuleGeoSite:
		r.Value = strings.ToLower(r.Value)
	case RuleDomainRegex:
		if _, err := regexp.Compile(r.Value); err != nil {
			return r, fmt.Errorf("bad regex: %w", err)
		}
	case RuleSrcMAC:
		mac, err := net.ParseMAC(r.Value)
		if err != nil || len(mac) != 6 || mac[0]&1 != 0 || mac.String() == "00:00:00:00:00:00" {
			return r, fmt.Errorf("SRC-MAC needs a unicast six-byte MAC address")
		}
		r.Value = mac.String()
	case RuleIPCIDR, RuleSrcIPCIDR:
		if _, err := netip.ParsePrefix(r.Value); err != nil {
			return r, fmt.Errorf("bad CIDR %q", r.Value)
		}
	case RuleDstPort, RuleSrcPort:
		lo, _, err := parsePortRange(r.Value)
		if err != nil {
			return r, err
		}
		if typ == RuleSrcPort && lo == 0 {
			return r, fmt.Errorf("SRC-PORT must be between 1 and 65535")
		}
	case RuleSubnet:
		if _, err := SubnetMatcher(r.Value); err != nil {
			return r, err
		}
	case RuleIPASN:
		n, err := strconv.ParseUint(strings.TrimPrefix(strings.ToUpper(r.Value), "AS"), 10, 32)
		if err != nil || n == 0 {
			return r, fmt.Errorf("IP-ASN must be an AS number from 1 to 4294967295")
		}
		r.Value = strconv.FormatUint(n, 10)
	case RuleProtocol:
		r.Value = strings.ToLower(r.Value)
		switch r.Value {
		case "http", "https", "tcp", "udp", "quic":
		default:
			return r, fmt.Errorf("PROTOCOL must be HTTP, HTTPS, TCP, UDP or QUIC")
		}
	case RuleNetwork:
		r.Value = strings.ToLower(r.Value)
		if r.Value != "tcp" && r.Value != "udp" {
			return r, fmt.Errorf("NETWORK must be tcp or udp")
		}
	default:
		return r, fmt.Errorf("unsupported rule type %q (supported: %s)", typ, strings.Join(RuleTypes, ", "))
	}
	return r, nil
}

func normalizePolicy(p string) string {
	switch strings.ToUpper(p) {
	case "DIRECT":
		return PolicyDirect
	case "REJECT", "REJECT-DROP", "REJECT-TINYGIF", "REJECT-NO-DROP":
		return PolicyReject
	}
	return p
}

// parsePortRange accepts "443" or "8000-9000".
func parsePortRange(s string) (int, int, error) {
	lo, hi, isRange := strings.Cut(s, "-")
	a, err := strconv.Atoi(lo)
	if err != nil || a < 0 || a > 65535 {
		return 0, 0, fmt.Errorf("bad port %q", s)
	}
	if !isRange {
		return a, a, nil
	}
	b, err := strconv.Atoi(hi)
	if err != nil || b < a || b > 65535 {
		return 0, 0, fmt.Errorf("bad port range %q", s)
	}
	return a, b, nil
}

// PortRange exposes parsePortRange for other packages.
func PortRange(s string) (int, int, error) { return parsePortRange(s) }
