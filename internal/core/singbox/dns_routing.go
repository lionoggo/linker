package singbox

import (
	"context"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/srs"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/common/json"
	"github.com/sagernet/sing/service/filemanager"

	"github.com/chenhg5/linker/internal/core"
)

func routeAction(rule option.Rule) option.RuleAction {
	if rule.Type == C.RuleTypeLogical {
		return rule.LogicalOptions.RuleAction
	}
	return rule.DefaultOptions.RuleAction
}

// namedResolves is the compiler's group of route.resolve rules, at
// [start, end). Only rules that end a connection's matching may come before
// it (LAN source limits, the tailnet guard, the IPv6 refusal); start == end
// when there is none. Do not change native routing for configs without it.
func namedResolves(rules []option.Rule) (start, end int) {
	for start < len(rules) {
		if a := routeAction(rules[start]).Action; a != C.RuleActionTypeReject && a != C.RuleActionTypeRoute {
			break
		}
		start++
	}
	end = start
	for end < len(rules) {
		if !isNamedResolve(rules[end]) {
			break
		}
		end++
	}
	return start, end
}

func isNamedResolve(rule option.Rule) bool {
	a := routeAction(rule)
	return a.Action == C.RuleActionTypeResolve && strings.HasPrefix(a.ResolveOptions.Server, core.TagDNSResolver)
}

func routeRuleSets(raw option.Rule, visit func(string)) {
	if raw.Type == C.RuleTypeLogical {
		for _, sub := range raw.LogicalOptions.Rules {
			routeRuleSets(sub, visit)
		}
		return
	}
	for _, tag := range raw.DefaultOptions.RuleSet {
		visit(tag)
	}
}

// A DNS packet and a connection have different ports, source metadata,
// networks and query types. Require domain-only predicates for a shared
// policy and keep the checked set for this revision instead of letting a
// file watcher replace it with a set with different semantics.
func prepareNamedDNSRuleSets(ctx context.Context, opts *option.Options) error {
	if opts.Route == nil {
		return nil
	}
	rules := opts.Route.Rules
	sets := map[string]bool{}
	start, end := namedResolves(rules)
	for _, r := range rules[start:end] {
		routeRuleSets(r, func(tag string) { sets[tag] = true })
	}
	for i, rs := range opts.Route.RuleSet {
		if !slices.ContainsFunc(rs.Tag, func(tag string) bool { return sets[tag] }) {
			continue
		}
		plain := rs.InlineOptions
		switch rs.Type {
		case C.RuleSetTypeInline:
		case C.RuleSetTypeLocal:
			if len(rs.Tag) != 1 {
				return fmt.Errorf("DNS policy rule set must have a single tag")
			}
			var err error
			plain, err = readNamedDNSRuleSet(ctx, rs)
			if err != nil {
				return fmt.Errorf("cannot read the local DNS policy rule set %q", rs.Tag[0])
			}
		default:
			return fmt.Errorf("download DNS policy rule set %q before using a named resolver", rs.Tag)
		}
		if len(plain.Rules) == 0 || slices.ContainsFunc(plain.Rules, func(r option.HeadlessRule) bool { return !domainOnlyDNSRule(r) }) {
			return fmt.Errorf("DNS policy rule set %q must contain only domain matches before or in a named DNS policy", rs.Tag)
		}
		opts.Route.RuleSet[i] = option.RuleSet{Type: C.RuleSetTypeInline, Tag: rs.Tag, InlineOptions: plain}
	}
	return nil
}

func readNamedDNSRuleSet(ctx context.Context, rs option.RuleSet) (option.PlainRuleSet, error) {
	f, err := filemanager.Open(ctx, rs.LocalOptions.Path)
	if err != nil {
		return option.PlainRuleSet{}, err
	}
	defer f.Close()
	const limit = 32 << 20
	// Refuse an oversized file up front rather than decode a truncated one;
	// the binary format is then decoded as a stream, not read into memory.
	if info, err := f.Stat(); err == nil && info.Size() > limit {
		return option.PlainRuleSet{}, fmt.Errorf("DNS policy rule set is too large")
	}
	var compat option.PlainRuleSetCompat
	if rs.Format == C.RuleSetFormatBinary {
		compat, err = srs.Read(io.LimitReader(f, limit), false)
	} else {
		var b []byte
		b, err = io.ReadAll(io.LimitReader(f, limit+1))
		if err == nil {
			if len(b) > limit {
				return option.PlainRuleSet{}, fmt.Errorf("DNS policy rule set is too large")
			}
			compat, err = json.UnmarshalExtended[option.PlainRuleSetCompat](b)
		}
	}
	if err != nil {
		return option.PlainRuleSet{}, err
	}
	return compat.Upgrade()
}

