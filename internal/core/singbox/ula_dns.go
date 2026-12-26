package singbox

import (
	"context"
	"net"
	"net/netip"

	"github.com/miekg/dns"
	"github.com/sagernet/sing-box/adapter"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/option"
	N "github.com/sagernet/sing/common/network"
)

// ulaFilterKey marks a core context whose compiled config allows
// non-public IPv6 while still refusing public IPv6 (ipv6: false with
// ipv6_allow_ula: true). The compiler cannot add a field sing-box does not
// know, so the core recognizes the exact shape the compiler emits: DNS
// strategy prefer_ipv4 plus the public IPv6 reject rule. An equivalent
// user rule only makes the core stricter, never looser.
type ulaFilterKey struct{}

func withULAQueryFilter(ctx context.Context, opts option.Options) context.Context {
	if !allowsPrivateIPv6Only(opts) {
		return ctx
	}
	return context.WithValue(ctx, ulaFilterKey{}, true)
}

func ulaFilterEnabled(ctx context.Context) bool {
	on, _ := ctx.Value(ulaFilterKey{}).(bool)
	return on
}

// allowsPrivateIPv6Only reports whether opts is the compiled shape for
// "allow private IPv6, refuse public IPv6".
func allowsPrivateIPv6Only(opts option.Options) bool {
	if opts.DNS == nil || opts.DNS.Strategy != option.DomainStrategy(C.DomainStrategyPreferIPv4) {
		return false
	}
	if opts.Route == nil {
		return false
	}
	for _, rule := range opts.Route.Rules {
		if isPublicIPv6Reject(rule) {
			return true
		}
	}
	return false
}

// isPublicIPv6Reject matches the compiler's rule (ipv6Reject), as
// ipv6OffRules does: ip_version=6 && ip_is_private=false -> reject, known by
// its first two conditions. More may follow: what it leaves alone (port 53,
// Linker's own process, the gateway's devices left alone).
func isPublicIPv6Reject(rule option.Rule) bool {
	if rule.Type != C.RuleTypeLogical || rule.LogicalOptions.Mode != C.LogicalTypeAnd ||
		rule.LogicalOptions.Action != C.RuleActionTypeReject || rule.LogicalOptions.Invert ||
		len(rule.LogicalOptions.Rules) < 2 {
		return false
	}
	first, second := rule.LogicalOptions.Rules[0], rule.LogicalOptions.Rules[1]
	if first.Type != C.RuleTypeDefault || second.Type != C.RuleTypeDefault {
		return false
	}
	a, b := first.DefaultOptions, second.DefaultOptions
	return a.IPVersion == 6 && !a.Invert && !a.IPIsPrivate &&
		b.IPIsPrivate && b.Invert && b.IPVersion == 0
}

