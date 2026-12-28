package daemon

import (
	"sync"
	"time"

	"github.com/chenhg5/linker/internal/core"
)

// connSpeed keeps a live upload and download speed for each open
// connection: the change in its byte counters between samples, smoothed
// with an exponential moving average over about three samples
// (speedAlpha), so a list refreshed every second or two does not jump.
// sampleUsage feeds it every two seconds; a connection that is no longer
// open is forgotten, so closed connections have no speed.
type connSpeed struct {
	mu    sync.Mutex
	conns map[string]*speedEntry
}

type speedEntry struct {
	up, down     int64     // byte counters at the last sample
	at           time.Time // when they were read
	upBps, dnBps float64   // smoothed bytes per second
	rated        bool      // has a speed (seen at least twice, or since its start)
}

const (
	// speedAlpha weighs the newest sample: 2/(N+1) for N = 3 samples.
	speedAlpha = 0.5
	// speedMinGap: samples closer than this (a list refresh right after
	// the regular sample) do not move the average; their tiny time span
	// would make one burst look like a spike.
	speedMinGap = 500 * time.Millisecond
)

// observe records the counters of the connections open now, and forgets
// the ones that are not.
func (c *connSpeed) observe(open []core.Connection, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conns == nil {
		c.conns = map[string]*speedEntry{}
	}
	seen := make(map[string]bool, len(open))
	for _, k := range open {
		seen[k.ID] = true
		e := c.conns[k.ID]
		if e == nil {
			// First seen: the bytes so far over the time since it started,
			// when the core says when that was.
			e = &speedEntry{at: now}
			if !k.Start.IsZero() && now.Sub(k.Start) >= speedMinGap {
				dt := now.Sub(k.Start).Seconds()
				e.upBps, e.dnBps, e.rated = float64(k.Upload)/dt, float64(k.Download)/dt, true
			}
			e.up, e.down = k.Upload, k.Download
			c.conns[k.ID] = e
			continue
		}
		dt := now.Sub(e.at)
		if dt < speedMinGap {
			continue
		}
		up := float64(max(k.Upload-e.up, 0)) / dt.Seconds()
		dn := float64(max(k.Download-e.down, 0)) / dt.Seconds()
		if e.rated {
			up = speedAlpha*up + (1-speedAlpha)*e.upBps
			dn = speedAlpha*dn + (1-speedAlpha)*e.dnBps
		}
		e.upBps, e.dnBps, e.rated = up, dn, true
		e.up, e.down, e.at = k.Upload, k.Download, now
	}
	for id := range c.conns {
		if !seen[id] {
			delete(c.conns, id)
		}
	}
}

// forgetAll drops every speed (the core stopped).
func (c *connSpeed) forgetAll() {
	c.mu.Lock()
	c.conns = nil
	c.mu.Unlock()
}

// of is a connection's smoothed speed in bytes per second, rounded; ok is
// false when it has none yet (or it is not open).
func (c *connSpeed) of(id string) (up, down int64, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e := c.conns[id]
	if e == nil || !e.rated {
		return 0, 0, false
	}
	return int64(e.upBps + 0.5), int64(e.dnBps + 0.5), true
}
