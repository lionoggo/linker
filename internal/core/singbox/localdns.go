package singbox

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync"
	"time"

	"github.com/miekg/dns"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/dialer"
	C "github.com/sagernet/sing-box/constant"
	sbdns "github.com/sagernet/sing-box/dns"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing-box/option"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

// LocalDNS is implemented by a platform whose "local" DNS server Linker
// answers itself. On Android, Go cannot read the system's resolvers (there
// is no /etc/resolv.conf: it would ask [::1]:53, where nothing answers), so
// "local" asks the physical network's DNS servers, which the app reports.
// sing-box's own mobile library does the same through the platform.
type LocalDNS interface {
	// AnswersLocalDNS reports whether this platform answers "local" DNS.
	AnswersLocalDNS() bool
	// LocalDNSServers are the physical network's DNS servers, or none
	// while they are not known.
	LocalDNSServers() []netip.AddrPort
}

// errNoLocalDNS: the network's DNS servers are not known (yet).
var errNoLocalDNS = errors.New("local dns: the network's DNS servers are not known yet")

// localDNSTimeout bounds one exchange with one server.
const localDNSTimeout = 5 * time.Second

// localDNSWait is how long a lookup waits for the network's DNS servers
// when none are known yet: the core's first lookups (rule sets) can come
// before the app has reported the network.
var localDNSWait = 3 * time.Second

type localDNS struct {
	sbdns.TransportAdapter
	ctx     context.Context
	logger  log.ContextLogger
	servers LocalDNS

	once   sync.Once
	dialer N.Dialer
}

func newLocalDNS(ctx context.Context, logger log.ContextLogger, tag string, options option.LocalDNSServerOptions, servers LocalDNS) (adapter.DNSTransport, error) {
	return &localDNS{
		TransportAdapter: sbdns.NewTransportAdapterWithLocalOptions(C.DNSTypeLocal, tag, options),
		ctx:              ctx,
		logger:           logger,
		servers:          servers,
	}, nil
}

func (l *localDNS) Start(adapter.StartStage, *adapter.Scope) error { return nil }
func (l *localDNS) Close() error                                   { return nil }
func (l *localDNS) Reset()                                         {}

// dial is sing-box's default dialer once the box runs: it binds to the
// physical network and, on Android, keeps the socket out of the VPN
// (VpnService.protect through the platform).
func (l *localDNS) dial(ctx context.Context, network string, server netip.AddrPort) (net.Conn, error) {
	l.once.Do(func() {
		if d, err := dialer.NewDefault(l.ctx, option.DialerOptions{}); err == nil {
			l.dialer = d
		} else {
			l.dialer = N.SystemDialer
		}
	})
	return l.dialer.DialContext(ctx, network, M.SocksaddrFromNetIP(server))
}

// Exchange asks the network's DNS servers in turn: over UDP, and again
// over TCP when the answer was cut short.
func (l *localDNS) Exchange(ctx context.Context, msg *dns.Msg) (*dns.Msg, error) {
	servers, err := l.waitServers(ctx)
	if err != nil {
		return nil, err
	}
	var last error
	for _, s := range servers {
		r, err := l.exchange(ctx, N.NetworkUDP, s, msg)
		if err == nil && r.Truncated {
			r, err = l.exchange(ctx, N.NetworkTCP, s, msg)
		}
		if err == nil {
			return r, nil
		}
		last = err
	}
	return nil, last
}

// waitServers returns the network's DNS servers, waiting a little for
// them when none are known yet.
func (l *localDNS) waitServers(ctx context.Context) ([]netip.AddrPort, error) {
	deadline := time.Now().Add(localDNSWait)
	for {
		if s := l.servers.LocalDNSServers(); len(s) > 0 {
			return s, nil
		}
		if time.Now().After(deadline) {
			return nil, errNoLocalDNS
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (l *localDNS) exchange(ctx context.Context, network string, server netip.AddrPort, msg *dns.Msg) (*dns.Msg, error) {
	ctx, cancel := context.WithTimeout(ctx, localDNSTimeout)
	defer cancel()
	c, err := l.dial(ctx, network, server)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	if d, ok := ctx.Deadline(); ok {
		_ = c.SetDeadline(d)
	}
	if network == N.NetworkUDP {
		// One datagram each way. (dns.Conn would frame it as TCP: the
		// dialer's connection is not a net.PacketConn.)
		q, err := msg.Pack()
		if err != nil {
			return nil, err
		}
		if _, err := c.Write(q); err != nil {
			return nil, err
		}
		buf := make([]byte, dns.MaxMsgSize)
		for {
			n, err := c.Read(buf)
			if err != nil {
				return nil, err
			}
			r := new(dns.Msg)
			if r.Unpack(buf[:n]) == nil && r.Id == msg.Id {
				return r, nil
			}
		}
	}
	conn := &dns.Conn{Conn: c}
	if err := conn.WriteMsg(msg); err != nil {
		return nil, err
	}
	for {
		r, err := conn.ReadMsg()
		if err != nil {
			return nil, err
		}
		if r.Id == msg.Id {
			return r, nil
		}
	}
}

func (l *localDNS) ExchangeAsync(ctx context.Context, msg *dns.Msg, callback func(*dns.Msg, error)) {
	go func() { callback(l.Exchange(ctx, msg)) }()
}
