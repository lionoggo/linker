package singbox

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sync/singleflight"
	"golang.org/x/sys/unix"

	"github.com/chenhg5/linker/internal/netaudit"
)

// Only scoped resolver observations are shared. Route, interface flags and
// interface addresses are still checked for every new socket.
type scopedResolverCache struct {
	mu         sync.Mutex
	generation uint64
	key        string
	until      time.Time
	resolvers  []netaudit.Resolver
	group      singleflight.Group
}

var tailscaleResolvers scopedResolverCache

func (c *scopedResolverCache) invalidate() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.generation++
	c.key, c.until, c.resolvers = "", time.Time{}, nil
}

func (c *scopedResolverCache) get(ctx context.Context, key string, read func(context.Context) ([]netaudit.Resolver, error)) ([]netaudit.Resolver, error) {
	c.mu.Lock()
	if c.key != key {
		c.generation++
		c.key, c.until, c.resolvers = key, time.Time{}, nil
	}
	if time.Now().Before(c.until) {
		resolvers := c.resolvers
		c.mu.Unlock()
		return resolvers, nil
	}
	gen := c.generation
	c.mu.Unlock()
	result := c.group.DoChan(strconv.FormatUint(gen, 10), func() (any, error) {
		c.mu.Lock()
		if c.generation == gen && time.Now().Before(c.until) {
			resolvers := c.resolvers
			c.mu.Unlock()
			return resolvers, nil
		}
		c.mu.Unlock()
		// A single cancelled caller must not cancel the shared observation.
		probe, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()
		resolvers, err := read(probe)
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.generation != gen {
			return nil, errors.New("Tailscale interface changed during DNS discovery")
		}
		if err != nil {
			c.until, c.resolvers = time.Time{}, nil
			return nil, err
		}
		c.until, c.resolvers = time.Now().Add(500*time.Millisecond), resolvers
		return resolvers, nil
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-result:
		if r.Err != nil {
			return nil, r.Err
		}
		return r.Val.([]netaudit.Resolver), nil
	}
}

func tailscaleObservation(ctx context.Context, path string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	b, err := exec.CommandContext(ctx, path, args...).Output()
	if err != nil {
		return nil, errors.New("Tailscale interface observation unavailable")
	}
	return b, nil
}

func findTailscaleDNSInterface(ctx context.Context) (_ *net.Interface, err error) {
	defer func() {
		if err != nil && ctx.Err() == nil {
			tailscaleResolvers.invalidate()
		}
	}()
	iface, err := tailscaleRouteInterface(ctx, netip.MustParseAddr("100.100.100.100"))
	if err != nil {
		return nil, err
	}
	addresses, err := iface.Addrs()
	if err != nil {
		return nil, errors.New("Tailscale interface addresses unavailable")
	}
	var prefixes []netip.Prefix
	for _, address := range addresses {
		if p, err := netip.ParsePrefix(address.String()); err == nil {
			prefixes = append(prefixes, p)
		}
	}
	if err := validateTailscaleDNSInterface(iface.Name, *iface, prefixes, nil); err != nil {
		return nil, err
	}
	key := fmt.Sprint(iface.Index, ":", iface.Name, ":", prefixes)
	resolvers, err := tailscaleResolvers.get(ctx, key, func(ctx context.Context) ([]netaudit.Resolver, error) {
		b, err := tailscaleObservation(ctx, "/usr/sbin/scutil", "--dns")
		if err != nil {
			return nil, err
		}
		return netaudit.ParseResolvers(string(b)), nil
	})
	if err != nil {
		return nil, err
	}
	if err := validateTailscaleDNSInterface(iface.Name, *iface, prefixes, resolvers); err != nil {
		return nil, err
	}
	return iface, nil
}

func dialTailscaleDNS(ctx context.Context, network, address string) (net.Conn, error) {
	conn, err := dialTailscaleDNSWith(ctx, network, address, findTailscaleDNSInterface)
	if err != nil && ctx.Err() == nil {
		tailscaleResolvers.invalidate()
	}
	return conn, err
}

func dialTailscaleDNSWith(ctx context.Context, network, address string, discover func(context.Context) (*net.Interface, error)) (net.Conn, error) {
	d := net.Dialer{ControlContext: func(ctx context.Context, _ string, _ string, raw syscall.RawConn) error {
		// Discovery happens inside socket creation, immediately before binding.
		iface, err := discover(ctx)
		if err != nil {
			return err
		}
		var bindErr error
		if err := raw.Control(func(fd uintptr) {
			bindErr = unix.SetsockoptInt(int(fd), unix.IPPROTO_IP, unix.IP_BOUND_IF, iface.Index)
		}); err != nil {
			return err
		}
		return bindErr
	}}
	return d.DialContext(ctx, network+"4", address)
}
