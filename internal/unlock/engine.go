package unlock

import (
	"context"
	"errors"
	"math/rand/v2"
	"net"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
)

// Pacing defaults (design section 5).
const (
	DefaultConcurrency = 4 // requests at once, overall
	DefaultPerTarget   = 2 // requests at once to one service
	DefaultMinGap      = 300 * time.Millisecond
	DefaultMaxGap      = 800 * time.Millisecond
)

// Request headers every check sends unless its list sets them: a plain
// browser, nothing of the person's.
var defaultHeader = map[string]string{
	"User-Agent":      "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
	"Accept":          "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
	"Accept-Language": "en-US,en;q=0.9",
}

// Engine runs checks through a Prober, spacing requests out so services
// do not see many quick requests from one line. The zero value of every
// field but Prober takes the default; tests set Now, Sleep and Rand.
type Engine struct {
	Prober      core.Prober
	Concurrency int
	PerTarget   int
	// MinGap and MaxGap bound the random time between two requests to
	// the same service (start to start).
	MinGap, MaxGap time.Duration
	Timeout        time.Duration // per request; default core.ProbeTimeout
	Now            func() time.Time
	Sleep          func(ctx context.Context, d time.Duration) error
	Rand           func() float64 // in [0, 1)
}

// Check is one line and one service.
type Check struct {
	Line   string
	Target *Target
}

// errRateLimited: the service asked to slow down in this run.
var errRateLimited = errors.New("rate limited")

// run is the state of one Run: the pacing and the services that asked to
// slow down.
type run struct {
	e       *Engine
	global  chan struct{}
	mu      sync.Mutex
	targets map[string]*pace
	limited map[string]bool
}

type pace struct {
	sem  chan struct{}
	mu   sync.Mutex
	next time.Time // the earliest the next request may start
}

// Run checks every pair and calls done (from several goroutines) with
// each result as it is known. It returns the services that asked to slow
// down, in list order of first appearance. Cancelling ctx ends the run:
// checks not yet done report error canceled.
func (e *Engine) Run(ctx context.Context, checks []Check, done func(Check, api.UnlockResult)) []string {
	r := &run{e: e, global: make(chan struct{}, e.concurrency()), targets: map[string]*pace{}, limited: map[string]bool{}}
	var wg sync.WaitGroup
	for _, c := range checks {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res := r.check(ctx, c)
			res.CheckedAt = e.now().UTC()
			done(c, res)
		}()
	}
	wg.Wait()
	var out []string
	for _, c := range checks {
		if r.isLimited(c.Target.ID) && !slices.Contains(out, c.Target.ID) {
			out = append(out, c.Target.ID)
		}
	}
	return out
}

func (e *Engine) concurrency() int {
	if e.Concurrency > 0 {
		return e.Concurrency
	}
	return DefaultConcurrency
}

func (e *Engine) perTarget() int {
	if e.PerTarget > 0 {
		return e.PerTarget
	}
	return DefaultPerTarget
}

func (e *Engine) now() time.Time {
	if e.Now != nil {
		return e.Now()
	}
	return time.Now()
}

