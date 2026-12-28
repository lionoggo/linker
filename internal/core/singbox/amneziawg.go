package singbox

// The AmneziaWG line type: a sing-box endpoint, like WireGuard's, whose
// tunnel is amneziawg-go (internal/core/singbox/awg) on the core's own
// network stack.

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/core/singbox/awg"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/endpoint"
	"github.com/sagernet/sing-box/common/dialer"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	"github.com/sagernet/sing-tun"
	"github.com/sagernet/sing/common"
	E "github.com/sagernet/sing/common/exceptions"
	"github.com/sagernet/sing/common/logger"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
	"github.com/sagernet/sing/service"
)

// amneziaWGOptions are a WireGuard endpoint's options plus AmneziaWG's.
type amneziaWGOptions struct {
	option.WireGuardEndpointOptions
	Amnezia amneziaOptions `json:"amnezia"`
}

// amneziaOptions are the AmneziaWG settings (amneziawg-go v3: versions 1.0,
// 2.0 and 3.x). Zero values are WireGuard's own behaviour.
type amneziaOptions struct {
	Jc   uint32 `json:"jc,omitempty"`
	Jmin uint32 `json:"jmin,omitempty"`
	Jmax uint32 `json:"jmax,omitempty"`
	S1   uint32 `json:"s1,omitempty"`
	S2   uint32 `json:"s2,omitempty"`
	S3   uint32 `json:"s3,omitempty"`
	S4   uint32 `json:"s4,omitempty"`
	// H1-H4: one message type or a range "a-b".
	H1 string `json:"h1,omitempty"`
	H2 string `json:"h2,omitempty"`
	H3 string `json:"h3,omitempty"`
	H4 string `json:"h4,omitempty"`
	// I1-I5: signature packets ("<b 0x...><r 16>...").
	I1 string `json:"i1,omitempty"`
	I2 string `json:"i2,omitempty"`
	I3 string `json:"i3,omitempty"`
	I4 string `json:"i4,omitempty"`
	I5 string `json:"i5,omitempty"`
	// 3.x.
	HeaderProtectionKey    string `json:"header_protection_key,omitempty"` // base64, as awg genkey writes it
	ContentPaddingAddition string `json:"content_padding_addition,omitempty"`
	RekeyAfterTime         string `json:"rekey_after_time,omitempty"`
	RekeyTimeout           string `json:"rekey_timeout,omitempty"`
	RejectAfterTime        string `json:"reject_after_time,omitempty"`
	KeepaliveTimeout       string `json:"keepalive_timeout,omitempty"`
	MaxHandshakeAttempts   string `json:"max_handshake_attempts,omitempty"`
	RandomTrailers         bool   `json:"random_trailers,omitempty"`
	DisableCookies         bool   `json:"disable_cookies,omitempty"`
}

// uapi is the settings as amneziawg-go's configuration lines. A value
// may not hold a line break: it would add a line of its own.
func (o amneziaOptions) uapi() ([]string, error) {
	var lines []string
	num := func(k string, v uint32) {
		if v != 0 {
			lines = append(lines, k+"="+strconv.FormatUint(uint64(v), 10))
		}
	}
	num("jc", o.Jc)
	num("jmin", o.Jmin)
	num("jmax", o.Jmax)
	num("s1", o.S1)
	num("s2", o.S2)
	num("s3", o.S3)
	num("s4", o.S4)
	for _, kv := range [][2]string{
		{"h1", o.H1}, {"h2", o.H2}, {"h3", o.H3}, {"h4", o.H4},
		{"i1", o.I1}, {"i2", o.I2}, {"i3", o.I3}, {"i4", o.I4}, {"i5", o.I5},
		{"content_padding_addition", o.ContentPaddingAddition},
		{"rekey_after_time", o.RekeyAfterTime}, {"rekey_timeout", o.RekeyTimeout},
		{"reject_after_time", o.RejectAfterTime}, {"keepalive_timeout", o.KeepaliveTimeout},
		{"max_handshake_attempts", o.MaxHandshakeAttempts},
	} {
		if kv[1] == "" {
			continue
		}
		if strings.ContainsAny(kv[1], "\r\n") {
			return nil, E.New("amnezia ", kv[0], ": a line break")
		}
		lines = append(lines, kv[0]+"="+kv[1])
	}
	if o.HeaderProtectionKey != "" {
		b, err := base64.StdEncoding.DecodeString(o.HeaderProtectionKey)
		if err != nil || len(b) != 32 {
			return nil, E.New("amnezia header_protection_key: not a 32-byte base64 key")
		}
		lines = append(lines, "header_protection_key="+hex.EncodeToString(b))
	}
	if o.RandomTrailers {
		lines = append(lines, "random_trailers=true")
	}
	if o.DisableCookies {
		lines = append(lines, "disable_cookies=true")
	}
	return lines, nil
}

func registerAmneziaWG(registry *endpoint.Registry) {
	endpoint.Register[amneziaWGOptions](registry, core.TypeAmneziaWG, newAmneziaWG)
}

type amneziaWG struct {
	endpoint.Adapter
	logger     logger.ContextLogger
	dnsRouter  adapter.DNSRouter
	tunnel     *awg.Endpoint
	bindAccess sync.Mutex
	started    atomic.Bool
}

var _ adapter.InterfaceUpdateListener = (*amneziaWG)(nil)

