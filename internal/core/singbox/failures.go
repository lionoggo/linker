package singbox

import (
	"context"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"strings"
	"sync"
	"syscall"

	"github.com/gofrs/uuid/v5"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/common/trafficcontrol"
	C "github.com/sagernet/sing-box/constant"
	"github.com/sagernet/sing-tun"
	"github.com/sagernet/sing/common"
	N "github.com/sagernet/sing/common/network"

	"github.com/chenhg5/linker/internal/core"
)

// sing-box's connection tracker keeps no reason when a connection fails,
// and for direct connections to a name only the name: it resolves when it
// dials. noteTracker is a second tracker, after it, that hears both from
// sing-box's handshake reports (N.CloseOnHandshakeFailure and
// N.ReportConnHandshakeSuccess) and notes them by the first tracker's id.
// It passes every report on unchanged, so inbounds still answer a failure
// as before (HTTP 502, a SOCKS reply).

// notesLimit is how many connections' notes are kept; past it the oldest
// go. The connection list itself keeps 1000 closed ones.
const notesLimit = 4096

type connNote struct {
	reason string // core.ReasonConn*
	node   string // the outbound that failed (the chain's last hop)
	destIP string // the address a direct connection reached
	// process is the app's path, looked up after routing (ownerLookup)
	// when sing-box did not look it up first.
	process string
}

type connNotes struct {
	mu    sync.Mutex
	m     map[uuid.UUID]connNote
	order []uuid.UUID
}

func newConnNotes() *connNotes { return &connNotes{m: map[uuid.UUID]connNote{}} }

func (n *connNotes) update(id uuid.UUID, f func(*connNote)) {
	n.mu.Lock()
	defer n.mu.Unlock()
	v, ok := n.m[id]
	f(&v)
	n.m[id] = v
	if !ok {
		n.order = append(n.order, id)
		if over := len(n.order) - notesLimit; over > 0 {
			for _, old := range n.order[:over] {
				delete(n.m, old)
			}
			n.order = append([]uuid.UUID(nil), n.order[over:]...)
		}
	}
}