// wrapULA adds the DNS response filter to a transport. Fake IP is left
// alone: its IPv4 answers need no filtering (with ipv6_allow_ula the
// compiler turns Fake IPv6 off), and sing-box type-asserts the fake IP
// transport.
//
// Each returned value implements exactly the optional interfaces the wrapped
// transport implements: embedding adapter.DNSTransport would hide them, so
// every combination has its own concrete wrapper.
func wrapULA(t adapter.DNSTransport) adapter.DNSTransport {
	if t == nil || t.Type() == C.DNSTypeFakeIP {
		return t
	}
	base := &ulaDNSTransport{DNSTransport: t}
	r, hasR := t.(adapter.Referrer)
	p, hasP := t.(adapter.DNSTransportWithPreferredDomain)
	e, hasE := t.(adapter.DNSTransportWithEnvironment)
	k, hasK := t.(adapter.IdleConnectionKeeper)
	rm := ulaReferrerMixin{referrer: r}
	pm := ulaPreferredMixin{preferred: p}
	em := ulaEnvironmentMixin{environment: e}
	km := ulaIdleMixin{idle: k}
	switch {
	case hasR && hasP && hasE && hasK:
		return &struct {
			*ulaDNSTransport
			ulaReferrerMixin
			ulaPreferredMixin
			ulaEnvironmentMixin
			ulaIdleMixin
		}{base, rm, pm, em, km}
	case hasR && hasP && hasE:
		return &struct {
			*ulaDNSTransport
			ulaReferrerMixin
			ulaPreferredMixin
			ulaEnvironmentMixin
		}{base, rm, pm, em}
	case hasR && hasP && hasK:
		return &struct {
			*ulaDNSTransport
			ulaReferrerMixin
			ulaPreferredMixin
			ulaIdleMixin
		}{base, rm, pm, km}
	case hasR && hasE && hasK:
		return &struct {
			*ulaDNSTransport
			ulaReferrerMixin
			ulaEnvironmentMixin
			ulaIdleMixin
		}{base, rm, em, km}
	case hasP && hasE && hasK:
		return &struct {
			*ulaDNSTransport
			ulaPreferredMixin
			ulaEnvironmentMixin
			ulaIdleMixin
		}{base, pm, em, km}
	case hasR && hasP:
		return &struct {
			*ulaDNSTransport
			ulaReferrerMixin
			ulaPreferredMixin
		}{base, rm, pm}
	case hasR && hasE:
		return &struct {
			*ulaDNSTransport
			ulaReferrerMixin
			ulaEnvironmentMixin
		}{base, rm, em}
	case hasR && hasK:
		return &struct {
			*ulaDNSTransport
			ulaReferrerMixin
			ulaIdleMixin
		}{base, rm, km}
	case hasP && hasE:
		return &struct {
			*ulaDNSTransport
			ulaPreferredMixin
			ulaEnvironmentMixin
		}{base, pm, em}
	case hasP && hasK:
		return &struct {
			*ulaDNSTransport
			ulaPreferredMixin
			ulaIdleMixin
		}{base, pm, km}
	case hasE && hasK:
		return &struct {
			*ulaDNSTransport
			ulaEnvironmentMixin
			ulaIdleMixin
		}{base, em, km}
	case hasR:
		return &struct {
			*ulaDNSTransport
			ulaReferrerMixin
		}{base, rm}
	case hasP:
		return &struct {
			*ulaDNSTransport
			ulaPreferredMixin
		}{base, pm}
	case hasE:
		return &struct {
			*ulaDNSTransport
			ulaEnvironmentMixin
		}{base, em}
	case hasK:
		return &struct {
			*ulaDNSTransport
			ulaIdleMixin
		}{base, km}
	default:
		return base
	}
}

type ulaDNSTransport struct{ adapter.DNSTransport }

func (t *ulaDNSTransport) unwrapDNS() adapter.DNSTransport { return t.DNSTransport }

func (t *ulaDNSTransport) Exchange(ctx context.Context, q *dns.Msg) (*dns.Msg, error) {
	resp, err := t.DNSTransport.Exchange(ctx, q)
	return filterPublicIPv6(resp), err
}

func (t *ulaDNSTransport) ExchangeAsync(ctx context.Context, q *dns.Msg, cb func(*dns.Msg, error)) {
	t.DNSTransport.ExchangeAsync(ctx, q, func(resp *dns.Msg, err error) {
		cb(filterPublicIPv6(resp), err)
	})
}

// The optional interfaces below are forwarded only when the wrapped
// transport implements them, so sing-box's reference manager and DNS cache
// keep the behavior they had without the wrapper.

type ulaReferrerMixin struct{ referrer adapter.Referrer }

func (m ulaReferrerMixin) References() ([]string, []string) { return m.referrer.References() }

type ulaPreferredMixin struct {
	preferred adapter.DNSTransportWithPreferredDomain
}

func (m ulaPreferredMixin) PreferredDomain(domain string) bool {
	return m.preferred.PreferredDomain(domain)
}

type ulaEnvironmentMixin struct {
	environment adapter.DNSTransportWithEnvironment
}

func (m ulaEnvironmentMixin) Environment() []string { return m.environment.Environment() }

type ulaIdleMixin struct{ idle adapter.IdleConnectionKeeper }

func (m ulaIdleMixin) SetKeepIdleConnections(keep bool) { m.idle.SetKeepIdleConnections(keep) }
func (m ulaIdleMixin) CloseIdleConnections()            { m.idle.CloseIdleConnections() }

