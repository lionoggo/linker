package singbox

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chenhg5/linker/internal/core"
	"github.com/miekg/dns"
	"github.com/sagernet/sing-box/adapter"
	boxdns "github.com/sagernet/sing-box/dns"
	"github.com/sagernet/sing-box/log"
	"github.com/sagernet/sing/common/json/badoption"
	"github.com/sagernet/sing/service"
)

// dnsFallbackOptions configure a linker-dns-fallback DNS server: Servers
// are other DNS servers' tags, the first one first.
type dnsFallbackOptions struct {
	Servers []string           `json:"servers"`
	Delay   badoption.Duration `json:"delay,omitempty"`
}

// dnsFallbackDelay: how long the first server has before the others are
// asked too. A DNS server on the local network answers in a few
// milliseconds; one that has stopped answering never does.
const dnsFallbackDelay = 400 * time.Millisecond

// dnsFallbackFailing: this many lookups in a row that the first server did
// not answer (in time, or at all) make it "failing", until it answers one.
const dnsFallbackFailing = 3

// While the first server is failing, lookups go to the other servers at
// once (no head start to wait out: a page load expiring dozens of cached
// names would wait the delay for each), and the first server is asked in
// the background, at most one probe at a time and one every
// dnsProbeEvery, each with dnsProbeTimeout; its first answer ends
// "failing" (suggested in #290).
var (
	dnsProbeEvery   = 5 * time.Second
	dnsProbeTimeout = 3 * time.Second
)

// dnsFallback asks its first server (in enhanced mode, the DNS server the
// network hands out by DHCP) and, when that has not answered within the
// delay or has failed, its other servers as well, in parallel; the first
// good answer wins. A router whose DNS server has stopped answering then
// costs each lookup the delay, not the seconds of a DNS timeout (#290).
type dnsFallback struct {
	boxdns.TransportAdapter
	ctx    context.Context
	logger log.ContextLogger
	tags   []string
	delay  time.Duration

	mu        sync.Mutex
	servers   []adapter.DNSTransport
	misses    int // first-server misses in a row
	failingAt time.Time
	answers   atomic.Int64 // lookups a fallback server answered
	probing   bool         // a background probe of the first server runs
	probedAt  time.Time    // when the last one started
}

var _ adapter.DNSTransport = (*dnsFallback)(nil)

func newDNSFallback(ctx context.Context, logger log.ContextLogger, tag string, o dnsFallbackOptions) (adapter.DNSTransport, error) {
	if len(o.Servers) < 2 {
		return nil, errors.New("linker-dns-fallback needs a first server and at least one other")
	}
	delay := time.Duration(o.Delay)
	if delay <= 0 {
		delay = dnsFallbackDelay
	}
	return &dnsFallback{
		TransportAdapter: boxdns.NewTransportAdapter(core.TypeDNSFallback, tag, o.Servers),
		ctx:              ctx,
		logger:           logger,
		tags:             o.Servers,
		delay:            delay,
	}, nil
}

func (f *dnsFallback) Start(stage adapter.StartStage, _ *adapter.Scope) error {
	if stage != adapter.StartStateStart {
		return nil
	}
	m := service.FromContext[adapter.DNSTransportManager](f.ctx)
	if m == nil {
		return errors.New("linker-dns-fallback: no DNS transport manager")
	}
	var servers []adapter.DNSTransport
	for _, tag := range f.tags {
		t, ok := m.Transport(tag)
		if !ok {
			return errors.New("linker-dns-fallback: unknown DNS server " + tag)
		}
		servers = append(servers, t)
	}
	f.mu.Lock()
	f.servers = servers
	f.mu.Unlock()
	return nil
}

func (f *dnsFallback) Close() error { return nil }
func (f *dnsFallback) Reset()       {}

// result is one server's answer.
type dnsResult struct {
	first bool
	msg   *dns.Msg
	err   error
}

// good: an answer a client can use. SERVFAIL and REFUSED are a server
// failing, so another may do better; NXDOMAIN and empty answers are real.
func good(r dnsResult) bool {
	return r.err == nil && r.msg != nil && r.msg.Rcode != dns.RcodeServerFailure && r.msg.Rcode != dns.RcodeRefused
}

