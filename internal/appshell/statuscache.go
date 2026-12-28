package appshell

import (
	"sync"
	"time"
)

// HelperStatusTTL is how long the bundled Helper's SMAppService state is
// reused. Every read is answered by macOS's backgroundtaskmanagementd, and
// the status is read at least once a second (the menu bar, an open
// window): asking each time kept that daemon at 40% CPU while Linker ran
// (V2EX #229). A change made in System Settings shows within this time.
const HelperStatusTTL = 15 * time.Second

// CachedStatus returns read, asked at most once per ttl; callers in
// between get the last answer. Forget makes the next call ask again
// (after registering, or opening System Settings to approve).
type CachedStatus struct {
	read func() string
	ttl  time.Duration
	now  func() time.Time

	mu   sync.Mutex
	at   time.Time
	last string
	ok   bool
}

// NewCachedStatus caches read for ttl.
func NewCachedStatus(read func() string, ttl time.Duration) *CachedStatus {
	return &CachedStatus{read: read, ttl: ttl, now: time.Now}
}

// Status is the last answer if it is younger than ttl, else a new one.
func (c *CachedStatus) Status() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if t := c.now(); !c.ok || t.Sub(c.at) >= c.ttl || t.Before(c.at) {
		c.last, c.at, c.ok = c.read(), t, true
	}
	return c.last
}

// Forget drops the cached answer.
func (c *CachedStatus) Forget() {
	c.mu.Lock()
	c.ok = false
	c.mu.Unlock()
}
