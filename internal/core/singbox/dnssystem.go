package singbox

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/netaudit"
	"github.com/miekg/dns"
	"github.com/sagernet/sing-box/adapter"
	boxdns "github.com/sagernet/sing-box/dns"
	hostsfile "github.com/sagernet/sing-box/dns/transport/hosts"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing/service"
)

// dnsSystemOptions configure a linker-dns-system DNS server: Upstream is
// the tag of the server asked for every name the system itself would not
// answer differently (enhanced mode: the network's DNS server, by DHCP,
// with public servers behind it).
type dnsSystemOptions struct {
	Upstream string `json:"upstream"`
}

// dnsSystem stands in for the system resolver where asking it would loop:
// in enhanced mode the system's DNS server is Linker's TUN interface. It
// answers as macOS's own resolver would, for the names that matter on a
// VPN (#445):
//
//  1. A and AAAA from the hosts file (/etc/hosts, Windows' drivers\etc\hosts);
//  2. names under a domain the system has a resolver of its own for (on
//     macOS, the supplemental resolvers `scutil --dns` lists, which VPN
//     clients add for their internal domains): asked from that resolver,
//     over the interface the system routes it through;
//  3. everything else: the upstream server.
type dnsSystem struct {
	boxdns.TransportAdapter
	ctx      context.Context
	logger   log.ContextLogger
	upTag    string
	hosts    hostsLookup
	scoped   *scopedResolvers
	exchange func(ctx context.Context, server netip.AddrPort, q *dns.Msg) (*dns.Msg, error)

	mu       sync.Mutex
	upstream adapter.DNSTransport
}

type hostsLookup interface {
	Lookup(name string) []netip.Addr
}

var _ adapter.DNSTransport = (*dnsSystem)(nil)

// systemHosts opens the system's hosts file (nil when it has none). A
// variable, for tests.
var systemHosts = func() hostsLookup {
	f, err := hostsfile.NewDefault()
	if err != nil {
		return nil
	}
	return f
}

func newDNSSystem(ctx context.Context, logger log.ContextLogger, tag string, o dnsSystemOptions) (adapter.DNSTransport, error) {
	if o.Upstream == "" || o.Upstream == tag {
		return nil, errors.New("linker-dns-system needs an upstream server")
	}
	t := &dnsSystem{
		TransportAdapter: boxdns.NewTransportAdapter(core.TypeDNSSystem, tag, []string{o.Upstream}),
		ctx:              ctx,
		logger:           logger,
		upTag:            o.Upstream,
		hosts:            systemHosts(),
		scoped:           &scopedResolvers{load: loadScopedResolvers},
	}
	routes := followRoutes(ctx)
	t.exchange = func(ctx context.Context, server netip.AddrPort, q *dns.Msg) (*dns.Msg, error) {
		return exchangeBound(ctx, routes, server, q)
	}
	return t, nil
}

func (t *dnsSystem) Start(stage adapter.StartStage, _ *adapter.Scope) error {
	if stage != adapter.StartStateStart {
		return nil
	}
	m := service.FromContext[adapter.DNSTransportManager](t.ctx)
	if m == nil {
		return errors.New("linker-dns-system: no DNS transport manager")
	}
	up, ok := m.Transport(t.upTag)
	if !ok {
		return errors.New("linker-dns-system: unknown DNS server " + t.upTag)
	}
	t.mu.Lock()
	t.upstream = up
	t.mu.Unlock()
	return nil
}

func (t *dnsSystem) Close() error { return nil }
func (t *dnsSystem) Reset()       { t.scoped.invalidate() }

func (t *dnsSystem) upstreamServer() adapter.DNSTransport {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.upstream
}

func (t *dnsSystem) Exchange(ctx context.Context, q *dns.Msg) (*dns.Msg, error) {
	if len(q.Question) == 0 {
		return nil, errors.New("linker-dns-system: no question")
	}
	question := q.Question[0]
	name := strings.TrimSuffix(strings.ToLower(question.Name), ".")
	if t.hosts != nil && (question.Qtype == dns.TypeA || question.Qtype == dns.TypeAAAA) {
		if addrs := t.hosts.Lookup(name); len(addrs) > 0 {
			// Like the system: a name in the hosts file is answered from
			// it only, so AAAA for an IPv4-only entry is empty.
			return boxdns.FixedResponse(q.Id, question, addrs, hostsTTL), nil
		}
	}
	if servers := t.scoped.match(ctx, name); len(servers) > 0 {
		return t.askScoped(ctx, name, servers, q)
	}
	up := t.upstreamServer()
	if up == nil {
		return nil, errors.New("linker-dns-system: not started")
	}
	return up.Exchange(ctx, q)
}

func (t *dnsSystem) ExchangeAsync(ctx context.Context, q *dns.Msg, callback func(*dns.Msg, error)) {
	go func() {
		r, err := t.Exchange(ctx, q)
		callback(r, err)
	}()
}

