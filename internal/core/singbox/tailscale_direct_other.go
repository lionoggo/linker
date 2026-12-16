//go:build !darwin

package singbox

import (
	"context"
	"errors"
	"net"
	"net/netip"
)

func dialTailnet(context.Context, string, netip.AddrPort) (net.Conn, error) {
	return nil, errors.New("external Tailscale direct binding is currently supported on macOS only")
}

func listenTailnet(context.Context, netip.Addr) (net.PacketConn, error) {
	return nil, errors.New("external Tailscale direct binding is currently supported on macOS only")
}
