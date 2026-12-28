package singbox

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/core"
	"github.com/sagernet/sing-box/protocol/group"
)

// laggyRelay forwards TCP to 127.0.0.1:to, holding each new connection
// for *lag first: a line whose speed the test sets.
func laggyRelay(t *testing.T, to int, lag *atomic.Int64) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				time.Sleep(time.Duration(lag.Load()))
				up, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", to))
				if err != nil {
					return
				}
				defer up.Close()
				go func() { _, _ = io.Copy(up, c) }()
				_, _ = io.Copy(c, up)
			}()
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port
}

// After a speed test the user runs, "Automatic" (smart) uses the fastest
// line of the results, even within its cooldown and margin, and a
// url-test group chooses again from them (#Glenn: on iOS the automatic
// line was usually not the fastest one just shown). A test Linker runs by
// itself only adds to what the smart group knows.
func TestSpeedTestMovesAutomaticGroupsToTheFastestLine(t *testing.T) {
	if os.Getenv("LINKER_SKIP_E2E") != "" {
		t.Skip("LINKER_SKIP_E2E set")
	}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer backend.Close()
	portA, _ := serverOnFreePort(t, "e2e-secret")
	portB, _ := serverOnFreePort(t, "e2e-secret")
	var lagA, lagB atomic.Int64
	lagB.Store(int64(300 * time.Millisecond)) // A is faster at first
	relayA, relayB := laggyRelay(t, portA, &lagA), laggyRelay(t, portB, &lagB)
	mixed := freePort(t)
	c := New()
	if err := c.Start(compileProfile(t, fmt.Sprintf(`
mode: rule
listen: 127.0.0.1:%d
test_url: %s/generate_204
dns: {remote: [], direct: [system]}
proxies:
  - {name: A, type: shadowsocks, server: 127.0.0.1, port: %d, method: aes-128-gcm, password: e2e-secret}
  - {name: B, type: shadowsocks, server: 127.0.0.1, port: %d, method: aes-128-gcm, password: e2e-secret}
groups:
  - {name: Proxy, type: select, proxies: [Auto, Tested, A, B]}
  - {name: Auto, type: smart, proxies: [A, B]}
  - {name: Tested, type: url-test, proxies: [A, B]}
rules:
  - MATCH,Proxy
`, mixed, backend.URL, relayA, relayB), compile.Options{})); err != nil {
		t.Fatal(err)
	}
	defer c.Stop()

	state := func(name string) core.GroupState {
		t.Helper()
		groups, err := c.Groups()
		if err != nil {
			t.Fatal(err)
		}
		for _, g := range groups {
			if g.Name == name {
				return g
			}
		}
		t.Fatalf("no %s in %+v", name, groups)
		return core.GroupState{}
	}
	// Both groups' own first checks, to the end: on A. A check still
	// running when the lags change below would store B's old 300 ms over
	// the speed test's results (the url-test group writes all of its
	// results when its check ends), and "Selected" alone says nothing:
	// Auto takes A as soon as A answers, and the url-test group shows A
	// from the shared history before it has checked anything.
	deadline := time.Now().Add(15 * time.Second)
	for {
		sc := state("Auto").Scores
		if state("Auto").Selected == "A" && sc["A"].Samples > 0 && sc["B"].Samples > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("Auto's first check: on %q, scores %+v", state("Auto").Selected, sc)
		}
		time.Sleep(50 * time.Millisecond)
	}
	c.mu.Lock()
	ob, _ := c.box.Outbound().Outbound("Tested")
	c.mu.Unlock()
	tested := ob.(*group.URLTest)
	for {
		// A check of its own already running makes this return at once
		// with nothing; one that ran here ends with no other running.
		// It can still end on B: the group chooses from the history it
		// shares with Auto, which drops a line whose check failed, and a
		// loaded machine can make one measurement of A slow. Check again
		// until the group is on A.
		res, err := tested.URLTest(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		got := state("Tested").Selected
		if len(res) > 0 && got == "A" {
			break
		}
		if len(res) > 0 {
			t.Logf("url-test on %q after a check with %v; checking again", got, res)
		}
		if time.Now().After(deadline) {
			t.Fatalf("url-test on %q after its checks, want A (last check: %v)", got, res)
		}
		time.Sleep(50 * time.Millisecond)
	}
	// The groups' own checks run every 3 minutes, and Auto just switched
	// (a 5 minute cooldown): from here on only the speed tests below move
	// them.
	test := func(ctx context.Context) []core.Delay {
		t.Helper()
		res, err := c.Test(ctx, []string{"A", "B"}, backend.URL+"/generate_204", 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range res {
			if d.Error != "" {
				t.Fatalf("%s: %s", d.Name, d.Error)
			}
		}
		return res
	}

	// B becomes the faster line; the user runs a speed test.
	lagA.Store(int64(400 * time.Millisecond))
	lagB.Store(0)
	res := test(core.UserTest(context.Background()))
	if ms := map[string]int{res[0].Name: res[0].MS, res[1].Name: res[1].MS}; ms["B"] >= ms["A"] {
		t.Fatalf("B is not faster in the test: %+v", res)
	}
	auto := state("Auto")
	if auto.Selected != "B" {
		t.Fatalf("Automatic stays on %q after a speed test where B is fastest: %+v", auto.Selected, res)
	}
	if sw := auto.LastSwitch; sw == nil || sw.From != "A" || sw.To != "B" || !strings.Contains(sw.Reason, "fastest in a speed test") || sw.Failover {
		t.Fatalf("switch: %+v", sw)
	}
	if got := state("Tested").Selected; got != "B" {
		t.Fatalf("url-test stays on %q after a speed test where B is 400 ms faster", got)
	}

	// A is faster again, but this test is Linker's own: Automatic keeps B
	// (its cooldown and margin), the url-test group chooses as after its
	// own check.
	lagA.Store(0)
	lagB.Store(int64(400 * time.Millisecond))
	test(context.Background())
	if got := state("Auto").Selected; got != "B" {
		t.Fatalf("Automatic moved to %q after a test Linker ran by itself", got)
	}
	if got := state("Tested").Selected; got != "A" {
		t.Fatalf("url-test stays on %q after a test where A is 400 ms faster", got)
	}
}

// The smart group's rules for a speed test, without a core.
func TestSmartSpeedTested(t *testing.T) {
	ok := func(ms uint16) speedTest { return speedTest{ms: ms, ok: true} }
	newGroup := func() *testSmart {
		ts := newTestSmart(t, newDestMember("A", nil), newDestMember("B", nil), newDestMember("C", nil))
		ts.seed(100, 200, 300) // on A, which just became the member
		if ts.cur != 0 {
			t.Fatalf("seeded on %d", ts.cur)
		}
		return ts
	}
	for _, tc := range []struct {
		name string
		res  map[string]speedTest
		user bool
		want string
	}{
		{"the user's test: the fastest, within the cooldown", map[string]speedTest{"A": ok(300), "B": ok(250), "C": ok(90)}, true, "C"},
		{"a tie keeps the current line", map[string]speedTest{"A": ok(90), "B": ok(90)}, true, "A"},
		{"the current line was not tested: nothing to compare", map[string]speedTest{"B": ok(50), "C": ok(60)}, true, "A"},
		{"one line tested", map[string]speedTest{"A": ok(500)}, true, "A"},
		{"Linker's own test: cooldown and margin as usual", map[string]speedTest{"A": ok(300), "C": ok(90)}, false, "A"},
		{"the current line failed: the fastest that answered", map[string]speedTest{"A": {}, "B": ok(250), "C": ok(90)}, true, "C"},
		{"the current line failed in Linker's own test: the group leaves it", map[string]speedTest{"A": {}, "B": ok(80)}, false, "B"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ts := newGroup()
			ts.speedTested(tc.res, ts.clock, tc.user)
			if got := ts.tags[ts.cur]; got != tc.want {
				t.Fatalf("on %s, want %s (last switch %+v)", got, tc.want, ts.last)
			}
		})
	}
}
