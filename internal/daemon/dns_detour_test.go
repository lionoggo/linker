package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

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
	startErr, infoErr           error
	starts, suspended, stops    int
}

func (*namedTestCore) Check([]byte) error                 { return nil }
func (c *namedTestCore) Running() bool                    { return c.running && c.infoErr == nil }
func (c *namedTestCore) Ping(context.Context) error       { return c.infoErr }
func (*namedTestCore) LinkerVersion() string              { return "fixture-previous-version" }
func (*namedTestCore) Groups() ([]core.GroupState, error) { return nil, nil }
func (*namedTestCore) Select(string, string) error        { return nil }
func (c *namedTestCore) RunningContext(context.Context) (bool, error) {
	return c.running, c.infoErr
}
func (c *namedTestCore) SupportsNamedDNSContext(context.Context) (bool, error) {
	return c.supported, c.infoErr
}
func (c *namedTestCore) Start([]byte) error {
	c.starts++
	if c.startErr != nil {
		return c.startErr
	}
	c.running = true
	return nil
}
func (c *namedTestCore) SuspendDNSReload() error {
	c.running = false
	c.suspended++
	return nil
}
func (c *namedTestCore) Stop() error {
	c.running, c.heldDNS = false, false
	c.stops++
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
