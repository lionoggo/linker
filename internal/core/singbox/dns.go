package singbox

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/miekg/dns"
	"github.com/sagernet/sing-box/adapter"
	C "github.com/sagernet/sing-box/constant"
	boxdns "github.com/sagernet/sing-box/dns"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing/service"

	"github.com/chenhg5/linker/internal/core"
)

var _ core.DNSResolver = (*Core)(nil)
var _ core.IPv6ULACapability = (*Core)(nil)

func (*Core) SupportsNamedDNS() bool { return true }

// SupportsIPv6ULA implements core.IPv6ULACapability.
func (*Core) SupportsIPv6ULA() bool { return true }

// Keep the native DNS transports (and their detours). Only their error
// boundary changes: a terminal DNS route must return SERVFAIL on the wire,
// rather than let sing-box's packet handler drop an exchange error. This
// also avoids a second rule-set match to decide what to do on failure.
type namedDNSRegistry struct{ *boxdns.TransportRegistry }

func (r namedDNSRegistry) CreateDNSTransport(ctx context.Context, logger log.ContextLogger, tag, typ string, opts any) (adapter.DNSTransport, error) {
	t, err := r.TransportRegistry.CreateDNSTransport(ctx, logger, tag, typ, opts)
	if err != nil {
		return t, err
	}
	if ulaFilterEnabled(ctx) {
		t = wrapULA(t)
	}
	if !strings.HasPrefix(tag, core.TagDNSResolver) {
		return t, nil
	}
	switch typ {
	case C.DNSTypeUDP, C.DNSTypeTCP, C.DNSTypeTLS, C.DNSTypeHTTPS, C.DNSTypeQUIC, C.DNSTypeHTTP3, core.TypeTailscaleDNS:
		return &namedDNSTransport{DNSTransport: t, logger: logger}, nil
	default:
		return t, nil
	}
}

type namedDNSTransport struct {
	adapter.DNSTransport
	logger log.ContextLogger
}

func (t *namedDNSTransport) unwrapDNS() adapter.DNSTransport { return t.DNSTransport }

// unwrapDNS is the transport under namedDNSRegistry's wrappers, for code
// that needs to know which one it is.
func unwrapDNS(t adapter.DNSTransport) adapter.DNSTransport {
	for {
		w, ok := t.(interface{ unwrapDNS() adapter.DNSTransport })
		if !ok {
			return t
		}
		t = w.unwrapDNS()
	}
}

// The idle-connection hooks are optional in sing-box; forward them so the
// reference manager reaches the transport it wraps.
func (t *namedDNSTransport) SetKeepIdleConnections(keep bool) {
	if k, ok := t.DNSTransport.(adapter.IdleConnectionKeeper); ok {
		k.SetKeepIdleConnections(keep)
	}
}

func (t *namedDNSTransport) CloseIdleConnections() {
	if k, ok := t.DNSTransport.(adapter.IdleConnectionKeeper); ok {
		k.CloseIdleConnections()
	}
}

func (t *namedDNSTransport) References() ([]string, []string) {
	if r, ok := t.DNSTransport.(adapter.Referrer); ok {
		return r.References()
	}
	return nil, nil
}

func (t *namedDNSTransport) result(ctx context.Context, q, resp *dns.Msg, err error) (*dns.Msg, error) {
	if err == nil {
		return resp, nil
	}
	// Don't let the HTTP transport's error (which may contain the resolver's
	// private URL) reach the daemon, status output or the privileged helper log.
	t.logger.DebugContext(ctx, "bound DNS transport failed; returning SERVFAIL")
	return new(dns.Msg).SetRcode(q, dns.RcodeServerFailure), nil
}

func (t *namedDNSTransport) Exchange(ctx context.Context, q *dns.Msg) (*dns.Msg, error) {
	resp, err := t.DNSTransport.Exchange(ctx, q)
	return t.result(ctx, q, resp, err)
}

func (t *namedDNSTransport) ExchangeAsync(ctx context.Context, q *dns.Msg, cb func(*dns.Msg, error)) {
	t.DNSTransport.ExchangeAsync(ctx, q, func(resp *dns.Msg, err error) {
		cb(t.result(ctx, q, resp, err))
	})
}

