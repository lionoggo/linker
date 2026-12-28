package singbox

import (
	"context"
	"github.com/chenhg5/linker/internal/core"
	"hash/fnv"
	"net"
	"slices"
	"sync/atomic"
	"time"

	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/outbound"
	"github.com/sagernet/sing-box/common/urltest"
	C "github.com/sagernet/sing-box/constant"
	sbdns "github.com/sagernet/sing-box/dns"
	"github.com/sagernet/sing-box/dns/transport"
	"github.com/sagernet/sing-box/include"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing-box/protocol/direct"
	"github.com/sagernet/sing-box/protocol/group"
	"github.com/sagernet/sing/common"
	E "github.com/sagernet/sing/common/exceptions"
	"github.com/sagernet/sing/common/json/badoption"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
	"github.com/sagernet/sing/service"
	"golang.org/x/net/publicsuffix"

	box "github.com/sagernet/sing-box"
)

// boxContext is include.Context plus Linker's own outbound types, and the
// platform's "local" DNS server when it answers one (localDNS may be nil).
func boxContext(ctx context.Context, localDNS LocalDNS) context.Context {
	outbounds := include.OutboundRegistry()
	outbound.Register[loadBalanceOptions](outbounds, core.TypeLoadBalance, newLoadBalance)
	outbound.Register[fallbackOptions](outbounds, core.TypeFallback, newFallback)
	outbound.Register[smartOptions](outbounds, core.TypeSmart, newSmart)
	outbound.Register[tailscaleDirectOptions](outbounds, core.TypeTailscaleDirect, newTailscaleDirect)
	registerXHTTP(outbounds)
	registerAnyTLS(outbounds)
	// DIRECT, and the DNS servers that dial without a detour, follow the
	// system's routes to other interfaces (routebind.go, #445).
	outbound.Register[option.DirectOutboundOptions](outbounds, C.TypeDirect,
		func(ctx context.Context, router adapter.Router, logger log.ContextLogger, tag string, options option.DirectOutboundOptions) (adapter.Outbound, error) {
			return direct.NewOutbound(followRoutes(ctx), router, logger, tag, options)
		})
	dnsTransports := include.DNSTransportRegistry()
	sbdns.RegisterTransport[option.RemoteDNSServerOptions](dnsTransports, C.DNSTypeUDP, routed(transport.NewUDP))
	sbdns.RegisterTransport[option.RemoteDNSServerOptions](dnsTransports, C.DNSTypeTCP, routed(transport.NewTCP))
	sbdns.RegisterTransport[option.RemoteTLSDNSServerOptions](dnsTransports, C.DNSTypeTLS, routed(transport.NewTLS))
	sbdns.RegisterTransport[option.RemoteHTTPSDNSServerOptions](dnsTransports, C.DNSTypeHTTPS, routed(transport.NewHTTPS))
	sbdns.RegisterTransport[tailscaleDNSOptions](dnsTransports, core.TypeTailscaleDNS, newTailscaleDNS)
	sbdns.RegisterTransport[dnsFallbackOptions](dnsTransports, core.TypeDNSFallback, newDNSFallback)
	sbdns.RegisterTransport[dnsSystemOptions](dnsTransports, core.TypeDNSSystem, newDNSSystem)
	if localDNS != nil && localDNS.AnswersLocalDNS() {
		sbdns.RegisterTransport[option.LocalDNSServerOptions](dnsTransports, C.DNSTypeLocal,
			func(ctx context.Context, logger log.ContextLogger, tag string, options option.LocalDNSServerOptions) (adapter.DNSTransport, error) {
				return newLocalDNS(ctx, logger, tag, options, localDNS)
			})
	}
	endpoints := include.EndpointRegistry()
	registerAmneziaWG(endpoints)
	return box.Context(ctx, include.InboundRegistry(), outbounds, endpoints,
		namedDNSRegistry{dnsTransports}, include.ServiceRegistry(), include.CertificateProviderRegistry())
}

