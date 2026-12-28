package singbox

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	M "github.com/sagernet/sing/common/metadata"

	"github.com/chenhg5/linker/internal/core"
)

var (
	_ core.Fetcher    = (*Core)(nil)
	_ core.Downloader = (*Core)(nil)
)

// get starts a GET through the named outbound.
func (c *Core) get(ctx context.Context, outbound, url string) (*http.Response, error) {
	b, err := c.running()
	if err != nil {
		return nil, err
	}
	ob, ok := b.Outbound().Outbound(outbound)
	if !ok {
		return nil, fmt.Errorf("outbound %q not found", outbound)
	}
	c.mu.Lock()
	boxCtx := c.ctx
	c.mu.Unlock()
	client := &http.Client{Transport: &http.Transport{
		// net/http goes on dialing after its request is over: the dial is
		// tied to the request and the box again.
		DialContext: func(_ context.Context, network, addr string) (net.Conn, error) {
			return tiedDial(ctx, boxCtx, func(ctx context.Context) (net.Conn, error) {
				return ob.DialContext(ctx, network, M.ParseSocksaddr(addr))
			})
		},
		// A handshake that fails inside the outbound can block for good
		// (gRPC does), holding the whole box.
		TLSHandshakeTimeout: 10 * time.Second,
		DisableKeepAlives:   true,
	}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Linker")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("HTTP %s", resp.Status)
	}
	return resp, nil
}

// tiedDial dials with a context that ends with the request or with the box,
// until the connection is there. Without it a dial outlives both: closing a
// WireGuard box then waits for connections opened on its closed tunnel, two
// minutes each. The context of a dial that succeeded is never canceled:
// some outbounds keep a session on it that other connections share.
func tiedDial(request, box context.Context, dial func(context.Context) (net.Conn, error)) (net.Conn, error) {
	ctx, cancel := context.WithCancel(context.WithoutCancel(request))
	stopRequest := context.AfterFunc(request, cancel)
	stopBox := context.AfterFunc(box, cancel)
	conn, err := dial(ctx)
	stopRequest()
	stopBox()
	if err != nil {
		cancel()
	}
	return conn, err
}

// Fetch implements core.Fetcher: a GET through the named outbound, the
// body capped at 64 KB.
func (c *Core) Fetch(ctx context.Context, outbound, url string) ([]byte, error) {
	resp, err := c.get(ctx, outbound, url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(io.LimitReader(resp.Body, 64<<10))
}

// Download implements core.Downloader. The clock starts when the response
// headers arrive, so connection setup (latency) is not counted as speed.
func (c *Core) Download(ctx context.Context, outbound, url string, max int64) (int64, time.Duration, error) {
	resp, err := c.get(ctx, outbound, url)
	if err != nil {
		return 0, 0, err
	}
	defer resp.Body.Close()
	start := time.Now()
	n, err := io.Copy(io.Discard, io.LimitReader(resp.Body, max))
	took := time.Since(start)
	if n > 0 && (err == nil || ctx.Err() != nil) {
		return n, took, nil // a partial body within the deadline still measures speed
	}
	return n, took, err
}
