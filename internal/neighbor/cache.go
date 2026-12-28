package neighbor

import (
	"net"
	"net/netip"
	"sync"
	"time"
)

const cacheTTL = time.Second

// A single reader refreshes an immutable snapshot. Failures are cached as
// failures for the short TTL, never as the previous successful identity.
type cache struct {
	mu                sync.Mutex
	read              func() ([]Entry, error)
	local             func() (map[netip.Addr]bool, error)
	now               func() time.Time
	until, localUntil time.Time
	rows              map[netip.Addr]string
	locals            map[netip.Addr]bool
	err, localErr     error
}

var systemCache = cache{read: Read, local: ownAddresses, now: time.Now}

func ownAddresses() (map[netip.Addr]bool, error) {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil, err
	}
	out := map[netip.Addr]bool{}
	for _, raw := range addrs {
		if p, err := netip.ParsePrefix(raw.String()); err == nil {
			out[p.Addr().Unmap().WithZone("")] = true
		}
	}
	return out, nil
}

func (c *cache) snapshotLocked(now time.Time, force bool) (map[netip.Addr]string, error) {
	if force || !now.Before(c.until) {
		rows, err := c.read()
		c.rows, c.err, c.until = nil, err, now.Add(cacheTTL)
		if err == nil {
			c.rows = Index(rows)
		}
	}
	return c.rows, c.err
}

func (c *cache) snapshot(force bool) (map[netip.Addr]string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.snapshotLocked(c.now(), force)
}

func (c *cache) lookup(ip netip.Addr) (string, bool) {
	if !ip.IsValid() || !ip.IsGlobalUnicast() || ip.IsLoopback() {
		return "", false
	}
	ip = ip.Unmap().WithZone("")
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if !now.Before(c.localUntil) {
		c.locals, c.localErr = c.local()
		c.localUntil = now.Add(cacheTTL)
	}
	if c.localErr != nil || c.locals[ip] {
		return "", false
	}
	rows, err := c.snapshotLocked(now, false)
	if err != nil {
		return "", false
	}
	mac, ok := rows[ip]
	return mac, ok
}

// Snapshot returns a read-only snapshot, shared for at most one second.
func Snapshot() (map[netip.Addr]string, error) { return systemCache.snapshot(false) }

// FreshSnapshot bypasses the TTL for an explicit IP-rule binding confirmation.
// It uses the same lock, so it never overlaps another OS table read.
func FreshSnapshot() (map[netip.Addr]string, error) { return systemCache.snapshot(true) }

func Lookup(ip netip.Addr) (string, bool) { return systemCache.lookup(ip) }