// askScoped asks a domain's own resolvers in order. It does not fall back
// to the upstream server: the system would not either, and the network's
// DNS server cannot know a VPN's internal names. A failure re-reads the
// resolvers on the next lookup (the VPN may have gone).
func (t *dnsSystem) askScoped(ctx context.Context, name string, servers []netip.AddrPort, q *dns.Msg) (*dns.Msg, error) {
	var last error
	for _, s := range servers {
		r, err := t.exchange(ctx, s, q)
		if err == nil && r != nil && r.Rcode != dns.RcodeServerFailure && r.Rcode != dns.RcodeRefused {
			return r, nil
		}
		if err == nil {
			err = errors.New(dns.RcodeToString[r.Rcode])
		}
		last = err
		if ctx.Err() != nil {
			break
		}
	}
	t.scoped.invalidate()
	return nil, errors.New("linker-dns-system: the resolver for " + name + " did not answer: " + last.Error())
}

// hostsTTL is how long a hosts-file answer may be kept (seconds): short,
// so an edit takes effect soon.
const hostsTTL = 60

// exchangeBound asks server over UDP (TCP when the answer is truncated),
// from a socket bound the way the direct outbound binds: to the interface
// the system routes server through, never Linker's own TUN interface.
func exchangeBound(ctx context.Context, routes context.Context, server netip.AddrPort, q *dns.Msg) (*dns.Msg, error) {
	d := &net.Dialer{}
	if nm := service.FromContext[adapter.NetworkManager](routes); nm != nil {
		if bind := nm.AutoDetectInterfaceFunc(); bind != nil {
			d.Control = bind
		}
	}
	c := &dns.Client{Net: "udp", Dialer: d, Timeout: scopedTimeout}
	r, _, err := c.ExchangeContext(ctx, q.Copy(), server.String())
	if err == nil && r != nil && r.Truncated {
		c.Net = "tcp"
		r, _, err = c.ExchangeContext(ctx, q.Copy(), server.String())
	}
	return r, err
}

// scopedTimeout bounds one question to one resolver.
const scopedTimeout = 4 * time.Second

// scopedResolver is a domain the system has resolvers of its own for.
type scopedResolver struct {
	domain  string // lower case, no trailing dot
	servers []netip.AddrPort
}

// scopedTTL is how long the system's list of resolvers is kept. A VPN
// that connects is seen within this time; one whose resolver stops
// answering is re-read at once (invalidate).
const scopedTTL = 10 * time.Second

// scopedResolvers keeps the system's per-domain resolvers for scopedTTL.
type scopedResolvers struct {
	load func(context.Context) ([]scopedResolver, error) // nil: none on this system

	mu      sync.Mutex
	list    []scopedResolver
	expires time.Time
}

func (s *scopedResolvers) invalidate() {
	s.mu.Lock()
	s.expires = time.Time{}
	s.mu.Unlock()
}

// match returns the servers of the longest domain name is in, if any.
func (s *scopedResolvers) match(ctx context.Context, name string) []netip.AddrPort {
	if s.load == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if now := time.Now(); now.After(s.expires) {
		list, err := s.load(ctx)
		if err != nil {
			list = nil // and try again soon
		}
		s.list, s.expires = list, now.Add(scopedTTL)
	}
	var best *scopedResolver
	for i := range s.list {
		r := &s.list[i]
		if (name == r.domain || strings.HasSuffix(name, "."+r.domain)) && (best == nil || len(r.domain) > len(best.domain)) {
			best = r
		}
	}
	if best == nil {
		return nil
	}
	return best.servers
}

// scopedFrom picks, from the resolvers `scutil --dns` lists, those for a
// domain. Resolvers scoped to one interface (its second half) repeat the
// default ones and are left out; for a domain listed twice the first, in
// the system's order, wins.
func scopedFrom(rs []netaudit.Resolver) []scopedResolver {
	var out []scopedResolver
	seen := map[string]bool{}
	for _, r := range rs {
		if r.Scope == "interface" || seen[r.Domain] {
			continue
		}
		if s, ok := usableScoped(r.Domain, r.Servers, r.Port); ok {
			seen[r.Domain] = true
			out = append(out, s)
		}
	}
	return out
}

// usableScoped keeps the resolvers worth asking: those for a domain (the
// default resolver is the upstream server's job), not multicast DNS's
// "local", and with servers that are not Linker's own TUN addresses
// (asking those would loop).
func usableScoped(domain string, servers []string, port int) (scopedResolver, bool) {
	if port <= 0 || port > 65535 {
		port = 53
	}
	domain = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
	if domain == "" || domain == "local" || strings.HasSuffix(domain, ".local") {
		return scopedResolver{}, false
	}
	r := scopedResolver{domain: domain}
	for _, s := range servers {
		a, err := netip.ParseAddr(strings.TrimSpace(s))
		if err != nil || a.IsUnspecified() || isLinkerTUNAddr(a.Unmap()) {
			continue
		}
		r.servers = append(r.servers, netip.AddrPortFrom(a, uint16(port)))
	}
	return r, len(r.servers) > 0
}

// linkerTUNPrefixes hold Linker's TUN addresses and its DNS address there.
var linkerTUNPrefixes = []netip.Prefix{
	netip.PrefixFrom(netip.MustParseAddr(core.TUNIPv4Address), 30).Masked(),
	netip.PrefixFrom(netip.MustParseAddr(core.TUNIPv6Address), 126).Masked(),
}

func isLinkerTUNAddr(a netip.Addr) bool {
	for _, p := range linkerTUNPrefixes {
		if p.Contains(a.WithZone("")) {
			return true
		}
	}
	return false
}
