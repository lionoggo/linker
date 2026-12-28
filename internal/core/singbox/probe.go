package singbox

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"

	M "github.com/sagernet/sing/common/metadata"

	"github.com/chenhg5/linker/internal/core"
)

var _ core.Prober = (*Core)(nil)

// probeHook lets tests reach a local TLS server: the address a probe
// dials is mapped (example.com:443 to the test server) and the server's
// certificate is trusted. Production cores have none; what a probe may
// ask for (core.ValidateProbe) is checked the same either way.
type probeHook struct {
	dialAddr func(addr string) string
	tls      *tls.Config
}

// Probe implements core.Prober: one request through the named outbound
// (core.HTTPProbe), dialled directly on it: not through the person's
// rules and not on their connections.
func (c *Core) Probe(ctx context.Context, outbound string, req core.ProbeRequest) (core.ProbeResponse, error) {
	var out core.ProbeResponse
	if err := core.ValidateProbe(req); err != nil {
		return out, err
	}
	b, err := c.running()
	if err != nil {
		return out, err
	}
	ob, ok := b.Outbound().Outbound(outbound)
	if !ok {
		return out, fmt.Errorf("outbound %q not found", outbound)
	}
	hook := c.probeTest
	c.mu.Lock()
	boxCtx := c.ctx
	c.mu.Unlock()
	dial := func(ctx context.Context, network, addr string) (net.Conn, error) {
		if hook != nil && hook.dialAddr != nil {
			addr = hook.dialAddr(addr)
		}
		return tiedDial(ctx, boxCtx, func(ctx context.Context) (net.Conn, error) {
			return ob.DialContext(ctx, network, M.ParseSocksaddr(addr))
		})
	}
	var tlsConf *tls.Config
	if hook != nil {
		tlsConf = hook.tls
	}
	return core.HTTPProbe(ctx, dial, tlsConf, req)
}
