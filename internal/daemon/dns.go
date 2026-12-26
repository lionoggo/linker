package daemon

import (
	"context"
	"errors"
	"net/netip"
	"strings"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/route"
)

var fakeRanges = []netip.Prefix{netip.MustParsePrefix(compile.FakeIPv4), netip.MustParsePrefix(compile.FakeIPv6)}

func redactDNSURLs(text string, profiles ...*profile.Profile) string {
	var urls []string
	for _, p := range profiles {
		if p != nil {
			urls = append(urls, dnsServerURLs(p.DNS.Servers)...)
		}
	}
	return scrubURLs(text, urls...)
}

// dnsServerURLs lists the resolver URLs that must not reach output or logs.
func dnsServerURLs(servers []profile.DNSServer) []string {
	urls := make([]string, 0, len(servers))
	for _, resolver := range servers {
		urls = append(urls, resolver.URL)
	}
	return urls
}

// A failed replacement may leave previous listeners running (for example,
// a Helper rejecting the config before it binds). Once a change is saved,
// those listeners must not serve the stale DNS policy.
func (s *Service) failDNSReload(cause error, named bool, previous ...*profile.Profile) error {
	if !named && !s.runNamedDNS && !s.dnsReloadSuspended {
		return cause
	}
	s.runDNSRevision = ""
	s.runDNSGeneration++
	s.dnsReloadSuspended = true
	s.coreDownLocked() // stopped on purpose: the watchers leave it stopped
	var err error
	sw, switched := s.core.(switcher)
	if s.st.HelperCore && switched && !sw.Remoted() {
		if c, ok := s.core.(interface{ SuspendHelperDNSReload() error }); ok {
			err = c.SuspendHelperDNSReload()
		} else {
			err = errors.New("this core cannot suspend the previous Helper")
		}
	} else if c, ok := s.core.(core.DNSReloadSuspender); ok {
		err = c.SuspendDNSReload()
	} else {
		err = s.core.Stop()
	}
	profiles := append(previous, s.prof)
	if err != nil {
		// Do not wrap an inner api.Error that the HTTP layer would send
		// instead of this more important failure.
		return actFirst(errorf(api.CodeUnavailable, "retry `linker core stop` or inspect the Helper before resuming traffic",
			"%s; could not suspend the previous DNS configuration: %s", redactDNSURLs(cause.Error(), profiles...), redactDNSURLs(err.Error(), profiles...)))
	}
	if e, ok := cause.(*api.Error); ok {
		// Keep the code, suggestion and retry flag; redact every text field
		// that could name a resolver URL.
		return redactAPIError(e, profiles...)
	}
	if text := redactDNSURLs(cause.Error(), profiles...); text != cause.Error() {
		return errors.New(text)
	}
	return cause
}

func redactAPIError(e *api.Error, profiles ...*profile.Profile) *api.Error {
	out := *e
	out.Message = redactDNSURLs(e.Message, profiles...)
	out.Suggestion = redactDNSURLs(e.Suggestion, profiles...)
	if e.Details != nil {
		out.Details = make([]string, len(e.Details))
		for i, d := range e.Details {
			out.Details[i] = redactDNSURLs(d, profiles...)
		}
	}
	if e.ReasonArgs != nil {
		out.ReasonArgs = make(map[string]string, len(e.ReasonArgs))
		for k, v := range e.ReasonArgs {
			out.ReasonArgs[k] = redactDNSURLs(v, profiles...)
		}
	}
	return &out
}

func (s *Service) protectsDNS() bool {
	return len(s.prof.DNS.Servers) > 0 || s.runNamedDNS || s.dnsReloadSuspended
}

// dnsPolicyRuleSets includes preceding policies whose priority must be
// consistent between DNS packets and connection lookups.
func dnsPolicyRuleSets(p *profile.Profile) map[string]bool {
	out := map[string]bool{}
	last := len(p.DNS.Policy) - 1
	for last >= 0 && p.DNS.Policy[last].Resolver == "" {
		last--
	}
	for _, pol := range p.DNS.Policy[:last+1] {
		kind, name := pol.SplitMatch()
		switch kind {
		case profile.DNSMatchRuleSet:
			out[name] = true
		case profile.DNSMatchGeoSite:
			out[profile.GeoRuleSetName("geosite-"+strings.ToLower(name))] = true
		}
	}
	return out
}

// coreStopped reports whether c is known to be stopped. For the Helper's
// core, Running alone treats a failed status RPC as stopped; RunningContext
// tells the two apart.
func coreStopped(ctx context.Context, c core.Core) (bool, error) {
	if c == nil {
		return true, nil
	}
	if q, ok := c.(core.RunningQuerier); ok {
		running, err := q.RunningContext(ctx)
		return !running && err == nil, err
	}
	return !c.Running(), nil
}

