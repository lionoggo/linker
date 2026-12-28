//go:build !with_xhttp

package singbox

import (
	"context"
	"errors"
	"net"

	"github.com/chenhg5/linker/internal/core"
	"github.com/sagernet/sing-box/adapter"
	"github.com/sagernet/sing-box/adapter/outbound"
	"github.com/sagernet/sing-box/log"
	M "github.com/sagernet/sing/common/metadata"
	N "github.com/sagernet/sing/common/network"
)

var errNoXHTTP = errors.New("this build of Linker has no XHTTP support (built without the with_xhttp tag)")

// registerXHTTP registers a linker-xhttp outbound that refuses every
// connection: the config still loads, and the other lines work.
func registerXHTTP(registry *outbound.Registry) {
	outbound.Register[xhttpOptions](registry, core.TypeXHTTP,
		func(_ context.Context, _ adapter.Router, _ log.ContextLogger, tag string, opt xhttpOptions) (adapter.Outbound, error) {
			return &noXHTTP{Adapter: outbound.NewAdapterWithDialerOptions(core.TypeXHTTP, tag, []string{N.NetworkTCP, N.NetworkUDP}, opt.DialerOptions)}, nil
		})
}

type noXHTTP struct{ outbound.Adapter }

func (*noXHTTP) DialContext(context.Context, string, M.Socksaddr) (net.Conn, error) {
	return nil, errNoXHTTP
}

func (*noXHTTP) ListenPacket(context.Context, M.Socksaddr) (net.PacketConn, error) {
	return nil, errNoXHTTP
}