func domainOnlyDNSRule(r option.HeadlessRule) bool {
	switch r.Type {
	case C.RuleTypeLogical:
		return len(r.LogicalOptions.Rules) > 0 && !slices.ContainsFunc(r.LogicalOptions.Rules, func(r option.HeadlessRule) bool { return !domainOnlyDNSRule(r) })
	case C.RuleTypeDefault, "":
		m := r.DefaultOptions
		m.Domain, m.DomainSuffix, m.DomainKeyword, m.DomainRegex = nil, nil, nil, nil
		m.DomainMatcher, m.AdGuardDomain, m.AdGuardDomainMatcher, m.Invert = nil, nil, nil, false
		return r.DefaultOptions.IsValid() && reflect.DeepEqual(m, option.DefaultHeadlessRule{})
	default:
		return false
	}
}

type preserveDNSAuthority struct{ adapter.Rule }

func (r preserveDNSAuthority) Match(m *adapter.InboundContext) bool {
	// At this point only the named resolve rules could have populated
	// addresses. Keep the sniffed protocol, not a different SNI or HTTP name.
	if m.Destination.IsDomain() && len(m.DestinationAddresses) != 0 {
		m.Domain = m.Destination.Fqdn
	}
	return r.Rule.Match(m)
}

type hideBoundAddresses struct {
	adapter.Rule
	hosts adapter.Rule
}

func (r hideBoundAddresses) Match(m *adapter.InboundContext) bool {
	if !m.Destination.IsDomain() || len(m.DestinationAddresses) == 0 {
		return r.Rule.Match(m)
	}
	if r.hosts != nil {
		check := *m
		check.ResetRuleCache()
		if r.hosts.Match(&check) {
			return r.Rule.Match(m) // static hosts addresses were already visible
		}
	}
	saved := m.DestinationAddresses
	m.DestinationAddresses = nil
	ok := r.Rule.Match(m)
	m.DestinationAddresses = saved // keep the validated addresses for dialing
	return ok
}

// prepareNamedDNSRouting decorates the pinned core's existing rules before
// it starts. The actions (sniff, resolve, route) still run natively.
func prepareNamedDNSRouting(router adapter.Router, opts option.Options) error {
	if opts.Route == nil {
		return nil
	}
	raw := opts.Route.Rules
	start, end := namedResolves(raw)
	// With named resolvers the compiler's order is a contract. Refuse to
	// start rather than run without the DNS authority guards.
	if slices.ContainsFunc(raw[end:], isNamedResolve) {
		return fmt.Errorf("named DNS routing: the resolve rules must stand together, before the sniff rule")
	}
	if start == end {
		return nil // no named resolver: native routing is unchanged
	}
	if end+1 >= len(raw) || routeAction(raw[end]).Action != C.RuleActionTypeSniff ||
		routeAction(raw[end+1]).Action != C.RuleActionTypeHijackDNS {
		return fmt.Errorf("named DNS routing: the sniff and hijack-dns rules must follow the resolve rules")
	}
	rules := router.Rules()
	rules[end+1] = preserveDNSAuthority{rules[end+1]}
	var hosts adapter.Rule
	for i := end + 2; i < len(raw); i++ {
		r := raw[i]
		action := routeAction(r).Action
		if r.Type != C.RuleTypeLogical && action == C.RuleActionTypeResolve {
			m := r.DefaultOptions
			if len(m.Domain)+len(m.DomainSuffix) > 0 {
				hosts = rules[i]
			}
			if m.Invert && slices.Equal(m.IPCIDR, []string{"0.0.0.0/0", "::/0"}) {
				break // a business IP rule requested resolution on this path
			}
		}
		if action != C.RuleActionTypeRoute && action != C.RuleActionTypeReject {
			continue
		}
		usesSet := false
		routeRuleSets(r, func(tag string) { usesSet = usesSet || strings.HasPrefix(tag, "set-") })
		if usesSet {
			rules[i] = hideBoundAddresses{Rule: rules[i], hosts: hosts}
		}
	}
	return nil
}