func (n *connNotes) get(id uuid.UUID) (connNote, bool) {
	if n == nil {
		return connNote{}, false
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	v, ok := n.m[id]
	return v, ok
}

// apply adds what was noted about c's connection to it.
func (n *connNotes) apply(c *core.Connection, id uuid.UUID) {
	v, ok := n.get(id)
	if !ok {
		return
	}
	if v.reason != "" {
		c.ErrorCode = v.reason
		// Only the reason and the node: never an address or a secret.
		c.Error = core.ConnFailureText(v.node, v.reason)
	}
	if c.DestIP == "" && v.destIP != "" {
		c.DestIP = v.destIP
	}
	if c.Process == "" && v.process != "" {
		c.Process = v.process
	}
}

type noteTracker struct {
	notes *connNotes
	owner *ownerLookup // nil: no app lookup after routing
	// open reports whether a connection is still open (the first
	// tracker's list), so a lookup can skip one that closed meanwhile.
	open func(uuid.UUID) bool
}

// lookOwner queues the lookup of the app behind connection id, when
// sing-box routed it without looking (ownerLookup).
func (t *noteTracker) lookOwner(id uuid.UUID, md adapter.InboundContext) {
	var open func() bool
	if t.open != nil {
		open = func() bool { return t.open(id) }
	}
	t.owner.later(md, open, func(path string) {
		t.notes.update(id, func(n *connNote) { n.process = path })
	})
}

var _ adapter.ConnectionTracker = (*noteTracker)(nil)

func (t *noteTracker) RoutedConnection(_ context.Context, conn net.Conn, md adapter.InboundContext, _ adapter.Rule, _ adapter.Outbound) net.Conn {
	id, ok := trackerID(conn)
	if !ok {
		return conn
	}
	t.lookOwner(id, md)
	return &noteConn{Conn: conn, notes: t.notes, id: id, node: lastHop(md), direct: isDirect(md)}
}

func (t *noteTracker) RoutedPacketConnection(_ context.Context, conn N.PacketConn, md adapter.InboundContext, _ adapter.Rule, _ adapter.Outbound) N.PacketConn {
	id, ok := trackerID(conn)
	if !ok {
		return conn
	}
	typ := lastHopType(md)
	if typ == C.TypeDirect && len(md.DestinationAddresses) > 0 {
		// Plain DIRECT's unconnected UDP socket does not report the
		// selected address to the handshake hook. Preserve the old hint.
		ip := md.DestinationAddresses[0].String()
		t.notes.update(id, func(v *connNote) { v.destIP = ip })
	}
	t.lookOwner(id, md)
	return &notePacketConn{PacketConn: conn, notes: t.notes, id: id, node: lastHop(md), direct: typ == core.TypeTailscaleDirect}
}

// TUN flows that are forwarded without a connection have nothing to note.
func (t *noteTracker) RoutedFlow(context.Context, adapter.InboundContext, adapter.Rule, adapter.Outbound) tun.FlowTracker {
	return nil
}

// trackerID finds the first tracker's record under conn.
func trackerID(conn any) (uuid.UUID, bool) {
	tr, ok := common.Cast[trafficcontrol.Tracker](conn)
	if !ok {
		return uuid.UUID{}, false
	}
	return tr.Metadata().ID, true
}

func lastHop(md adapter.InboundContext) string {
	if len(md.OutboundChain) == 0 {
		return ""
	}
	return md.OutboundChain[len(md.OutboundChain)-1].Tag()
}

func lastHopType(md adapter.InboundContext) string {
	if len(md.OutboundChain) == 0 {
		return ""
	}
	return md.OutboundChain[len(md.OutboundChain)-1].Type()
}

func isDirect(md adapter.InboundContext) bool {
	typ := lastHopType(md)
	return typ == C.TypeDirect || typ == core.TypeTailscaleDirect
}

type noteConn struct {
	net.Conn
	notes  *connNotes
	id     uuid.UUID
	node   string
	direct bool
}

func (c *noteConn) HandshakeFailure(err error) error {
	reason := connReason(err)
	c.notes.update(c.id, func(v *connNote) { v.reason, v.node = reason, c.node })
	return N.ReportHandshakeFailure(c.Conn, err)
}

func (c *noteConn) ConnHandshakeSuccess(remote net.Conn) error {
	if c.direct && remote != nil {
		if a, ok := remote.RemoteAddr().(*net.TCPAddr); ok && a.IP != nil {
			ip := a.AddrPort().Addr().Unmap().String()
			c.notes.update(c.id, func(v *connNote) { v.destIP = ip })
		}
	}
	return N.ReportConnHandshakeSuccess(c.Conn, remote)
}

func (c *noteConn) Upstream() any           { return c.Conn }
func (c *noteConn) ReaderReplaceable() bool { return true }
func (c *noteConn) WriterReplaceable() bool { return true }

type notePacketConn struct {
	N.PacketConn
	notes  *connNotes
	id     uuid.UUID
	node   string
	direct bool
}

func (c *notePacketConn) HandshakeFailure(err error) error {
	reason := connReason(err)
	c.notes.update(c.id, func(v *connNote) { v.reason, v.node = reason, c.node })
	return N.ReportHandshakeFailure(c.PacketConn, err)
}

func (c *notePacketConn) PacketConnHandshakeSuccess(conn net.PacketConn) error {
	if c.direct && conn != nil {
		var ip netip.Addr
		if selected, ok := common.Cast[interface{ DestinationAddr() netip.Addr }](conn); ok {
			ip = selected.DestinationAddr().Unmap()
		} else if hinted, ok := common.Cast[interface{ DestinationHint() netip.Addr }](conn); ok {
			ip = hinted.DestinationHint().Unmap()
		} else if remote, ok := common.Cast[interface{ RemoteAddr() net.Addr }](conn); ok {
			if a, ok := remote.RemoteAddr().(*net.UDPAddr); ok && a != nil {
				ip = a.AddrPort().Addr().Unmap()
			}
		}
		if ip.IsValid() {
			c.notes.update(c.id, func(v *connNote) { v.destIP = ip.String() })
		}
	}
	return N.ReportPacketConnHandshakeSuccess(c.PacketConn, conn)
}

func (c *notePacketConn) Upstream() any           { return c.PacketConn }
func (c *notePacketConn) ReaderReplaceable() bool { return true }
func (c *notePacketConn) WriterReplaceable() bool { return true }

// connReason says what kind of failure err is (core.ReasonConn*): by the
// error's type where Go gives one, else by the text the core wrote.
func connReason(err error) string {
	var dnsErr *net.DNSError
	var unknownAuthority x509.UnknownAuthorityError
	var hostname x509.HostnameError
	var invalid x509.CertificateInvalidError
	switch {
	case errors.As(err, &dnsErr) && !dnsErr.IsTimeout:
		return core.ReasonConnDNS
	case errors.Is(err, syscall.ECONNREFUSED):
		return core.ReasonConnRefused
	case errors.Is(err, os.ErrDeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) || timeoutError(err):
		return core.ReasonConnTimeout
	case errors.As(err, &unknownAuthority) || errors.As(err, &hostname) || errors.As(err, &invalid):
		return core.ReasonConnTLS
	case errors.Is(err, syscall.ENETUNREACH) || errors.Is(err, syscall.EHOSTUNREACH):
		return core.ReasonConnUnreachable
	case errors.Is(err, syscall.ECONNRESET) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed):
		return core.ReasonConnClosed
	}
	m := strings.ToLower(err.Error())
	has := func(subs ...string) bool {
		for _, s := range subs {
			if strings.Contains(m, s) {
				return true
			}
		}
		return false
	}
	switch {
	case has("no such host", "lookup ", "server misbehaving"):
		return core.ReasonConnDNS
	case has("connection refused", "actively refused"):
		return core.ReasonConnRefused
	case has("deadline exceeded", "timeout", "timed out"):
		return core.ReasonConnTimeout
	case has("tls:", "x509", "certificate", "handshake"):
		return core.ReasonConnTLS
	case has("network is unreachable", "no route to host", "host is unreachable"):
		return core.ReasonConnUnreachable
	case has("eof", "connection reset", "broken pipe", "forcibly closed", "closed"):
		return core.ReasonConnClosed
	}
	return core.ReasonConnFailed
}

func timeoutError(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}