func (e *Engine) sleep(ctx context.Context, d time.Duration) error {
	if e.Sleep != nil {
		return e.Sleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// gap is the random time before the next request to the same service.
func (e *Engine) gap() time.Duration {
	lo, hi := e.MinGap, e.MaxGap
	if lo == 0 && hi == 0 {
		lo, hi = DefaultMinGap, DefaultMaxGap
	}
	if hi <= lo {
		return lo
	}
	f := rand.Float64
	if e.Rand != nil {
		f = e.Rand
	}
	return lo + time.Duration(f()*float64(hi-lo))
}

func (r *run) pace(id string) *pace {
	r.mu.Lock()
	defer r.mu.Unlock()
	p := r.targets[id]
	if p == nil {
		p = &pace{sem: make(chan struct{}, r.e.perTarget())}
		r.targets[id] = p
	}
	return p
}

func (r *run) limit(id string) {
	r.mu.Lock()
	r.limited[id] = true
	r.mu.Unlock()
}

func (r *run) isLimited(id string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.limited[id]
}

// slot waits until the service's spacing allows a request (holding no
// overall slot meanwhile), then takes one of the overall slots and books
// the service's next start. Requests that waited for an overall slot
// look at the spacing again once they have one, so they never start
// together: the start is booked only when the request really starts.
// The caller releases the overall slot.
func (r *run) slot(ctx context.Context, p *pace) error {
	for {
		p.mu.Lock()
		wait := p.next.Sub(r.e.now())
		p.mu.Unlock()
		if wait > 0 {
			if err := r.e.sleep(ctx, wait); err != nil {
				return err
			}
		}
		select {
		case r.global <- struct{}{}:
		case <-ctx.Done():
			return ctx.Err()
		}
		p.mu.Lock()
		if now := r.e.now(); !now.Before(p.next) {
			p.next = now.Add(r.e.gap())
			p.mu.Unlock()
			return nil
		}
		p.mu.Unlock()
		<-r.global // another request of this service started first: wait again
	}
}

// probe makes one request to t's service through line, within the
// run's limits: at most PerTarget at once to the service, spaced out,
// and at most Concurrency at once overall.
//
// read runs on the answer while its overall slot is still held, so at
// most Concurrency answers (bodies of up to 1 MB) are held and matched at
// once; the body is not kept afterwards.
func (r *run) probe(ctx context.Context, line string, t *Target, req Request, read func(core.ProbeResponse)) error {
	if r.isLimited(t.ID) {
		return errRateLimited
	}
	p := r.pace(t.ID)
	select {
	case p.sem <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-p.sem }()
	if err := r.slot(ctx, p); err != nil {
		return err
	}
	defer func() { <-r.global }()
	// A select that finds both a free slot and a canceled ctx picks either
	// one, so a stopped run can get here: it must not start a request.
	if err := ctx.Err(); err != nil {
		return err
	}
	if r.isLimited(t.ID) {
		return errRateLimited
	}
	timeout := r.e.Timeout
	if timeout <= 0 {
		timeout = core.ProbeTimeout
	}
	pctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	h := make(map[string]string, len(defaultHeader)+len(req.Header))
	for k, v := range defaultHeader {
		h[k] = v
	}
	for k, v := range req.Header {
		h[k] = v
	}
	resp, err := r.e.Prober.Probe(pctx, line, core.ProbeRequest{Method: req.Method, URL: req.URL, Header: h, FollowRedirects: req.FollowRedirects, MaxBody: req.MaxBody})
	// An answer that comes back only after the request's time ran out is a
	// timeout too: Go's HTTP client can still hand over a response read
	// while it hangs up, such as a server's empty reply to the hang-up.
	if pctx.Err() != nil && ctx.Err() == nil {
		return context.DeadlineExceeded
	}
	if err != nil {
		return err
	}
	if resp.Status == http.StatusTooManyRequests {
		r.limit(t.ID)
		return errRateLimited
	}
	if testReading != nil {
		testReading(len(r.global))
		defer testReading(-1)
	}
	read(resp)
	return nil
}

// testReading, set only in tests, is told the number of overall slots in
// use when an answer is read, and -1 when the read is done.
var testReading func(slotsInUse int)

// check runs one service's steps through one line.
func (r *run) check(ctx context.Context, c Check) api.UnlockResult {
	t := c.Target
	for _, step := range t.Steps {
		if ctx.Err() != nil {
			return failed(ctx, ctx.Err())
		}
		var rule *Rule
		var region string
		var merr error
		err := r.probe(ctx, c.Line, t, step.Request, func(resp core.ProbeResponse) {
			rule, merr = match(ctx, step.Rules, resp)
			if merr == nil && rule != nil && rule.Region != nil {
				region = capture(rule.Region.re, rule.Region.From, rule.Region.Name, resp)
			}
		})
		if err == nil {
			err = merr
		}
		if err != nil {
			return failed(ctx, err)
		}
		if rule == nil {
			return api.UnlockResult{Status: api.UnlockUnknown}
		}
		if rule.Next {
			continue
		}
		if rule.Result == resultRateLimited {
			r.limit(t.ID)
			return failed(ctx, errRateLimited)
		}
		return r.finish(ctx, c, api.UnlockResult{Status: rule.Result, Region: region})
	}
	return api.UnlockResult{Status: api.UnlockUnknown}
}

// finish looks the region up when a working service gave none, and
// applies the service's region list.
func (r *run) finish(ctx context.Context, c Check, res api.UnlockResult) api.UnlockResult {
	t := c.Target
	works := res.Status == api.UnlockAvailable || res.Status == api.UnlockPartial
	if !works {
		return res
	}
	for _, lk := range t.Region {
		if res.Region != "" {
			break
		}
		if ctx.Err() != nil {
			return failed(ctx, ctx.Err()) // stopped before the check was done
		}
		err := r.probe(ctx, c.Line, t, lk.Request, func(resp core.ProbeResponse) {
			res.Region = capture(lk.re, lk.From, lk.Name, resp)
		})
		if ctx.Err() != nil {
			return failed(ctx, ctx.Err())
		}
		if err != nil {
			if errors.Is(err, errRateLimited) {
				break
			}
			continue
		}
	}
	if len(t.SupportedRegions) == 0 && len(t.BlockedRegions) == 0 {
		return res
	}
	switch {
	case res.Region == "":
		// The service decides by region and the region is not known.
		return api.UnlockResult{Status: api.UnlockUnknown}
	case len(t.SupportedRegions) > 0 && !slices.Contains(t.SupportedRegions, res.Region),
		slices.Contains(t.BlockedRegions, res.Region):
		res.Status = api.UnlockBlocked
	}
	return res
}

// match returns the first rule whose conditions all hold. It stops when
// ctx ends, so a stopped run does not finish a long series of matches.
func match(ctx context.Context, rules []Rule, resp core.ProbeResponse) (*Rule, error) {
	for i := range rules {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		r := &rules[i]
		if len(r.Status) > 0 && !slices.Contains(r.Status, resp.Status) {
			continue
		}
		if r.Complete && resp.Truncated {
			continue
		}
		if r.body != nil && !r.body.Match(resp.Body) {
			continue
		}
		if r.location != nil && !r.location.MatchString(resp.Header["Location"]) {
			continue
		}
		if r.finalURL != nil && !r.finalURL.MatchString(resp.FinalURL) {
			continue
		}
		if h := r.Header; h != nil && !h.re.MatchString(header(resp, h.Name)) {
			continue
		}
		return r, nil
	}
	return nil, nil
}

func header(resp core.ProbeResponse, name string) string {
	if v, ok := resp.Header[http.CanonicalHeaderKey(name)]; ok {
		return v
	}
	return resp.Header[name]
}

// capture is the region in the first non-empty group of re's first match.
func capture(re interface {
	FindSubmatch([]byte) [][]byte
}, from, name string, resp core.ProbeResponse) string {
	var src []byte
	switch from {
	case "body":
		src = resp.Body
	case "final_url":
		src = []byte(resp.FinalURL)
	case "location":
		src = []byte(resp.Header["Location"])
	case "header":
		src = []byte(header(resp, name))
	}
	m := re.FindSubmatch(src)
	for _, g := range m[min(1, len(m)):] {
		if len(g) > 0 {
			return normRegion(string(g))
		}
	}
	return ""
}

// failed is the result of a check that got no answer: the kind of
// failure and, for "failed", where it broke down (Cause), never the
// error's text (it can hold an address).
func failed(ctx context.Context, err error) api.UnlockResult {
	kind, cause := api.UnlockFailed, ""
	var ne net.Error
	switch {
	case errors.Is(err, errRateLimited):
		kind = api.UnlockRateLimited
	case ctx.Err() != nil:
		kind = api.UnlockCanceled
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		kind = api.UnlockTimeout
	default:
		cause = Cause(err)
	}
	return api.UnlockResult{Status: api.UnlockError, Error: kind, Cause: cause}
}
