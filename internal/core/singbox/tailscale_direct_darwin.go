package singbox

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"syscall"

	"golang.org/x/sys/unix"
)

func tailnetSocketControl(ctx context.Context, target netip.Addr, raw syscall.RawConn) (err error) {
	defer func() {
		if err != nil && ctx.Err() == nil {
			tailscaleResolvers.invalidate()
		}
	}()
	iface, err := findTailscaleDNSInterface(ctx)
	if err != nil {
		return fmt.Errorf("verify Tailscale tunnel: %w", err)
	}
	targetInterface, err := tailscaleRouteInterface(ctx, target)
	if err != nil {
		return fmt.Errorf("observe tailnet destination route: %w", err)
	}
	if targetInterface.Index != iface.Index || targetInterface.Name != iface.Name {
		return errors.New("tailnet destination route differs from the verified Tailscale interface")
	}
	var bindErr error
	if err := raw.Control(func(fd uintptr) {
		if target.Is6() {
			bindErr = unix.SetsockoptInt(int(fd), unix.IPPROTO_IPV6, unix.IPV6_BOUND_IF, iface.Index)
		} else {
			bindErr = unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_BOUND_IF, iface.Index)
		}
	}); err != nil {
		return fmt.Errorf("access socket for Tailscale binding: %w", err)
	}
	if bindErr != nil {
		return fmt.Errorf("bind socket to Tailscale interface: %w", bindErr)
	}
	return nil
}

func dialTailnet(ctx context.Context, network string, target netip.AddrPort) (net.Conn, error) {
	d := net.Dialer{ControlContext: func(ctx context.Context, _, _ string, raw syscall.RawConn) error {
		return tailnetSocketControl(ctx, target.Addr(), raw)
	}}
	family := "4"
	if target.Addr().Is6() {
		family = "6"
	}
	conn, err := d.DialContext(ctx, network+family, target.String())
	if err != nil && ctx.Err() == nil {
		tailscaleResolvers.invalidate()
	}
	return conn, err
}

func listenTailnet(ctx context.Context, target netip.Addr) (net.PacketConn, error) {
	l := net.ListenConfig{Control: func(_, _ string, raw syscall.RawConn) error {
		return tailnetSocketControl(ctx, target, raw)
	}}
	network, address := "udp4", "0.0.0.0:0"
	if target.Is6() {
		network, address = "udp6", "[::]:0"
	}
	conn, err := l.ListenPacket(ctx, network, address)
	if err != nil && ctx.Err() == nil {
		tailscaleResolvers.invalidate()
	}
	return conn, err
}
