package daemon

import (
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/core"
)

// dnsCore reports a direct DNS server with fallbacks, healthy or not.
type dnsCore struct {
	fakeCore
	h     core.DNSHealth
	calls int
}

func (c *dnsCore) DNSHealth() (core.DNSHealth, error) { c.calls++; return c.h, nil }

// Status.DirectDNS: absent without a fallback server; failing when the
// network's DNS server stopped answering (#290); the core is asked at most
// every few seconds.
func TestStatusDirectDNS(t *testing.T) {
	on := true
	c := &dnsCore{fakeCore: fakeCore{on: &on}}
	s, err := New(Config{Home: t.TempDir(), Core: c, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	if d := s.Status().DirectDNS; d != nil {
		t.Fatalf("no fallback: %+v", d)
	}
	since := time.Now().Add(-time.Minute)
	c.h = core.DNSHealth{Fallback: true, Failing: true, Since: since, FallbackAnswers: 7}
	s.dnsAt = time.Time{} // past the cache
	d := s.Status().DirectDNS
	if d == nil || !d.Failing || !d.Since.Equal(since) || d.FallbackAnswers != 7 || len(d.Fallbacks) != 2 {
		t.Fatalf("failing: %+v", d)
	}
	calls := c.calls
	s.Status()
	s.Status()
	if c.calls != calls {
		t.Fatalf("asked the core %d more times within the cache", c.calls-calls)
	}
	on = false
	if d := s.Status().DirectDNS; d != nil {
		t.Fatalf("off: %+v", d)
	}
}
