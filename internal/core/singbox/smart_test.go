package singbox

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/core"
	M "github.com/sagernet/sing/common/metadata"
)

// TestEndToEndSmart: a smart group in the real core moves off a member
// that starts refusing connections, says why, and reports scores.
func TestEndToEndSmart(t *testing.T) {
	if os.Getenv("LINKER_SKIP_E2E") != "" {
		t.Skip("LINKER_SKIP_E2E set")
	}
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/generate_204" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_, _ = io.WriteString(w, "ok")
	}))
	defer backend.Close()
	portA, serverA := serverOnFreePort(t, "sm-secret")
	portB, serverB := serverOnFreePort(t, "sm-secret")
	mixed := freePort(t)
	// A long interval: after the first check, only real connections tell
	// the group that A stopped working.
	y := fmt.Sprintf(`
mode: rule
listen: 127.0.0.1:%d
dns: {remote: [], direct: [system]}
test_url: %s/generate_204
proxies:
  - {name: A, type: shadowsocks, server: 127.0.0.1, port: %d, method: aes-128-gcm, password: sm-secret}
  - {name: B, type: shadowsocks, server: 127.0.0.1, port: %d, method: aes-128-gcm, password: sm-secret}
groups:
  - {name: Smart, type: smart, proxies: [A, B], interval: 1h, timeout: 2000}
rules:
  - MATCH,Smart
`, mixed, backend.URL, portA, portB)
	cfg := compileProfile(t, y, compile.Options{})
	if !strings.Contains(string(cfg), `"type": "linker-smart"`) {
		t.Fatalf("not compiled as linker-smart:\n%s", cfg)
	}
	c := New()
	if err := c.Start(cfg); err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	pu, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", mixed))
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(pu), DisableKeepAlives: true}, Timeout: 3 * time.Second}
	state := func() core.GroupState {
		gs, err := c.Groups()
		if err != nil {
			t.Fatal(err)
		}
		for _, g := range gs {
			if g.Name == "Smart" {
				return g
			}
		}
		t.Fatal("group Smart missing")
		return core.GroupState{}
	}
	waitFor := func(what string, ok func(core.GroupState) bool) core.GroupState {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			if resp, err := client.Get(backend.URL); err == nil {
				resp.Body.Close()
			}
			if g := state(); ok(g) {
				return g
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("%s: %+v", what, state())
		return core.GroupState{}
	}
	// Both tested and scored; the group is on the first member that tested
	// good (either may answer first), and says so.
	g := waitFor("both tested", func(g core.GroupState) bool {
		return (g.Now == "A" || g.Now == "B") && g.Scores["A"].Samples > 0 && g.Scores["B"].Samples > 0
	})
	b, err := c.running()
	if err != nil {
		t.Fatal(err)
	}
	ob, _ := b.Outbound().Outbound("Smart")
	sm := ob.(*smart)
	// Real connections are samples too, so both members can have one while
	// the first health check is still running. Let that round finish: if it
	// ran on past the stop below, its failed test would take the member down
	// before any request reached it.
	waitFor("the first check done", func(core.GroupState) bool {
		sm.mu.Lock()
		defer sm.mu.Unlock()
		for i := range sm.members {
			if !slices.ContainsFunc(sm.hist[i].results, func(r smartResult) bool { return r.test }) {
				return false
			}
		}
		return !sm.checking
	})
	g = state()
	cur, other := g.Now, map[string]string{"A": "B", "B": "A"}[g.Now]
	if g.Type != "smart" || g.LastSwitch == nil || g.LastSwitch.From != "" || g.LastSwitch.To != cur || g.Scores[cur].Score <= 0 || g.Scores[cur].SuccessRate != 1 || g.Scores[cur].Down {
		t.Fatalf("start: %+v (switch %+v)", g, g.LastSwitch)
	}
	// The backend's destination keeps its own member: requests sent before
	// the first check decided raced, and the winner may be the other one.
	// Stop the member it is on; that is the one whose failures it sees.
	bu, _ := url.Parse(backend.URL)
	key := smartDestKey(nil, M.ParseSocksaddr(bu.Host))
	sm.mu.Lock()
	dcur := ""
	if d := sm.dests.peek(key); d != nil && d.cur >= 0 {
		dcur = sm.members[d.cur].Tag()
	}
	sm.mu.Unlock()
	if dcur == "" {
		t.Fatalf("destination %s has no member", key)
	}

	// An open connection's chain ends with the member it went through,
	// not with the group (which picks per destination).
	tunnel, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", mixed))
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintf(tunnel, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", bu.Host, bu.Host)
	if line, err := bufio.NewReader(tunnel).ReadString('\n'); err != nil || !strings.Contains(line, " 200") {
		t.Fatalf("CONNECT: %q %v", line, err)
	}
	// The mixed inbound answers CONNECT before it dials: wait for the dial.
	var chain []string
	ended := func() bool { return len(chain) > 1 && chain[len(chain)-2] == "Smart" }
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline) && !ended(); time.Sleep(50 * time.Millisecond) {
		conns, err := c.Connections()
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range conns {
			if x.DestPort == bu.Port() && len(x.Chain) > 0 && slices.Contains(x.Chain, "Smart") {
				chain = x.Chain
			}
		}
	}
	// Its own race decides which (usually dcur; the other when dcur was
	// slow to connect).
	if len(chain) < 2 || chain[len(chain)-2] != "Smart" || (chain[len(chain)-1] != "A" && chain[len(chain)-1] != "B") {
		t.Fatalf("chain %v, want it to end Smart, then A or B", chain)
	}
	_ = tunnel.Close()

	// A starts refusing connections. Each request still gets through: the
	// destination leaves A at its first failure (and that connection
	// falls back to B at once). One destination failing does not take A
	// down for the whole group; a failed health check does, and the
	// switch says why, naming members only.
	_ = map[string]*Core{"A": serverA, "B": serverB}[dcur].Stop()
	for range 5 {
		resp, err := client.Get(backend.URL)
		if err != nil {
			t.Fatalf("a request failed while the other member works: %v", err)
		}
		resp.Body.Close()
	}
	if a := state().Scores[dcur]; a.Failures < 1 {
		t.Fatalf("%s's failure not counted: %+v", dcur, a)
	}
	if _, err := sm.URLTest(t.Context()); err != nil {
		t.Fatal(err)
	}
	if dcur != cur {
		// The group was not on the stopped member: it stays, and the
		// stopped one is down.
		g = waitFor("the check failed", func(g core.GroupState) bool { return g.Scores[dcur].Down })
		if g.Now != cur {
			t.Fatalf("group left %s for %s", cur, g.Now)
		}
		return
	}
	g = waitFor("the check failed", func(g core.GroupState) bool { return g.Now == other })
	sw := g.LastSwitch
	if sw == nil || sw.From != cur || sw.To != other {
		t.Fatalf("switch: %+v", sw)
	}
	if !strings.Contains(sw.Reason, cur+" ") || strings.Contains(sw.Reason, "127.0.0.1") {
		t.Fatalf("reason: %q", sw.Reason)
	}
	if a := g.Scores[cur]; !a.Down {
		t.Fatalf("%s not down: %+v", cur, a)
	}
	// Traffic keeps flowing through B.
	resp, err := client.Get(backend.URL)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
}