// loadBalanceOptions configure a linker-load-balance outbound, Linker's
// extension to sing-box: each connection goes to one live member, chosen
// in turn (round-robin) or by the destination's registrable domain
// (consistent-hashing), so a site keeps its line.
type loadBalanceOptions struct {
	Outbounds []string           `json:"outbounds"`
	Strategy  string             `json:"strategy,omitempty"`
	URL       string             `json:"url,omitempty"`
	Interval  badoption.Duration `json:"interval,omitempty"`
}

// loadBalance is deliberately not an adapter.OutboundGroup: sing-box's
// router resolves a group to a member with Selected(network) before it
// knows the destination, which rules out hashing by site. As a plain
// outbound it gets DialContext with the destination; Core.Groups lists it
// as a group all the same.
type loadBalance struct {
	outbound.Adapter
	ctx      context.Context
	manager  adapter.OutboundManager
	logger   log.ContextLogger
	tags     []string
	hashing  bool
	link     string
	interval time.Duration

	members []adapter.Outbound
	health  *group.URLTestGroup // periodic tests; its history says who is alive
	history *urltest.HistoryStorage
	next    atomic.Uint64
	lastTCP common.TypedValue[adapter.Outbound]
	lastUDP common.TypedValue[adapter.Outbound]
}

func newLoadBalance(ctx context.Context, _ adapter.Router, logger log.ContextLogger, tag string, opt loadBalanceOptions) (adapter.Outbound, error) {
	if len(opt.Outbounds) == 0 {
		return nil, E.New("missing tags")
	}
	for i, t := range opt.Outbounds {
		if slices.Contains(opt.Outbounds[:i], t) {
			return nil, E.New("duplicate tag: ", t)
		}
	}
	switch opt.Strategy {
	case "", core.StrategyRoundRobin, core.StrategyConsistentHashing:
	default:
		return nil, E.New("strategy ", opt.Strategy, ": want round-robin or consistent-hashing")
	}
	return &loadBalance{
		Adapter:  outbound.NewAdapter(core.TypeLoadBalance, tag, []string{N.NetworkTCP, N.NetworkUDP}, opt.Outbounds),
		ctx:      ctx,
		manager:  service.FromContext[adapter.OutboundManager](ctx),
		logger:   logger,
		tags:     opt.Outbounds,
		hashing:  opt.Strategy == core.StrategyConsistentHashing,
		link:     opt.URL,
		interval: time.Duration(opt.Interval),
	}, nil
}

func (l *loadBalance) Start(stage adapter.StartStage, scope *adapter.Scope) error {
	switch stage {
	case adapter.StartStateStart:
		for i, t := range l.tags {
			ob, ok := l.manager.Outbound(t)
			if !ok {
				return E.New("outbound ", i, " not found: ", t)
			}
			l.members = append(l.members, ob)
		}
		// sing-box refuses a test interval longer than the idle timeout
		// (30 minutes unless set); stretch the timeout to the interval so
		// a group tested hourly still starts.
		idle := C.DefaultURLTestIdleTimeout
		if l.interval > idle {
			idle = l.interval
		}
		h, err := group.NewURLTestGroup(l.ctx, l.manager, l.logger, l.members, l.link, l.interval, 0, idle, false)
		if err != nil {
			return err
		}
		l.health = h
		l.history = service.PtrFromContext[urltest.HistoryStorage](l.ctx)
	case adapter.StartStateStarted:
		l.health.PostStart()
		scope.Add(l.health.Close)
	}
	return nil
}

// All lists the members.
func (l *loadBalance) All() []string { return l.tags }

// Selected is the member the last connection on network went to.
func (l *loadBalance) Selected(network string) adapter.Outbound {
	var ob adapter.Outbound
	if network == N.NetworkUDP {
		ob = l.lastUDP.Load()
	} else {
		network = N.NetworkTCP
		ob = l.lastTCP.Load()
	}
	if ob == nil {
		ob = l.pick(network, M.Socksaddr{})
	}
	return ob
}

// URLTest tests every member now.
func (l *loadBalance) URLTest(ctx context.Context) (map[string]uint16, error) {
	return l.health.URLTest(ctx)
}

