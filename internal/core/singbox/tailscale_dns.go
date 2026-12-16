package singbox

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/miekg/dns"
	"github.com/sagernet/sing-box/adapter"
	boxdns "github.com/sagernet/sing-box/dns"
	"github.com/sagernet/sing-box/log"

	"github.com/chenhg5/linker/internal/compile"
)

type tailscaleDNSOptions struct {
	Server     string `json:"server"`
	ServerPort uint16 `json:"server_port,omitempty"`
	Network    string `json:"network"`
}

// tailscaleDNS serves the external client's resolver, not an embedded tailnet.
// Each exchange has fresh bound connections so a reconnect never needs a core
// restart. Discovery or binding failure has no default-interface fallback.
type tailscaleDNS struct {
	boxdns.TransportAdapter
	address string
	network string
	dial    func(context.Context, string, string) (net.Conn, error)

	mu     sync.Mutex
	closed bool
	next   uint64
	active map[uint64]context.CancelFunc
}

var _ adapter.DNSTransport = (*tailscaleDNS)(nil)

func newTailscaleDNS(_ context.Context, _ log.ContextLogger, tag string, o tailscaleDNSOptions) (adapter.DNSTransport, error) {
	if o.Server != "100.100.100.100" || (o.Network != "udp" && o.Network != "tcp") {
		return nil, errors.New("external Tailscale DNS requires UDP or TCP Quad100")
	}
	if o.ServerPort == 0 {
		o.ServerPort = 53
	}
	return &tailscaleDNS{
		TransportAdapter: boxdns.NewTransportAdapter(compile.TypeTailscaleDNS, tag, nil),
		address:          net.JoinHostPort(o.Server, strconv.Itoa(int(o.ServerPort))),
		network:          o.Network,
		dial:             dialTailscaleDNS,
		active:           make(map[uint64]context.CancelFunc),
	}, nil
}

func (t *tailscaleDNS) Start(stage adapter.StartStage, scope *adapter.Scope) error {
	if stage == adapter.StartStateStart {
		scope.Add(t.Close)
	}
	return nil
}

func (t *tailscaleDNS) Reset() {
	t.mu.Lock()
	defer t.mu.Unlock()
	for id, cancel := range t.active {
		cancel()
		delete(t.active, id)
	}
}

func (t *tailscaleDNS) Close() error {
	t.mu.Lock()
	t.closed = true
	for id, cancel := range t.active {
		cancel()
		delete(t.active, id)
	}
	t.mu.Unlock()
	return nil
}

func (t *tailscaleDNS) Exchange(ctx context.Context, q *dns.Msg) (*dns.Msg, error) {
	if q == nil || len(q.Question) != 1 || q.Response {
		return nil, errors.New("external Tailscale DNS requires one query question")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		cancel()
		return nil, net.ErrClosed
	}
	t.next++
	id := t.next
	t.active[id] = cancel
	t.mu.Unlock()
	defer func() {
		cancel()
		t.mu.Lock()
		delete(t.active, id)
		t.mu.Unlock()
	}()

	r, err := t.exchange(ctx, t.network, q)
	if err == nil && r.Truncated && t.network == "udp" {
		// Fresh discovery and binding are required for the TCP retry too.
		r, err = t.exchange(ctx, "tcp", q)
	}
	if err == nil && r.Truncated {
		err = errors.New("truncated final DNS response")
	}
	if err != nil {
		// Keep query names and server response contents out of diagnostics.
		return nil, fmt.Errorf("external Tailscale DNS: %w", err)
	}
	return r, nil
}

func (t *tailscaleDNS) exchange(ctx context.Context, network string, q *dns.Msg) (*dns.Msg, error) {
	conn, err := t.dial(ctx, network, t.address)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	client := dns.Client{Net: network, Timeout: 5 * time.Second, UDPSize: 4096}
	r, _, err := client.ExchangeWithConnContext(ctx, q, &dns.Conn{Conn: conn})
	if err != nil {
		return nil, err
	}
	if !r.Response || r.Id != q.Id || r.Opcode != q.Opcode || len(r.Question) != 1 ||
		!strings.EqualFold(r.Question[0].Name, q.Question[0].Name) ||
		r.Question[0].Qtype != q.Question[0].Qtype || r.Question[0].Qclass != q.Question[0].Qclass {
		return nil, errors.New("invalid DNS response")
	}
	return r, nil
}

func (t *tailscaleDNS) ExchangeAsync(ctx context.Context, q *dns.Msg, callback func(*dns.Msg, error)) {
	go func() {
		r, err := t.Exchange(ctx, q)
		callback(r, err)
	}()
}