func (s *Service) coreRunningForDNSChange() (bool, error) {
	if c, ok := s.core.(core.RunningQuerier); ok {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		running, err := c.RunningContext(ctx)
		if err != nil {
			return false, errorf(api.CodeUnavailable, "check the Linker Helper before trying again", "could not determine whether the core is running: %s", redactDNSURLs(err.Error(), s.prof))
		}
		return running, nil
	}
	return s.core.Running(), nil
}

func (s *Service) savedDNSReloadError(ch api.Change, err error, previous ...*profile.Profile) *api.Error {
	hint := "fix the cause, then run `linker core start` or restore the previous profile"
	var cause *api.Error
	if errors.As(err, &cause) && cause.Suggestion != "" {
		hint = cause.Suggestion
	}
	profiles := append(previous, s.prof)
	e := actFirst(errorf(api.CodeUnavailable, redactDNSURLs(hint, profiles...),
		"profile revision %s was saved, but the core reload failed: %s", ch.Revision, redactDNSURLs(err.Error(), profiles...)))
	e.AppliedRevision = ch.Revision
	return e
}

func isFakeIP(s string, ipv6Off bool) bool {
	ip, err := netip.ParseAddr(s)
	if err != nil {
		return false
	}
	if fakeRanges[0].Contains(ip) {
		return true
	}
	// With IPv6 off the compiled config has no Fake IPv6 range (and with
	// ipv6_allow_ula, real ULA addresses may use fc00::/18).
	return !ipv6Off && fakeRanges[1].Contains(ip)
}

// DNSQuery explains which DNS server answers a name and, while the core
// runs, asks it.
func (s *Service) DNSQuery(ctx context.Context, req api.DNSQuery) (*api.DNSQueryResult, error) {
	s.mu.Lock()
	p := s.prof
	if len(s.prof.DNS.Servers) > 0 {
		p = s.withOverlay(p)
	}
	r, err := s.resolve(p)
	c := s.core
	suspended := s.dnsReloadSuspended
	named := s.protectsDNS()
	ipv6Off := !s.mobile() && p.IPv6Off()
	inSync := !named || s.runDNSRevision != "" && s.runDNSRevision == s.rev
	generation := s.runDNSGeneration
	s.mu.Unlock()
	// Running may be a remote RPC; never make it while holding s.mu.
	running := c != nil && c.Running()
	if err != nil {
		return nil, errorf(api.CodeInvalid, "", "%v", err)
	}
	if s.mobile() && r.IPv6Off() {
		// The phone apps have no IPv6 switch: ipv6: false does not apply.
		rp, pp := *r, *r.Profile
		pp.IPv6 = nil
		rp.Profile, r = &pp, &rp
	}
	if r.IPv6AllowULA && !s.allowULA(p) {
		rp, pp := *r, *r.Profile
		pp.IPv6AllowULA = false // no effect here, as compiled
		rp.Profile, r = &pp, &rp
	}
	ex, err := route.ExplainDNS(r, req.Name, req.Type)
	if err != nil {
		return nil, errorf(api.CodeBadRequest, "", "%v", err)
	}
	out := &api.DNSQueryResult{DNSExplanation: *ex}
	if ex.Resolver != "" {
		out.Address = maskDNSResolverURL(ex.Address, ex.Via)
	}
	d, ok := c.(core.DNSResolver)
	switch {
	case suspended || running && !inSync:
		out.LiveError = "the running DNS configuration does not match the saved profile"
		return out, nil
	case !running:
		out.LiveError = "the core is not running; start it to see the answer"
		return out, nil
	case !ok:
		out.LiveError = "this core cannot answer DNS queries"
		return out, nil
	}
	qctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	resp, err := d.QueryDNS(qctx, ex.Name, ex.Type)
	s.mu.Lock()
	current := !named && !s.protectsDNS() || s.runDNSRevision == s.rev && generation == s.runDNSGeneration
	s.mu.Unlock()
	if !current {
		out.LiveError = "the running DNS configuration changed during the query"
		return out, nil
	}
	if err != nil {
		out.LiveError = scrubURLs(err.Error(), dnsServerURLs(r.DNS.Servers)...)
		return out, nil
	}
	out.Live, out.Rcode, out.Answers = true, resp.Rcode, resp.Answers
	// What the app really got decides, not the expectation.
	out.FakeIP = false
	for _, a := range resp.Answers {
		if (a.Type == "A" || a.Type == "AAAA") && isFakeIP(a.Data, ipv6Off) {
			out.FakeIP = true
		}
	}
	return out, nil
}
