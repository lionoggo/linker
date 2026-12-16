package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/core/dual"
	"github.com/chenhg5/linker/internal/node"
	"github.com/chenhg5/linker/internal/profile"
)

type revisionDNSCore struct {
	backupCore
	queries atomic.Int64
}

func (c *revisionDNSCore) QueryDNS(context.Context, string, string) (*core.DNSResponse, error) {
	c.queries.Add(1)
	return &core.DNSResponse{Rcode: "SERVFAIL"}, nil
}

func TestNamedDNSFailedReloadDoesNotQueryStaleCore(t *testing.T) {
	on := true
	c := &revisionDNSCore{backupCore: backupCore{fakeCore: fakeCore{on: &on}}}
	s, err := New(Config{Home: t.TempDir(), Core: c, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	servers := []profile.DNSServer{{Name: "work", URL: "https://192.0.2.1/fixture-private-url", Via: "REJECT"}}
	policies := []profile.DNSPolicy{{Match: "work.test", Resolver: "work"}}
	c.failReload = true // old core is still running the pre-change profile
	ch, err := s.PatchSettings(api.SettingsPatch{DNSServers: &servers, DNSPolicy: &policies})
	if !ch.Applied || ch.Reloaded || err == nil || c.Running() {
		t.Fatal("the failed reload did not close the stale listeners")
	}
	req := api.DNSQuery{Name: "app.work.test"}
	q, err := s.DNSQuery(t.Context(), req)
	if err != nil || q.Live || q.LiveError == "" || q.Via != "REJECT" || c.queries.Load() != 0 {
		t.Fatal("DNS diagnostic issued a query to the previous revision")
	}
	c.failReload = false
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	q, err = s.DNSQuery(t.Context(), req)
	if err != nil || !q.Live || q.Rcode != "SERVFAIL" || c.queries.Load() != 1 {
		t.Fatal("successful restart did not reenable current DNS queries")
	}
	// A public restore must not apply when the caller cannot recover the URL.
	exported, err := s.ExportBackup(api.BackupExportRequest{})
	if err != nil {
		t.Fatal(err)
	}
	full := backupData(t, s)
	emptyServers, emptyPolicies := []profile.DNSServer{}, []profile.DNSPolicy{}
	if _, err := s.PatchSettings(api.SettingsPatch{DNSServers: &emptyServers, DNSPolicy: &emptyPolicies}); err != nil {
		t.Fatal(err)
	}
	if prev := restorePreviewOf(t, s, exported.Data); prev.CanApply || len(prev.Issues) == 0 {
		t.Fatal("published backup with a missing DNS URL was not blocked")
	}
	prev := restorePreviewOf(t, s, full)
	restored, err := s.RestoreBackup(api.RestoreRequest{PreviewID: prev.PreviewID})
	if err != nil || !restored.Reloaded || len(s.prof.DNS.Policy) != 1 || s.prof.DNS.Policy[0] != policies[0] ||
		len(s.prof.DNS.Servers) != 1 || s.prof.DNS.Servers[0] != servers[0] {
		t.Fatalf("full restore did not restore named DNS: %v", err)
	}
}

func TestNamedDNSSettingsRevisionAndPartialCommit(t *testing.T) {
	c := &namedTestCore{running: true}
	s, err := New(Config{Home: t.TempDir(), Core: c, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	const oldPath, newPath = "/fixture-previous-doh", "/fixture-new-doh"
	servers := []profile.DNSServer{{Name: "work", URL: "https://192.0.2.1" + oldPath, Via: "REJECT"}}
	policies := []profile.DNSPolicy{{Match: "work.test", Resolver: "work"}}
	first := s.Settings().ProfileRevision
	change, err := s.PatchSettings(api.SettingsPatch{ProfileRevision: first, DNSServers: &servers, DNSPolicy: &policies})
	if err != nil || !change.Reloaded || change.Revision == first {
		t.Fatalf("initial apply: %+v %v", change, err)
	}
	patch := func(req api.SettingsPatch) (*httptest.ResponseRecorder, api.Error) {
		t.Helper()
		b, _ := json.Marshal(req)
		rr := httptest.NewRecorder()
		InProcessHandler(s).ServeHTTP(rr, httptest.NewRequest(http.MethodPatch, "/v1/settings", strings.NewReader(string(b))))
		var out api.Error
		if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil {
			t.Fatal("response is not an API error")
		}
		return rr, out
	}
	empty := []profile.DNSPolicy{}
	rr, e := patch(api.SettingsPatch{ProfileRevision: first, DNSPolicy: &empty})
	if rr.Code != http.StatusConflict || e.ReasonCode != api.ReasonProfileConflict || e.AppliedRevision != "" || len(s.Settings().DNSPolicy) != 1 {
		t.Fatal("stale client overwrote the DNS policy")
	}
	servers[0].URL = "https://192.0.2.1" + newPath
	c.startErr = fmt.Errorf("fixture cannot replace endpoint %s with %s", oldPath, newPath)
	rr, e = patch(api.SettingsPatch{ProfileRevision: change.Revision, DNSServers: &servers})
	if rr.Code != http.StatusServiceUnavailable || e.AppliedRevision == "" || e.AppliedRevision == change.Revision ||
		e.AppliedRevision != s.Settings().ProfileRevision || c.running {
		t.Fatal("partial commit lost its revision or did not suspend the previous core")
	}
	if strings.Contains(rr.Body.String(), oldPath) || strings.Contains(rr.Body.String(), newPath) ||
		strings.Contains(s.Status().LastError, oldPath) || strings.Contains(s.Status().LastError, newPath) {
		t.Fatal("reload error disclosed a DNS URL path")
	}
}

type namedTestCore struct {
	nopCore
	running, heldDNS, supported bool
	startErr, infoErr, stopErr  error
	// statusErr fails only the status RPC (Running, RunningContext) and
	// capErr only the named DNS capability RPC; infoErr fails both.
	statusErr, capErr        error
	starts, suspended, stops int
	cfgs                     []string
	check                    func([]byte) error
}

func (c *namedTestCore) Check(b []byte) error {
	if c.check != nil {
		return c.check(b)
	}
	return nil
}
func (c *namedTestCore) Running() bool {
	return c.running && c.infoErr == nil && c.statusErr == nil
}
func (c *namedTestCore) Ping(context.Context) error       { return c.infoErr }
func (*namedTestCore) LinkerVersion() string              { return "fixture-previous-version" }
func (*namedTestCore) Groups() ([]core.GroupState, error) { return nil, nil }
func (*namedTestCore) Select(string, string) error        { return nil }
func (c *namedTestCore) RunningContext(context.Context) (bool, error) {
	return c.running, errors.Join(c.infoErr, c.statusErr)
}
func (c *namedTestCore) SupportsNamedDNSContext(context.Context) (bool, error) {
	return c.supported, errors.Join(c.infoErr, c.capErr)
}
func (c *namedTestCore) Start(cfg []byte) error {
	c.starts++
	if c.startErr != nil {
		return c.startErr
	}
	c.running = true
	c.cfgs = append(c.cfgs, string(cfg))
	return nil
}
func (c *namedTestCore) SuspendDNSReload() error {
	c.running = false
	c.suspended++
	return nil
}
func (c *namedTestCore) Stop() error {
	c.stops++
	if c.stopErr != nil {
		return c.stopErr
	}
	c.running, c.heldDNS = false, false
	return nil
}

func TestNamedDNSHelperReloadAndExplicitTUNRecovery(t *testing.T) {
	helper := &namedTestCore{supported: true, heldDNS: true}
	both := dual.New(&namedTestCore{}, helper)
	s, err := New(Config{Home: t.TempDir(), Core: both, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	p := s.prof.Clone()
	p.TUN = true
	p.DNS.Servers = []profile.DNSServer{{Name: "work", URL: "https://192.0.2.1", Via: "REJECT"}}
	p.DNS.Policy = []profile.DNSPolicy{{Match: "work.test", Resolver: "work"}}
	b, _ := p.Marshal()
	if _, err := s.PutProfile(api.Profile{YAML: string(b)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(api.StartRequest{}); err != nil || !both.Remoted() {
		t.Fatalf("start fixture Helper: %v", err)
	}
	s.bg.wg.Wait() // finish the automatic location task before changing the test RPC's responses
	originalRev := s.Settings().ProfileRevision
	helper.infoErr = errors.New("fixture status RPC failed")
	policies := []profile.DNSPolicy{{Match: "other.test", Resolver: "work"}}
	ch, err := s.PatchSettings(api.SettingsPatch{ProfileRevision: originalRev, DNSPolicy: &policies})
	if err == nil || ch.Applied || s.Settings().ProfileRevision != originalRev || !helper.running || helper.starts != 1 || helper.suspended != 0 {
		t.Fatal("an unknown Helper state was treated as stopped when saving the profile")
	}
	helper.infoErr = nil
	helper.startErr = errors.New("fixture rejected reload and kept the old listener")
	ch, err = s.PatchSettings(api.SettingsPatch{ProfileRevision: originalRev, DNSPolicy: &policies})
	var partial *api.Error
	if !errors.As(err, &partial) || partial.AppliedRevision != ch.Revision || !ch.Applied || ch.Reloaded ||
		helper.running || helper.suspended != 1 || !helper.heldDNS || helper.stops != 0 {
		t.Fatal("failed reload did not suspend the old core while preserving DNS takeover")
	}
	ch, err = s.SetTUN(api.TUNRequest{Enabled: false})
	if err != nil || !ch.Applied || s.prof.TUN || s.dnsReloadSuspended || helper.heldDNS || helper.stops != 1 || both.Remoted() {
		t.Fatalf("explicit TUN disable did not restore held DNS: %v", err)
	}
}

func TestNamedDNSIncompatibleHandedOffHelperCanBeStopped(t *testing.T) {
	helper := &namedTestCore{running: true, heldDNS: true}
	both := dual.New(&namedTestCore{}, helper)
	s, err := New(Config{Home: t.TempDir(), Core: both, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	servers := []profile.DNSServer{{Name: "work", URL: "https://192.0.2.1", Via: "REJECT"}}
	policies := []profile.DNSPolicy{{Match: "work.test", Resolver: "work"}}
	if _, err := s.PatchSettings(api.SettingsPatch{DNSServers: &servers, DNSPolicy: &policies}); err != nil {
		t.Fatal(err)
	}
	s.st.HelperCore, s.st.Running = true, true
	if err := s.Resume(); err == nil || !s.st.HelperCore || both.Remoted() || helper.running || helper.suspended != 1 {
		t.Fatal("resume adopted an incompatible Helper or forgot it on failure")
	}
	if ch, err := s.Stop(); err != nil || !ch.Applied || helper.heldDNS || helper.stops != 1 || s.st.HelperCore {
		t.Fatalf("explicit stop did not recover the unadopted Helper: %v", err)
	}
}

func TestNamedDNSSubscriptionCannotDropBoundNode(t *testing.T) {
	const fixture = "fixture-subscription"
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintln(w, "proxies: [{name: Replacement, type: socks5, server: 192.0.2.2, port: 1080}]")
	}))
	defer feed.Close()
	c := &namedTestCore{running: true}
	s, err := New(Config{Home: t.TempDir(), Core: c, SystemProxy: nopProxy{}, HTTPClient: feed.Client()})
	if err != nil {
		t.Fatal(err)
	}
	cache := &subCache{Nodes: []node.Node{{Name: "Bound", Type: node.TypeSOCKS, Server: "192.0.2.1", Port: 1080}}}
	if err := s.saveSub(fixture, cache); err != nil {
		t.Fatal(err)
	}
	p := s.prof.Clone()
	p.Subscriptions = []profile.Subscription{{Name: fixture, URL: feed.URL, Interval: "0"}}
	p.DNS.Servers = []profile.DNSServer{{Name: "work", URL: "https://192.0.2.1", Via: "Bound"}}
	p.DNS.Policy = []profile.DNSPolicy{{Match: "work.test", Resolver: "work"}}
	b, _ := p.Marshal()
	if _, err := s.PutProfile(api.Profile{YAML: string(b)}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(s.subPath(fixture))
	if err != nil {
		t.Fatal(err)
	}
	starts := c.starts
	rows, err := s.UpdateSubscriptions(t.Context(), []string{fixture})
	after, readErr := os.ReadFile(s.subPath(fixture))
	var e *api.Error
	if len(rows) != 1 || rows[0].Nodes != 1 || !errors.As(err, &e) || e.Code != api.CodeInvalid ||
		!strings.Contains(e.Suggestion, "previous subscriptions were kept") ||
		!c.running || c.starts != starts || s.subs[fixture] != cache || readErr != nil || string(before) != string(after) {
		t.Fatalf("subscription update did not preserve the dependency: rows=%+v err=%v running=%t starts=%d/%d cache=%t file=%t",
			rows, err, c.running, c.starts, starts, s.subs[fixture] == cache, readErr == nil && string(before) == string(after))
	}
}

// After an update handoff, a Helper that is gone (no socket) must not block
// `core stop` forever; one that may still hold DNS (refused, timeout) must.
func TestNamedDNSHandOffToAbsentHelperCanBeStopped(t *testing.T) {
	dialErr := func(errno syscall.Errno) error {
		return fmt.Errorf("Linker Helper: %w", &net.OpError{Op: "dial", Net: "unix", Err: os.NewSyscallError("connect", errno)})
	}
	for _, tc := range []struct {
		name    string
		stopErr error
		cleared bool
	}{
		{"refused", dialErr(syscall.ECONNREFUSED), false},
		{"no socket", dialErr(syscall.ENOENT), true},
		{"timeout", fmt.Errorf("Linker Helper: %w", context.DeadlineExceeded), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			helper := &namedTestCore{running: true, heldDNS: true}
			both := dual.New(&namedTestCore{}, helper)
			s, err := New(Config{Home: t.TempDir(), Core: both, SystemProxy: nopProxy{}})
			if err != nil {
				t.Fatal(err)
			}
			servers := []profile.DNSServer{{Name: "work", URL: "https://192.0.2.1", Via: "REJECT"}}
			policies := []profile.DNSPolicy{{Match: "work.test", Resolver: "work"}}
			if _, err := s.PatchSettings(api.SettingsPatch{DNSServers: &servers, DNSPolicy: &policies}); err != nil {
				t.Fatal(err)
			}
			s.st.HelperCore, s.st.Running = true, true
			helper.running, helper.infoErr, helper.stopErr = false, tc.stopErr, tc.stopErr
			_, err = s.Stop()
			if !tc.cleared {
				if err == nil || !s.st.HelperCore {
					t.Fatal("an unconfirmed Helper stop cleared the handoff")
				}
				return
			}
			if err != nil || s.st.HelperCore {
				t.Fatalf("stop with no Helper process kept the handoff: %v", err)
			}
			// The dead end is gone: configuration can change again.
			none := []profile.DNSPolicy{}
			if _, err := s.PatchSettings(api.SettingsPatch{DNSPolicy: &none}); err != nil {
				t.Fatalf("configuration still refused after recovery: %v", err)
			}
		})
	}
}

// Profiles saved by older builds must not keep Linker from starting.
func TestNewStartsWithLegacyDNSProfiles(t *testing.T) {
	home := t.TempDir()
	p := profile.Default()
	p.DNS.Policy = []profile.DNSPolicy{{Match: "openai.com", Server: "https://1.1.1.1/dns-query#Proxy"}}
	b, err := p.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	path := home + string(os.PathSeparator) + "profile.yaml"
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := New(Config{Home: home, Core: &namedTestCore{}, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatalf("legacy #outbound DNS server stopped Linker: %v", err)
	}
	if s.prof.DNS.Policy[0].Server != "https://1.1.1.1/dns-query" {
		t.Fatal("legacy fragment was not removed")
	}
	if saved, _ := os.ReadFile(path); strings.Contains(string(saved), "#Proxy") {
		t.Fatal("migrated profile was not saved")
	}
	if _, err := s.resolve(s.prof); err != nil {
		t.Fatalf("migrated profile does not validate: %v", err)
	}

	home = t.TempDir()
	path = home + string(os.PathSeparator) + "profile.yaml"
	if err := os.WriteFile(path, []byte("dns:\n  enable: true\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(Config{Home: home, Core: &namedTestCore{}, SystemProxy: nopProxy{}}); err != nil {
		t.Fatalf("an unknown dns key stopped Linker: %v", err)
	}
}

// A reload (after a network change, say) that fails only because the
// Helper did not answer keeps the running core; a rejected one suspends it.
func TestNamedDNSReloadKeepsCoreWhenHelperDoesNotAnswer(t *testing.T) {
	for _, tc := range []struct {
		name    string
		probe   error
		suspend bool
	}{
		{"no answer", fmt.Errorf("Linker Helper: %w", &url.Error{Op: "Post", URL: "http://helper/info", Err: context.DeadlineExceeded}), false},
		{"answered without support", errors.New("fixture: not supported"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			helper := &namedTestCore{supported: true}
			both := dual.New(&namedTestCore{}, helper)
			s, err := New(Config{Home: t.TempDir(), Core: both, SystemProxy: nopProxy{}})
			if err != nil {
				t.Fatal(err)
			}
			p := s.prof.Clone()
			p.TUN = true
			p.DNS.Servers = []profile.DNSServer{{Name: "work", URL: "https://192.0.2.1", Via: "REJECT"}}
			p.DNS.Policy = []profile.DNSPolicy{{Match: "work.test", Resolver: "work"}}
			b, _ := p.Marshal()
			if _, err := s.PutProfile(api.Profile{YAML: string(b)}); err != nil {
				t.Fatal(err)
			}
			if _, err := s.Start(api.StartRequest{}); err != nil || !both.Remoted() {
				t.Fatalf("start fixture Helper: %v", err)
			}
			s.bg.wg.Wait()
			helper.infoErr = tc.probe
			s.mu.Lock()
			err = s.reloadLocked("network changed", false)
			suspended := s.dnsReloadSuspended
			s.mu.Unlock()
			if err == nil {
				t.Fatal("reload succeeded without the Helper's answer")
			}
			if suspended != tc.suspend || (helper.suspended == 1) != tc.suspend || helper.running == tc.suspend {
				t.Fatalf("suspend=%v (Helper suspended %d, running %v), want %v", suspended, helper.suspended, helper.running, tc.suspend)
			}
		})
	}
}

// newNamedHelperService runs a named DNS profile (rules, when given) in
// enhanced mode on a fixture Helper, with a clock the test moves.
func newNamedHelperService(t *testing.T, rules []string) (*Service, *namedTestCore, *namedTestCore, *testClock) {
	t.Helper()
	local, helper := &namedTestCore{}, &namedTestCore{supported: true}
	both := dual.New(local, helper)
	s, err := New(Config{Home: t.TempDir(), Core: both, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	clock := &testClock{now: time.Date(2026, 12, 1, 10, 0, 0, 0, time.Local)}
	s.clock = clock.Now
	p := s.prof.Clone()
	p.TUN = true
	p.DNS.Servers = []profile.DNSServer{{Name: "work", URL: "https://192.0.2.1", Via: "REJECT"}}
	p.DNS.Policy = []profile.DNSPolicy{{Match: "work.test", Resolver: "work"}}
	if rules != nil {
		p.Rules = rules
	}
	b, _ := p.Marshal()
	if _, err := s.PutProfile(api.Profile{YAML: string(b)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(api.StartRequest{}); err != nil || !both.Remoted() {
		t.Fatalf("start fixture Helper: %v", err)
	}
	s.bg.wg.Wait()
	return s, local, helper, clock
}

func reloadPendingOf(s *Service) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reloadPending != nil
}

func lastConfig(c *namedTestCore) string {
	if len(c.cfgs) == 0 {
		return ""
	}
	return c.cfgs[len(c.cfgs)-1]
}

var errFixtureUnreachable = fmt.Errorf("Linker Helper: %w", &url.Error{Op: "Post", URL: "http://helper/info", Err: context.DeadlineExceeded})

// A network change whose reload the Helper does not answer for (its status
// or its capability RPC) is not lost: it is retried after a growing delay,
// loads the network then in force once, and never stops or suspends the
// core meanwhile.
func TestNamedDNSNetworkReloadWaitsForHelper(t *testing.T) {
	for _, tc := range []struct {
		name string
		fail func(*namedTestCore, error)
	}{
		{"status RPC", func(h *namedTestCore, err error) { h.statusErr = err }},
		{"capability RPC", func(h *namedTestCore, err error) { h.capErr = err }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A SUBNET rule: every network change reloads.
			s, _, helper, clock := newNamedHelperService(t, []string{"SUBNET,ROUTER:192.168.1.1,DIRECT", "MATCH,DIRECT"})
			s.setNetwork(cafeNet)
			starts, loaded := helper.starts, lastConfig(helper)
			tc.fail(helper, errFixtureUnreachable)
			s.setNetwork(homeNet)
			if helper.starts != starts || helper.suspended != 0 || helper.stops != 0 || !helper.running || s.dnsReloadSuspended {
				t.Fatalf("unanswered reload changed the core: starts %d/%d suspended %d stops %d", helper.starts, starts, helper.suspended, helper.stops)
			}
			if !reloadPendingOf(s) || !strings.Contains(s.Status().LastError, "not applied yet") {
				t.Fatalf("the network change was not kept for a retry: %q", s.Status().LastError)
			}
			s.tempTick() // the first delay is not over
			clock.Add(reloadRetryFirst)
			s.tempTick() // still no answer: the delay doubles
			if helper.starts != starts || helper.suspended != 0 || helper.stops != 0 {
				t.Fatal("an unanswered retry reloaded, stopped or suspended the core")
			}
			tc.fail(helper, nil)
			clock.Add(reloadRetryFirst)
			s.tempTick()
			if helper.starts != starts {
				t.Fatal("retried before its delay")
			}
			clock.Add(reloadRetryFirst)
			s.tempTick()
			if helper.starts != starts+1 || lastConfig(helper) == loaded {
				t.Fatalf("the retry did not load the new network: starts %d/%d", helper.starts, starts)
			}
			if reloadPendingOf(s) || s.Status().LastError != "" {
				t.Fatalf("a loaded retry stayed pending: %q", s.Status().LastError)
			}
			clock.Add(reloadRetryMax)
			s.tempTick()
			if helper.starts != starts+1 {
				t.Fatal("reloaded again without a change")
			}
		})
	}
}

// Temporary rules that end, or are removed, while the Helper does not say
// whether its core runs are reloaded once it answers; an explicit stop, or
// a core known to have stopped, is never started by the retry.
func TestNamedDNSTempRuleReloadWaitsForHelperStatus(t *testing.T) {
	addTemp := func(t *testing.T, s *Service, domain string) string {
		t.Helper()
		ch, err := s.RouteSite(api.SiteRouteRequest{Domain: domain, Via: "direct", Temporary: api.Temporary{For: "1h"}})
		if err != nil || ch.TemporaryRule == nil {
			t.Fatalf("temporary rule for %s: %v", domain, err)
		}
		return ch.TemporaryRule.ID
	}
	t.Run("expiry and removal", func(t *testing.T) {
		s, _, helper, clock := newNamedHelperService(t, nil)
		addTemp(t, s, "expiring.example.com")
		if !strings.Contains(lastConfig(helper), "expiring.example.com") {
			t.Fatal("fixture: the temporary rule was not loaded")
		}
		starts := helper.starts
		helper.statusErr = errors.New("fixture status RPC failed")
		clock.Add(time.Hour)
		s.tempTick()
		if helper.starts != starts || helper.stops != 0 || helper.suspended != 0 || len(s.TempRules().Rules) != 0 {
			t.Fatal("an expiry the Helper did not answer for changed the core or kept the rule")
		}
		if !reloadPendingOf(s) || !strings.Contains(s.Status().LastError, "temporary rules ended") {
			t.Fatalf("the expiry was not kept for a retry: %q", s.Status().LastError)
		}
		clock.Add(reloadRetryFirst)
		s.tempTick()
		if helper.starts != starts {
			t.Fatal("reloaded without the Helper's status")
		}
		helper.statusErr = nil
		clock.Add(2 * reloadRetryFirst)
		s.tempTick()
		if helper.starts != starts+1 || strings.Contains(lastConfig(helper), "expiring.example.com") || reloadPendingOf(s) || s.Status().LastError != "" {
			t.Fatalf("the ended rule was not unloaded once: starts %d/%d", helper.starts, starts)
		}

		id := addTemp(t, s, "removed.example.com")
		starts = helper.starts
		helper.statusErr = errors.New("fixture status RPC failed")
		ch, err := s.RemoveTemp(api.TempChange{ID: id})
		if err == nil || !ch.Applied || len(s.TempRules().Rules) != 0 || helper.starts != starts || !reloadPendingOf(s) {
			t.Fatalf("removal without the Helper's status: applied %v err %v", ch.Applied, err)
		}
		helper.statusErr = nil
		clock.Add(reloadRetryFirst)
		s.tempTick()
		if helper.starts != starts+1 || strings.Contains(lastConfig(helper), "removed.example.com") || reloadPendingOf(s) {
			t.Fatal("the kept removal was not loaded once the Helper answered")
		}
	})
	t.Run("explicit stop", func(t *testing.T) {
		s, _, helper, clock := newNamedHelperService(t, nil)
		addTemp(t, s, "stopped.example.com")
		starts := helper.starts
		helper.statusErr = errors.New("fixture status RPC failed")
		clock.Add(time.Hour)
		s.tempTick()
		if !reloadPendingOf(s) {
			t.Fatal("fixture: no pending reload")
		}
		if _, err := s.Stop(); err != nil || reloadPendingOf(s) {
			t.Fatalf("explicit stop kept the pending reload: %v", err)
		}
		helper.statusErr = nil
		clock.Add(reloadRetryMax)
		s.tempTick()
		if helper.starts != starts || helper.running {
			t.Fatal("a stopped core was started by the retry")
		}
	})
	t.Run("known stopped", func(t *testing.T) {
		s, _, helper, clock := newNamedHelperService(t, nil)
		addTemp(t, s, "gone.example.com")
		starts := helper.starts
		helper.statusErr = errors.New("fixture status RPC failed")
		clock.Add(time.Hour)
		s.tempTick()
		// The Helper answers again, its core has stopped meanwhile.
		helper.statusErr, helper.running = nil, false
		clock.Add(reloadRetryFirst)
		s.tempTick()
		if helper.starts != starts || helper.running || reloadPendingOf(s) || s.Status().LastError != "" {
			t.Fatalf("a core known to be stopped was started, or the retry stayed: starts %d/%d", helper.starts, starts)
		}
	})
}

// A temporary rule that cannot be loaded because the Helper did not answer
// is put back (and saved so), and no reload is scheduled for it.
func TestNamedDNSAddTempRolledBackIsNotRetried(t *testing.T) {
	for _, tc := range []struct {
		name string
		fail func(*namedTestCore, error)
	}{
		{"status RPC", func(h *namedTestCore, err error) { h.statusErr = err }},
		{"capability RPC", func(h *namedTestCore, err error) { h.capErr = err }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _, helper, clock := newNamedHelperService(t, nil)
			starts := helper.starts
			tc.fail(helper, errFixtureUnreachable)
			_, err := s.RouteSite(api.SiteRouteRequest{Domain: "rolled.example.com", Via: "direct", Temporary: api.Temporary{For: "1h"}})
			var e *api.Error
			if !errors.As(err, &e) || e.Code != api.CodeUnavailable || len(s.TempRules().Rules) != 0 || helper.starts != starts {
				t.Fatalf("unloaded temporary rule kept: %v", err)
			}
			if saved, _ := os.ReadFile(s.statePath()); strings.Contains(string(saved), "rolled.example.com") {
				t.Fatal("the rolled-back rule is still saved")
			}
			if reloadPendingOf(s) {
				t.Fatal("a reload was scheduled for a change that was not kept")
			}
			tc.fail(helper, nil)
			clock.Add(reloadRetryMax)
			s.tempTick()
			if helper.starts != starts {
				t.Fatal("the rolled-back change caused a reload")
			}
		})
	}
}

// While a reload waits, the running core may still carry an earlier
// network's picks: capturing selections must not take them as the person's.
func TestCaptureSelectionSkipsStaleOverlayPicks(t *testing.T) {
	s, c, _ := newPolicyService(t) // the person picked hk
	s.mu.Lock()
	defer s.mu.Unlock()
	c.sel["Proxy"] = "jp" // an earlier network policy's pick, still live
	s.reloadPending = &pendingReload{staleSel: map[string]string{"Proxy": "jp"}}
	s.captureSelection()
	if got := s.st.Selected["Proxy"]; got != "hk" {
		t.Fatalf("a stale overlay pick was saved as the person's: %q", got)
	}
	s.reloadPending = nil
	s.captureSelection()
	if got := s.st.Selected["Proxy"]; got != "jp" {
		t.Fatalf("a live pick was not captured: %q", got)
	}
}

// The configuration check runs in this process: an error that wraps a URL
// or timeout error is a rejected configuration, not an unanswered Helper,
// and a reload fails closed for named DNS as before.
func TestNamedDNSLocalCheckURLErrorIsRejectedConfig(t *testing.T) {
	s, local, helper, clock := newNamedHelperService(t, nil)
	local.check = func([]byte) error {
		return fmt.Errorf("fixture: %w", &url.Error{Op: "parse", URL: "fixture", Err: context.DeadlineExceeded})
	}
	s.mu.Lock()
	err := s.reloadLocked("network changed", false)
	suspended, pending := s.dnsReloadSuspended, s.reloadPending != nil
	s.mu.Unlock()
	var e *api.Error
	if err == nil || isHelperStateUnknown(err) || !errors.As(err, &e) || e.Code != api.CodeInvalid {
		t.Fatalf("local check error not a rejected configuration: %v", err)
	}
	if !suspended || helper.suspended != 1 || pending {
		t.Fatalf("rejected configuration did not fail closed: suspended %v (Helper %d), pending %v", suspended, helper.suspended, pending)
	}
	starts := helper.starts
	clock.Add(reloadRetryMax)
	s.tempTick()
	if helper.starts != starts {
		t.Fatal("a rejected configuration was retried")
	}
}
