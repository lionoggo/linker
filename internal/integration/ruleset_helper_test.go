//go:build darwin || linux

package integration

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/core/dual"
	"github.com/chenhg5/linker/internal/core/remote"
	"github.com/chenhg5/linker/internal/core/singbox"
	"github.com/chenhg5/linker/internal/daemon"
	"github.com/chenhg5/linker/internal/helper"
)

// helperLists is a harness whose core runs in the Linker Helper with
// rejecting rule lists L0, L1, ... served from contents. The Helper is the
// real one (it hands its core private copies of the files) and so is the
// core in it; only the TUN interface, which needs root, is left out.
type helperLists struct {
	*harness
	mu       sync.Mutex
	contents []string
}

func (l *helperLists) set(i int, content string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.contents[i] = content
}

// update updates every list and checks whether the core started over.
func (l *helperLists) update(reload string) api.RuleSetUpdateResult {
	l.t.Helper()
	res, err := l.svc.UpdateRuleSets(context.Background(), api.RuleSetUpdate{})
	if err != nil || len(res.Results) != len(l.contents) || res.Reload != reload {
		l.t.Fatalf("update: %+v %v, want reload %s", res, err, reload)
	}
	for _, r := range res.Results {
		if r.Error != "" {
			l.t.Fatalf("update: %+v", r)
		}
	}
	return res
}

// newHelperLists starts it; with old, the Helper is one from before
// core.FeatureRuleSetUpdate.
func newHelperLists(t *testing.T, old bool, contents ...string) *helperLists {
	t.Helper()
	if old {
		features := core.HelperFeatures
		t.Cleanup(func() { core.HelperFeatures = features })
		core.HelperFeatures = slices.DeleteFunc(slices.Clone(features), func(f string) bool { return f == core.FeatureRuleSetUpdate })
	}
	dir, err := os.MkdirTemp("", "lh") // short: a unix socket path has a limit
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")

	l := &helperLists{contents: slices.Clone(contents)}
	lists := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var i int
		_, _ = fmt.Sscanf(r.URL.Path, "/%d", &i)
		l.mu.Lock()
		defer l.mu.Unlock()
		_, _ = w.Write([]byte(l.contents[i]))
	}))
	t.Cleanup(lists.Close)

	harnessConfig = func(cfg *daemon.Config) {
		prof := filepath.Join(cfg.Home, "profile.yaml")
		b, err := os.ReadFile(prof)
		if err != nil {
			t.Fatal(err)
		}
		sets, rules := "rule_sets:\n", ""
		for i := range contents {
			sets += fmt.Sprintf("  - {name: L%d, url: %q, format: list}\n", i, fmt.Sprintf("%s/%d", lists.URL, i))
			rules += fmt.Sprintf("  - RULE-SET,L%d,REJECT\n", i)
		}
		text := sets + strings.Replace(string(b), "  - MATCH,Proxy\n", rules+"  - MATCH,Proxy\n", 1)
		if err := os.WriteFile(prof, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() {
			done <- helper.Serve(ctx, helper.Options{Socket: sock, Dir: filepath.Join(dir, "state"), OwnerUID: os.Getuid(), OwnerHome: cfg.Home, Core: singbox.New()})
		}()
		t.Cleanup(func() { cancel(); <-done })
		h := remote.Dial(sock)
		for i := 0; h.Ping(ctx) != nil; i++ {
			if i > 200 {
				t.Fatal("the helper does not answer")
			}
			time.Sleep(10 * time.Millisecond)
		}
		// Enhanced mode turned off keeps the core in the Helper while it
		// runs (wantRemote): start from there, so no TUN is needed.
		d := dual.New(singbox.New(), h)
		if err := d.UseRemote(true); err != nil {
			t.Fatal(err)
		}
		if err := h.Start([]byte(`{}`)); err != nil {
			t.Fatal(err)
		}
		cfg.Core = d
	}
	defer func() { harnessConfig = nil }()
	l.harness = newHarness(t)
	if _, err := l.svc.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	l.update("reloaded") // the first copies
	return l
}