func (f *dnsFallback) Exchange(ctx context.Context, q *dns.Msg) (*dns.Msg, error) {
	f.mu.Lock()
	servers := f.servers
	f.mu.Unlock()
	if len(servers) == 0 {
		return nil, errors.New("linker-dns-fallback: not started")
	}
	if f.isFailing() {
		f.probe(servers[0], q)
		return f.exchangeOthers(ctx, servers, q)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan dnsResult, len(servers))
	ask := func(t adapter.DNSTransport, first bool) {
		go func() {
			m, err := t.Exchange(ctx, q.Copy())
			results <- dnsResult{first: first, msg: m, err: err}
		}()
	}
	ask(servers[0], true)
	timer := time.NewTimer(f.delay)
	defer timer.Stop()
	asked, pending := false, 1
	askOthers := func() {
		if asked {
			return
		}
		asked = true
		for _, t := range servers[1:] {
			ask(t, false)
			pending++
		}
	}
	var last dnsResult
	for pending > 0 {
		select {
		case <-timer.C:
			askOthers()
		case r := <-results:
			pending--
			if good(r) {
				f.note(r.first)
				return r.msg, nil
			}
			last = r
			if r.first {
				askOthers()
			}
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	f.note(false)
	if last.err != nil {
		return nil, last.err
	}
	if last.msg == nil {
		return nil, errors.New("linker-dns-fallback: no server answered")
	}
	return last.msg, nil
}

// exchangeOthers asks every server but the first at once (the first is
// failing); the first good answer wins. Only when they all fail is the
// first server asked too, and waited for.
func (f *dnsFallback) exchangeOthers(ctx context.Context, servers []adapter.DNSTransport, q *dns.Msg) (*dns.Msg, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	others := servers[1:]
	results := make(chan dnsResult, len(others))
	for _, t := range others {
		go func() {
			m, err := t.Exchange(ctx, q.Copy())
			results <- dnsResult{msg: m, err: err}
		}()
	}
	var last dnsResult
	for range others {
		select {
		case r := <-results:
			if good(r) {
				f.answers.Add(1)
				return r.msg, nil
			}
			last = r
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	// Every fallback failed: the first server is all there is.
	m, err := servers[0].Exchange(ctx, q.Copy())
	if good(dnsResult{msg: m, err: err}) {
		f.note(true)
		return m, nil
	}
	if last.err != nil {
		return nil, last.err
	}
	if err != nil {
		return nil, err
	}
	if m != nil {
		return m, nil
	}
	return nil, errors.New("linker-dns-fallback: no server answered")
}

// isFailing: the first server missed its last few lookups.
func (f *dnsFallback) isFailing() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.failingAt.IsZero()
}

// probe asks the first server q in the background, unless a probe runs or
// one started less than dnsProbeEvery ago; an answer ends "failing".
func (f *dnsFallback) probe(first adapter.DNSTransport, q *dns.Msg) {
	f.mu.Lock()
	if f.probing || time.Since(f.probedAt) < dnsProbeEvery {
		f.mu.Unlock()
		return
	}
	f.probing, f.probedAt = true, time.Now()
	f.mu.Unlock()
	q = q.Copy()
	go func() {
		ctx, cancel := context.WithTimeout(f.ctx, dnsProbeTimeout)
		defer cancel()
		m, err := first.Exchange(ctx, q)
		f.mu.Lock()
		f.probing = false
		f.mu.Unlock()
		if good(dnsResult{msg: m, err: err}) {
			f.note(true)
		}
	}()
}

func (f *dnsFallback) ExchangeAsync(ctx context.Context, q *dns.Msg, callback func(*dns.Msg, error)) {
	go func() {
		r, err := f.Exchange(ctx, q)
		callback(r, err)
	}()
}

// note records who answered: the first server (it is fine again) or not.
func (f *dnsFallback) note(first bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if first {
		if !f.failingAt.IsZero() {
			f.logger.Info("dns: ", f.tags[0], " answers again")
		}
		f.misses, f.failingAt = 0, time.Time{}
		return
	}
	f.answers.Add(1)
	f.misses++
	if f.misses == dnsFallbackFailing && f.failingAt.IsZero() {
		f.failingAt = time.Now()
		// Strings only: sing-box's logger formats each argument with
		// format.ToString, which panics on a type it does not know (a
		// []string here crashed the Linker Helper whenever the network's
		// DNS server stopped answering: a network change, a wake).
		f.logger.Warn("dns: ", f.tags[0], " (the network's DNS server) is not answering; using ", strings.Join(f.tags[1:], ", "))
	}
}

// health is what DNSHealth reports.
func (f *dnsFallback) health() core.DNSHealth {
	f.mu.Lock()
	defer f.mu.Unlock()
	return core.DNSHealth{Fallback: true, Failing: !f.failingAt.IsZero(), Since: f.failingAt, FallbackAnswers: f.answers.Load()}
}

// DNSHealth implements core.DNSHealthReporter: how the direct DNS server's
// first server answers, when it has fallback servers.
func (c *Core) DNSHealth() (core.DNSHealth, error) {
	c.mu.Lock()
	ctx, running := c.ctx, c.box != nil
	c.mu.Unlock()
	if !running || ctx == nil {
		return core.DNSHealth{}, nil
	}
	m := service.FromContext[adapter.DNSTransportManager](ctx)
	if m == nil {
		return core.DNSHealth{}, nil
	}
	t, ok := m.Transport(core.TagDNSDirect)
	if !ok {
		return core.DNSHealth{}, nil
	}
	if s, ok := unwrapDNS(t).(*dnsSystem); ok {
		if up := s.upstreamServer(); up != nil {
			t = up // the network's server, behind the hosts file and VPN resolvers
		}
	}
	if f, ok := unwrapDNS(t).(*dnsFallback); ok {
		return f.health(), nil
	}
	return core.DNSHealth{}, nil
}

var _ core.DNSHealthReporter = (*Core)(nil)
