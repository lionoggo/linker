//go:build !darwin

package singbox

import (
	"context"
	"errors"
	"net"
)

func dialTailscaleDNS(context.Context, string, string) (net.Conn, error) {
	return nil, errors.New("external Tailscale DNS interface binding is currently supported on macOS only")
}