// echoVia opens a connection through the proxy to an echo server and
// returns a check that it still works.
func echoVia(t *testing.T, port int) (check func() error) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(c, c); c.Close() }()
		}
	}()
	c, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", ln.Addr(), ln.Addr())
	r := bufio.NewReader(c)
	resp, err := http.ReadResponse(r, nil)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("CONNECT: %+v %v", resp, err)
	}
	return func() error {
		_ = c.SetDeadline(time.Now().Add(3 * time.Second))
		if _, err := io.WriteString(c, "ping\n"); err != nil {
			return err
		}
		if line, err := r.ReadString('\n'); err != nil || line != "ping\n" {
			return fmt.Errorf("read %q: %w", line, err)
		}
		return nil
	}
}

func okServer(t *testing.T) (url string) {
	t.Helper()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ok")) }))
	t.Cleanup(site.Close)
	return site.URL
}

const loopbackList = "DOMAIN,127.0.0.1\nIP-CIDR,127.0.0.0/8\n"

// #361: with the core in the Linker Helper, a rule list whose contents
// change must take effect without restarting Linker by hand, and without
// ending a connection that is open.
func TestHelperCoreUsesUpdatedRuleList(t *testing.T) {
	h := newHelperLists(t, false, loopbackList)
	site := okServer(t)
	if body, err := fetchVia(h.mixed, site); err == nil {
		t.Fatalf("the list does not reject yet: %q", body)
	}
	h.update("none") // nothing new

	h.set(0, "DOMAIN,elsewhere.example\n")
	h.update("none")
	if body, err := fetchVia(h.mixed, site); err != nil || body != "ok" {
		t.Fatalf("the core still matches the old list: %q %v", body, err)
	}
	open := echoVia(t, h.mixed)
	if err := open(); err != nil {
		t.Fatal(err)
	}
	h.set(0, loopbackList)
	h.update("none")
	if body, err := fetchVia(h.mixed, site); err == nil {
		t.Fatalf("the core still matches the old list: %q", body)
	}
	if err := open(); err != nil {
		t.Fatalf("the connection from before the update: %v", err)
	}
	if !h.svc.Status().Running {
		t.Fatal("the core stopped")
	}
}

// With a Helper from before in-place updates the core starts over, as it
// did, and the list takes effect.
func TestOlderHelperCoreUsesUpdatedRuleList(t *testing.T) {
	h := newHelperLists(t, true, loopbackList)
	site := okServer(t)
	if !h.svc.RuleSets().HelperOutdated {
		t.Error("the Helper does not count as outdated")
	}
	h.update("none") // nothing new
	h.set(0, "DOMAIN,elsewhere.example\n")
	if res := h.update("reloaded"); !slices.Equal(res.ReloadFor, []string{"L0"}) {
		t.Fatalf("%+v", res)
	}
	if body, err := fetchVia(h.mixed, site); err != nil || body != "ok" {
		t.Fatalf("the core still matches the old list: %q %v", body, err)
	}
}

// 43 lists at once, as many as a full profile has: every one takes effect
// and the core does not start over.
func TestManyRuleListsAreUpdatedInPlace(t *testing.T) {
	const n = 43
	sites, contents := make([]string, n), make([]string, n)
	for i := range n {
		sites[i], contents[i] = okServer(t), fmt.Sprintf("DOMAIN,old%d.example\n", i)
	}
	h := newHelperLists(t, false, contents...)
	// reachable checks every site at once, new connections each.
	reachable := func(want bool) {
		t.Helper()
		var wg sync.WaitGroup
		for i, site := range sites {
			wg.Go(func() {
				if _, err := fetchVia(h.mixed, site); (err == nil) != want {
					t.Errorf("site %d: reachable %v, want %v (%v)", i, err == nil, want, err)
				}
			})
		}
		wg.Wait()
	}
	reachable(true)
	open := echoVia(t, h.mixed)
	for i, site := range sites {
		h.set(i, "DST-PORT,"+site[strings.LastIndex(site, ":")+1:]+"\n")
	}
	start := time.Now()
	h.update("none")
	t.Logf("%d lists updated in %v", n, time.Since(start))
	reachable(false)
	if err := open(); err != nil {
		t.Fatalf("the connection from before the update: %v", err)
	}
	if t.Failed() {
		return
	}
	for i := range n {
		h.set(i, contents[i])
	}
	h.update("none")
	reachable(true)
}