// filterPublicIPv6 removes public IPv6 answers from a DNS response while
// keeping A, CNAME, non-public IPv6 (ULA, link-local, loopback) and normal
// DNS statuses. If every address was public the response stays NOERROR
// with an empty answer (NODATA), never SERVFAIL. A synthetic SOA gives the
// negative answer a TTL, so sing-box caches it instead of asking upstream
// again for every new connection. The response is copied so the transport's
// own message is not mutated.
func filterPublicIPv6(resp *dns.Msg) *dns.Msg {
	if resp == nil {
		return nil
	}
	out := resp.Copy()
	var removed bool
	var ttl uint32
	out.Answer, removed, ttl = filterPublicIPv6RRs(out.Answer)
	out.Ns, _, _ = filterPublicIPv6RRs(out.Ns)
	out.Extra, _, _ = filterPublicIPv6RRs(out.Extra)
	if removed && ttl > 0 {
		// What is left (a CNAME, a ULA) must not outlive what was removed:
		// sing-box caches the answer by the TTLs it can see.
		for _, rr := range out.Answer {
			if h := rr.Header(); h.Ttl > ttl {
				h.Ttl = ttl
			}
		}
	}
	if removed && len(out.Answer) == 0 && out.Rcode == dns.RcodeSuccess && !hasSOA(out.Ns) {
		out.Ns = append(out.Ns, negativeSOA(out.Question, ttl))
	}
	return out
}

// ulaNegativeTTL is the negative-cache lifetime when the removed AAAA
// records carried no positive TTL.
const ulaNegativeTTL = 60

func filterPublicIPv6RRs(rrs []dns.RR) (out []dns.RR, removed bool, ttl uint32) {
	out = rrs[:0]
	for _, rr := range rrs {
		switch r := rr.(type) {
		case *dns.AAAA:
			if isPublicIPv6IP(r.AAAA) {
				removed = true
				if t := r.Hdr.Ttl; t > 0 && (ttl == 0 || t < ttl) {
					ttl = t
				}
				continue
			}
		case *dns.HTTPS:
			filterSVCBIPv6Hint(&r.SVCB)
		case *dns.SVCB:
			filterSVCBIPv6Hint(r)
		}
		out = append(out, rr)
	}
	return out, removed, ttl
}

func hasSOA(rrs []dns.RR) bool {
	for _, rr := range rrs {
		if _, ok := rr.(*dns.SOA); ok {
			return true
		}
	}
	return false
}

func negativeSOA(question []dns.Question, ttl uint32) dns.RR {
	if ttl == 0 {
		ttl = ulaNegativeTTL
	}
	owner := "."
	if len(question) > 0 && question[0].Name != "" {
		owner = dns.Fqdn(question[0].Name)
	}
	return &dns.SOA{
		Hdr:     dns.RR_Header{Name: owner, Rrtype: dns.TypeSOA, Class: dns.ClassINET, Ttl: ttl},
		Ns:      "linker.invalid.",
		Mbox:    "hostmaster.linker.invalid.",
		Serial:  1,
		Refresh: 3600,
		Retry:   600,
		Expire:  86400,
		Minttl:  ttl,
	}
}

func filterSVCBIPv6Hint(record *dns.SVCB) {
	if record == nil {
		return
	}
	out := record.Value[:0]
	for _, value := range record.Value {
		hint, ok := value.(*dns.SVCBIPv6Hint)
		if !ok {
			out = append(out, value)
			continue
		}
		kept := hint.Hint[:0]
		for _, ip := range hint.Hint {
			if !isPublicIPv6IP(ip) {
				kept = append(kept, ip)
			}
		}
		if len(kept) == 0 {
			continue
		}
		hint.Hint = kept
		out = append(out, hint)
	}
	record.Value = out
}

// isPublicIPv6IP matches sing-box's ip_is_private semantics: private (ULA
// fc00::/7), loopback, multicast, link-local and unspecified addresses are
// not public.
func isPublicIPv6IP(ip net.IP) bool {
	addr, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	addr = addr.Unmap()
	return addr.Is6() && N.IsPublicAddr(addr)
}
