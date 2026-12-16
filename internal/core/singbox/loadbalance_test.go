package singbox

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/compile"

	M "github.com/sagernet/sing/common/metadata"
)

func TestHashKey(t *testing.T) {
	cases := map[string]M.Socksaddr{
		"example.co.uk": M.ParseSocksaddrHostPort("www.example.co.uk", 443),
		"github.com":    M.ParseSocksaddrHostPort("api.github.com", 443),
		"1.2.3.4":       M.SocksaddrFrom(netip.MustParseAddr("::ffff:1.2.3.4"), 443),
		"localhost":     M.ParseSocksaddrHostPort("localhost", 80),
	}
	for want, d := range cases {
		if got := hashKey(d); got != want {
			t.Errorf("hashKey(%v) = %q, want %q", d, got, want)
		}
	}
}

func TestRendezvousStableAndMinimalMoves(t *testing.T) {
	tags := []string{"HK", "JP", "US", "SG"}
	keys := []string{}
	for i := 0; i < 400; i++ {
		keys = append(keys, "site"+string(rune('a'+i%26))+string(rune('a'+i/26))+".com")
	}
	count := map[string]int{}
	for _, k := range keys {
		a, b := rendezvous(k, tags), rendezvous(k, tags)
		if a != b {
			t.Fatal("not stable")
		}
		count[tags[a]]++
	}
	for _, tag := range tags {
		if count[tag] < 50 {
			t.Fatalf("uneven spread %v", count)
		}
	}
	// Drop JP: only JP's keys move.
	without := []string{"HK", "US", "SG"}
	for _, k := range keys {
		before := tags[rendezvous(k, tags)]
		after := without[rendezvous(k, without)]
		if before != "JP" && before != after {
			t.Fatalf("%s moved from %s to %s", k, before, after)
		}
	}
}

// TestEndToEndLoadBalanceAndChain runs real traffic through a load-balance
// group and through nodes chained via other nodes.
func TestEndToEndLoadBalanceAndChain(t *testing.T) {
	if os.Getenv("LINKER_SKIP_E2E") != "" {
		t.Skip("LINKER_SKIP_E2E set")
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/generate_204" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_, _ = io.WriteString(w, "ok")
	})
	// One backend per route, told apart by port.
	spread, chained, dead := httptest.NewServer(handler), httptest.NewServer(handler), httptest.NewServer(handler)
	defer spread.Close()
	defer chained.Close()
	defer dead.Close()
	sticky := httptest.NewServer(handler)
	defer sticky.Close()
	portOf := func(s *httptest.Server) string { u, _ := url.Parse(s.URL); return u.Port() }

	exit, _ := serverOnFreePort(t, "exit-secret")
	hop, _ := serverOnFreePort(t, "hop-secret")
	mixed := freePort(t)
	y := fmt.Sprintf(`
mode: rule
listen: 127.0.0.1:%d
dns: {remote: [], direct: [system]}
test_url: %s/generate_204
proxies:
  - {name: Exit, type: shadowsocks, server: 127.0.0.1, port: %d, method: aes-128-gcm, password: exit-secret}
  - {name: Hop, type: shadowsocks, server: 127.0.0.1, port: %d, method: aes-128-gcm, password: hop-secret}
  - {name: Broken, type: shadowsocks, server: 127.0.0.1, port: %d, method: aes-128-gcm, password: wrong}
  - {name: Chained, type: shadowsocks, server: 127.0.0.1, port: %d, method: aes-128-gcm, password: exit-secret}
  - {name: Dead end, type: shadowsocks, server: 127.0.0.1, port: %d, method: aes-128-gcm, password: exit-secret}
groups:
  - {name: Spread, type: load-balance, proxies: [Exit, Hop, Broken]}
  # Tested hourly: longer than sing-box's default idle timeout, which used
  # to stop the core from starting.
  - {name: Sticky, type: load-balance, strategy: consistent-hashing, interval: 1h, proxies: [Exit, Hop]}
  - {name: Hourly, type: url-test, interval: 1h, proxies: [Exit, Hop]}
via:
  Chained: Hop
  Dead end: Broken
rules:
  - DST-PORT,%s,Chained
  - DST-PORT,%s,Dead end
  - DST-PORT,%s,Sticky
  - MATCH,Spread
`, mixed, spread.URL, exit, hop, hop, exit, exit, portOf(chained), portOf(dead), portOf(sticky))
	c := New()
	if err := c.Start(compileProfile(t, y, compile.Options{})); err != nil {
		t.Fatal(err)
	}
	defer c.Stop()

	ob, _ := c.box.Outbound().Outbound("Spread")
	lb := ob.(*loadBalance)
	// The group starts its own check when the core starts; a test asked
	// for meanwhile returns at once with no results. Ask until one has
	// run, so Broken is known to be down before the requests below.
	var res map[string]uint16
	var err error
	for deadline := time.Now().Add(10 * time.Second); len(res) == 0 && time.Now().Before(deadline); {
		if res, err = lb.URLTest(context.Background()); len(res) == 0 {
			time.Sleep(50 * time.Millisecond)
		}
	}
	t.Logf("urltest %v %v", res, err)
	// Broken fails its test, so round-robin alternates over Exit and Hop.
	pu, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", mixed))
	fresh := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(pu), DisableKeepAlives: true}, Timeout: 5 * time.Second}
	seen := map[string]bool{}
	for i := 0; i < 4; i++ {
		resp, err := fresh.Get(spread.URL)
		if err != nil {
			t.Fatalf("request %d through Spread: %v", i, err)
		}
		resp.Body.Close()
		seen[lb.Selected("tcp").Tag()] = true
	}
	if !seen["Exit"] || !seen["Hop"] || seen["Broken"] {
		t.Fatalf("members used: %v", seen)
	}
	// Consistent hashing keeps one destination on one member.
	ob, _ = c.box.Outbound().Outbound("Sticky")
	st := ob.(*loadBalance)
	seen = map[string]bool{}
	for i := 0; i < 4; i++ {
		resp, err := fresh.Get(sticky.URL)
		if err != nil {
			t.Fatalf("request %d through Sticky: %v", i, err)
		}
		resp.Body.Close()
		seen[st.Selected("tcp").Tag()] = true
	}
	if len(seen) != 1 {
		t.Fatalf("one site, several members: %v", seen)
	}
	groups, err := c.Groups()
	if err != nil || len(groups) != 3 || groups[0].Type != "load-balance" || groups[0].Members[0] != "Exit" {
		t.Fatalf("groups %+v, %v", groups, err)
	}

	// Chained works via Hop; the same node via Broken does not, so the
	// connection really goes through the detour.
	if body, err := get(t, mixed, chained.URL); err != nil || body != "ok" {
		t.Fatalf("through Chained via Hop: %q, %v", body, err)
	}
	if _, err := get(t, mixed, dead.URL); err == nil {
		t.Fatal("Dead end via Broken should fail")
	}
}