func newAmneziaWG(ctx context.Context, router adapter.Router, logger log.ContextLogger, tag string, options amneziaWGOptions) (adapter.Endpoint, error) {
	if options.System || options.ListenPort != 0 {
		return nil, E.New("an AmneziaWG line runs inside Linker: no system interface or listen port")
	}
	obf, err := options.Amnezia.uapi()
	if err != nil {
		return nil, err
	}
	ep := &amneziaWG{
		Adapter:   endpoint.NewAdapterWithDialerOptions(core.TypeAmneziaWG, tag, []string{N.NetworkTCP, N.NetworkUDP}, options.DialerOptions),
		logger:    logger,
		dnsRouter: service.FromContext[adapter.DNSRouter](ctx),
	}
	outboundDialer, err := dialer.NewWithOptions(dialer.Options{
		Context: ctx,
		Options: options.DialerOptions,
		RemoteIsDomain: common.Any(options.Peers, func(it option.WireGuardPeer) bool {
			return !M.ParseAddr(it.Address).IsValid()
		}),
		ResolverOnDetour: true,
	})
	if err != nil {
		return nil, err
	}
	networkManager := service.FromContext[adapter.NetworkManager](ctx)
	tunnel, err := awg.NewEndpoint(awg.EndpointOptions{
		DeviceOptions: awg.DeviceOptions{
			Context:         ctx,
			Logger:          logger,
			UDPTimeout:      C.UDPTimeout,
			UDPMapping:      tun.NATMapping(options.UDPMapping),
			UDPFiltering:    tun.NATFiltering(options.UDPFiltering),
			UDPNATMax:       options.UDPNATMax,
			InterfaceFinder: networkManager.InterfaceFinder(),
			MTU:             options.MTU,
			Address:         options.Address,
		},
		Dialer:      outboundDialer,
		PrivateKey:  options.PrivateKey,
		Obfuscation: obf,
		ResolvePeer: func(domain string) ([]netip.Addr, error) {
			return ep.dnsRouter.Lookup(ctx, domain, outboundDialer.(dialer.ResolveDialer).QueryOptions())
		},
		Peers: common.Map(options.Peers, func(it option.WireGuardPeer) awg.PeerOptions {
			return awg.PeerOptions{
				Endpoint:                    M.ParseSocksaddrHostPort(it.Address, it.Port),
				PublicKey:                   it.PublicKey,
				PreSharedKey:                it.PreSharedKey,
				AllowedIPs:                  it.AllowedIPs,
				PersistentKeepaliveInterval: it.PersistentKeepaliveInterval,
			}
		}),
	})
	if err != nil {
		return nil, err
	}
	ep.tunnel = tunnel
	return ep, nil
}

func (w *amneziaWG) Start(stage adapter.StartStage, scope *adapter.Scope) error {
	// A peer named by domain waits for DNS (post-start), as WireGuard's does.
	late := w.tunnel.HasDomainPeer()
	switch stage {
	case adapter.StartStateInitialize:
		scope.Add(w.tunnel.Close)
	case adapter.StartStateStart, adapter.StartStatePostStart:
		if late != (stage == adapter.StartStatePostStart) {
			return nil
		}
		if err := w.tunnel.Start(); err != nil {
			return err
		}
		w.started.Store(true)
		scope.Add(func() error {
			w.bindAccess.Lock()
			w.started.Store(false)
			w.bindAccess.Unlock()
			return nil
		})
	}
	return nil
}

func (w *amneziaWG) InterfaceUpdated(ctx context.Context) {
	if !w.started.Load() {
		return
	}
	go func() {
		w.bindAccess.Lock()
		defer w.bindAccess.Unlock()
		if ctx.Err() != nil || !w.started.Load() {
			return
		}
		if err := w.tunnel.BindUpdate(); err != nil {
			w.logger.Error(E.Cause(err, "update bind"))
		}
	}()
}

func (w *amneziaWG) DialContext(ctx context.Context, network string, destination M.Socksaddr) (net.Conn, error) {
	switch network {
	case N.NetworkTCP:
		w.logger.InfoContext(ctx, "outbound connection to ", destination)
	case N.NetworkUDP:
		w.logger.InfoContext(ctx, "outbound packet connection to ", destination)
	}
	if !w.started.Load() {
		return nil, E.New("AmneziaWG is not ready yet")
	}
	if destination.IsDomain() {
		addrs, err := w.dnsRouter.Lookup(ctx, destination.Fqdn, adapter.DNSQueryOptions{})
		if err != nil {
			return nil, err
		}
		return N.DialSerial(ctx, w.tunnel, network, destination, addrs)
	} else if !destination.Addr.IsValid() {
		return nil, E.New("invalid destination: ", destination)
	}
	return w.tunnel.DialContext(ctx, network, destination)
}

func (w *amneziaWG) ListenPacket(ctx context.Context, destination M.Socksaddr) (net.PacketConn, error) {
	w.logger.InfoContext(ctx, "outbound packet connection to ", destination)
	if !w.started.Load() {
		return nil, E.New("AmneziaWG is not ready yet")
	}
	if destination.IsDomain() {
		addrs, err := w.dnsRouter.Lookup(ctx, destination.Fqdn, adapter.DNSQueryOptions{})
		if err != nil {
			return nil, err
		}
		conn, _, err := N.ListenSerial(ctx, w.tunnel, destination, addrs)
		return conn, err
	}
	return w.tunnel.ListenPacket(ctx, destination)
}