// pick chooses the member for one connection.
func (l *loadBalance) pick(network string, dest M.Socksaddr) adapter.Outbound {
	var live, usable []adapter.Outbound
	for _, ob := range l.members {
		if !common.Contains(ob.Network(), network) {
			continue
		}
		usable = append(usable, ob)
		if l.history != nil && l.history.LoadURLTestHistory(group.RealTag(ob, network)) != nil {
			live = append(live, ob)
		}
	}
	if len(live) == 0 {
		live = usable // nothing tested yet, or everything failed: try them all
	}
	if len(live) == 0 {
		return nil
	}
	if l.hashing {
		return live[rendezvous(hashKey(dest), l.tagsOf(live))]
	}
	return live[(l.next.Add(1)-1)%uint64(len(live))]
}

func (l *loadBalance) tagsOf(obs []adapter.Outbound) []string {
	tags := make([]string, len(obs))
	for i, ob := range obs {
		tags[i] = ob.Tag()
	}
	return tags
}

func (l *loadBalance) record(network string, ob adapter.Outbound) {
	if network == N.NetworkUDP {
		l.lastUDP.Store(ob)
	} else {
		l.lastTCP.Store(ob)
	}
}

func (l *loadBalance) failed(ctx context.Context, ob adapter.Outbound, network string, err error) {
	l.logger.ErrorContext(ctx, err)
	if l.history != nil && !E.IsClosedOrCanceled(err) {
		// Count it as down until the next test says otherwise.
		l.history.DeleteURLTestHistory(group.RealTag(ob, network))
	}
}

// DialContext implements adapter.Outbound.
func (l *loadBalance) DialContext(ctx context.Context, network string, dest M.Socksaddr) (net.Conn, error) {
	l.health.Touch()
	nw := N.NetworkName(network)
	ob := l.pick(nw, dest)
	if ob == nil {
		return nil, E.New("missing supported outbound")
	}
	l.record(nw, ob)
	conn, err := ob.DialContext(ctx, network, dest)
	if err != nil {
		l.failed(ctx, ob, nw, err)
		return nil, err
	}
	return conn, nil
}

// ListenPacket implements adapter.Outbound.
func (l *loadBalance) ListenPacket(ctx context.Context, dest M.Socksaddr) (net.PacketConn, error) {
	l.health.Touch()
	ob := l.pick(N.NetworkUDP, dest)
	if ob == nil {
		return nil, E.New("missing supported outbound")
	}
	l.record(N.NetworkUDP, ob)
	conn, err := ob.ListenPacket(ctx, dest)
	if err != nil {
		l.failed(ctx, ob, N.NetworkUDP, err)
		return nil, err
	}
	return conn, nil
}

// hashKey is what consistent hashing keeps on one line: the registrable
// domain (www.example.co.uk and api.example.co.uk share one), else the IP.
func hashKey(dest M.Socksaddr) string {
	if dest.IsFqdn() {
		if d, err := publicsuffix.EffectiveTLDPlusOne(dest.Fqdn); err == nil {
			return d
		}
		return dest.Fqdn
	}
	if dest.Addr.IsValid() {
		return dest.Addr.Unmap().String()
	}
	return ""
}

// rendezvous returns the index of the tag with the highest hash for key
// (highest random weight hashing): when a member goes away only the keys
// that were on it move.
func rendezvous(key string, tags []string) int {
	best, bestScore := 0, uint64(0)
	for i, t := range tags {
		h := fnv.New64a()
		_, _ = h.Write([]byte(key))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(t))
		if s := mix(h.Sum64()); i == 0 || s > bestScore {
			best, bestScore = i, s
		}
	}
	return best
}

// mix spreads FNV's output (splitmix64 finalizer).
func mix(x uint64) uint64 {
	x ^= x >> 30
	x *= 0xbf58476d1ce4e5b9
	x ^= x >> 27
	x *= 0x94d049bb133111eb
	return x ^ x>>31
}

// routed makes a DNS server constructor dial with followRoutes.
func routed[T any](newTransport sbdns.TransportConstructorFunc[T]) sbdns.TransportConstructorFunc[T] {
	return func(ctx context.Context, logger log.ContextLogger, tag string, options T) (adapter.DNSTransport, error) {
		return newTransport(followRoutes(ctx), logger, tag, options)
	}
}