// dnsDetours maps each named native DNS transport to its detour. It
// excludes legacy resolvers and direct or interface-bound transports.
func dnsDetours(opts option.Options) map[string]string {
	detours := map[string]string{}
	if opts.DNS != nil {
		for _, server := range opts.DNS.Servers {
			if !strings.HasPrefix(server.Tag, core.TagDNSResolver) {
				continue
			}
			if dialer, ok := server.Options.(option.DialerOptionsWrapper); ok {
				if tag := dialer.TakeDialerOptions().Detour; tag != "" {
					detours[server.Tag] = tag
				}
			}
		}
	}
	return detours
}

// outboundReaches follows nested group members and node chains too.
func outboundReaches(m adapter.OutboundManager, from, to string, seen map[string]bool) bool {
	if from == to {
		return true
	}
	if seen[from] {
		return false
	}
	seen[from] = true
	if ob, ok := m.Outbound(from); ok {
		for _, next := range ob.Dependencies() {
			if outboundReaches(m, next, to, seen) {
				return true
			}
		}
	}
	return false
}

type dnsSelectionCache struct {
	adapter.CacheFile
	protected map[string]*option.SelectorOutboundOptions
}

// LoadSelected is only called by sing-box's selector at start.
func (c dnsSelectionCache) LoadSelected(group string) string {
	selector := c.protected[group]
	if selector != nil && selector.Default != "" {
		return "" // the compiled default must win before any listener opens
	}
	pick := c.CacheFile.LoadSelected(group)
	if selector != nil && pick != "" && !slices.Contains(selector.Outbounds, pick) {
		return "REJECT" // a choice in the core cache disappeared
	}
	return pick
}

func prepareDNSSelections(ctx context.Context, m adapter.OutboundManager, detours map[string]string, outbounds []option.Outbound) {
	cache := service.FromContext[adapter.CacheFile](ctx)
	if cache == nil || len(detours) == 0 {
		return
	}
	protected := map[string]*option.SelectorOutboundOptions{}
	for _, ob := range outbounds {
		selector, ok := ob.Options.(*option.SelectorOutboundOptions)
		if !ok {
			continue
		}
		for _, via := range detours {
			if outboundReaches(m, via, ob.Tag, map[string]bool{}) {
				protected[ob.Tag] = selector
				break
			}
		}
	}
	service.MustRegister[adapter.CacheFile](ctx, dnsSelectionCache{CacheFile: cache, protected: protected})
}

func (c *Core) resetDetouredDNS(group string) {
	transports := service.FromContext[adapter.DNSTransportManager](c.ctx)
	for tag, via := range c.dnsVia {
		if outboundReaches(c.box.Outbound(), via, group, map[string]bool{}) {
			if transport, ok := transports.Transport(tag); ok {
				transport.Reset()
			}
		}
	}
}

// QueryDNS implements core.DNSResolver: it asks the core's DNS router in
// process, the way sing-box's own stats API does (so the query goes
// through the DNS rules), without needing that API: phone configs leave
// it out.
func (c *Core) QueryDNS(ctx context.Context, name, qtype string) (*core.DNSResponse, error) {
	c.mu.Lock()
	running, boxCtx := c.box != nil, c.ctx
	c.mu.Unlock()
	if !running || boxCtx == nil {
		return nil, core.ErrNotRunning
	}
	router := service.FromContext[adapter.DNSRouter](boxCtx)
	if router == nil {
		return nil, fmt.Errorf("the core has no DNS router")
	}
	if qtype == "" {
		qtype = "A"
	}
	t, ok := dns.StringToType[strings.ToUpper(qtype)]
	if !ok {
		return nil, fmt.Errorf("unknown query type %q", qtype)
	}
	ctx, cancel := context.WithTimeout(ctx, C.DNSTimeout)
	defer cancel()
	stop := context.AfterFunc(boxCtx, cancel)
	defer stop()
	var msg dns.Msg
	msg.SetQuestion(dns.Fqdn(name), t)
	resp, err := router.Exchange(ctx, &msg, adapter.DNSQueryOptions{DisableReverseMapping: true})
	if err != nil {
		return nil, err
	}
	if err := boxCtx.Err(); err != nil {
		return nil, err
	}
	out := &core.DNSResponse{Rcode: dns.RcodeToString[resp.Rcode]}
	for _, rr := range resp.Answer {
		h := rr.Header()
		out.Answers = append(out.Answers, core.DNSRecord{
			Name: strings.TrimSuffix(h.Name, "."), Type: dns.TypeToString[h.Rrtype], TTL: h.Ttl,
			Data: strings.TrimSpace(rr.String()[len(h.String()):]),
		})
	}
	return out, nil
}
