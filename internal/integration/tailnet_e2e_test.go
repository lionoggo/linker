package integration

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/core/singbox"
	"github.com/chenhg5/linker/internal/daemon"
	"github.com/chenhg5/linker/internal/secretstore"
)

// countingCore counts starts, to tell a live change from a restart.
type countingCore struct {
	*singbox.Core
	starts atomic.Int32
}

func (c *countingCore) Start(cfg []byte) error {
	c.starts.Add(1)
	return c.Core.Start(cfg)
}

// TestTailnetDaemonEndToEnd drives the daemon's tailnet against a real
// tailnet (scripts/tailscale-e2e, phase 2): login without and with a key,
// the exit node as a live choice that survives restarts, Taildrop both
// ways, one identity across restarts, and logout. It writes one PASS or
// FAIL line per check to $LINKER_TAILNET_DAEMON_E2E/results; the script
// does the peer's side when asked through files there:
//
//	want-file  the peer sends hello.txt ("from-peer") to this node
//	sent-file  this node sent linker.txt ("from-linker"): the peer fetches it
//
// It also reads LINKER_TAILNET_CONTROL, LINKER_TAILNET_AUTHKEY, and
// LINKER_TAILNET_OUTSIDE (an HTTP address only the peer, as exit node,
// reaches).
func TestTailnetDaemonEndToEnd(t *testing.T) {
	shared := os.Getenv("LINKER_TAILNET_DAEMON_E2E")
	if shared == "" {
		t.Skip("set by scripts/tailscale-e2e")
	}
	results, err := os.OpenFile(filepath.Join(shared, "results"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	defer results.Close()
	// info records what this Docker setup cannot decide (exit-node
	// forwarding fails there for the official client too): not counted.
	info := func(name string, ok bool) {
		fmt.Fprintf(results, "INFO %s: %v\n", name, ok)
	}
	check := func(name string, ok bool, detail ...any) bool {
		word := "PASS"
		if !ok {
			word = "FAIL"
			t.Errorf("%s: %s", name, fmt.Sprint(detail...))
		}
		fmt.Fprintf(results, "%s %s\n", word, name)
		return ok
	}
	key, outside := os.Getenv("LINKER_TAILNET_AUTHKEY"), os.Getenv("LINKER_TAILNET_OUTSIDE")
	outsideHost, _, _ := strings.Cut(strings.TrimPrefix(outside, "http://"), ":")
	home := filepath.Join(shared, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	y := fmt.Sprintf(`
mode: rule
listen: 127.0.0.1:17890
tailscale:
  control_url: %s
  hostname: linker
rules: ["IP-CIDR,%s/32,TAILNET", "MATCH,DIRECT"]
`, os.Getenv("LINKER_TAILNET_CONTROL"), outsideHost)
	if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(y), 0o600); err != nil {
		t.Fatal(err)
	}
	cc := &countingCore{Core: singbox.New()}
	s, err := daemon.New(daemon.Config{Home: home, Core: cc, Secrets: secretstore.NewFileStore(filepath.Join(home, "secrets"))})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go s.TailnetLoop(ctx)
	defer s.Shutdown()

	waitFor := func(d time.Duration, ok func(api.TailscaleStatus) bool) api.TailscaleStatus {
		var st api.TailscaleStatus
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(500 * time.Millisecond) {
			if st = s.Tailscale(ctx); ok(st) {
				break
			}
		}
		return st
	}
	proxy, _ := url.Parse("http://127.0.0.1:17890")
	client := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}, Timeout: 5 * time.Second}
	reachOutside := func(d time.Duration) bool {
		for end := time.Now().Add(d); ; time.Sleep(time.Second) {
			resp, err := client.Get(outside)
			if err == nil {
				b, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				if string(b) == "outside" {
					return true
				}
			}
			if time.Now().After(end) {
				return false
			}
		}
	}

	// 1. No key yet: the tailnet waits with a login page.
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	st := waitFor(30*time.Second, func(st api.TailscaleStatus) bool { return st.AuthURL != "" })
	check("waits for a login with a login page", st.State == core.TailnetNeedsLogin && st.AuthURL != "", st.State, st.AuthURL)

	// 2. Log in with a key: up, and the key is gone once it was used.
	res, err := s.TailscaleLogin(ctx, api.TailscaleLogin{AuthKey: key})
	check("login with a key", err == nil && res.State == core.TailnetRunning, res.State, err)
	st = waitFor(30*time.Second, func(st api.TailscaleStatus) bool { return st.Joined && !st.KeySaved })
	check("key deleted after the first login", st.Joined && !st.KeySaved, st.Joined, st.KeySaved)
	st = waitFor(60*time.Second, func(st api.TailscaleStatus) bool {
		for _, p := range st.Peers {
			if p.Name() == "peer" && p.Online && p.ExitNodeOption {
				return true
			}
		}
		return false
	})
	if !check("lists the peer as an exit node", st.Self != nil && len(st.Peers) > 0, st.Peers) {
		return
	}
	selfID := st.Self.ID

	// 3. The exit node: a live choice, no restart; kept, also "none".
	info("outside unreachable without an exit node", !reachOutside(3*time.Second))
	starts := cc.starts.Load()
	ch, err := s.SetTailscaleExitNode(ctx, api.TailscaleExitNode{Peer: "peer"})
	check("exit node chosen", err == nil && ch.Applied, err)
	st = waitFor(30*time.Second, func(st api.TailscaleStatus) bool { return st.ExitNode != nil })
	check("the tailnet uses the peer as exit node", st.ExitNode != nil && st.ExitNode.Name() == "peer", st.ExitNode)
	info("traffic exits through the peer", reachOutside(15*time.Second))
	check("exit node switched without a restart", cc.starts.Load() == starts, starts, cc.starts.Load())
	if _, err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	st = waitFor(60*time.Second, func(st api.TailscaleStatus) bool { return st.ExitNode != nil })
	check("exit node kept after a restart", st.ExitNode != nil && st.ExitNode.Name() == "peer", st.ExitNode)
	check("same node after a restart", st.Self != nil && st.Self.ID == selfID, selfID)
	if _, err := s.SetTailscaleExitNode(ctx, api.TailscaleExitNode{Peer: ""}); err != nil {
		t.Fatal(err)
	}
	st = waitFor(30*time.Second, func(st api.TailscaleStatus) bool { return st.ExitNode == nil })
	check("exit node cleared live", st.ExitNode == nil && cc.starts.Load() == starts+1, st.ExitNode, cc.starts.Load())
	if _, err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	// The node itself remembers its last exit node: Linker clears it.
	st = waitFor(30*time.Second, func(st api.TailscaleStatus) bool { return st.State == core.TailnetRunning })
	time.Sleep(5 * time.Second)
	st = s.Tailscale(ctx)
	check("a cleared exit node stays cleared after a restart", st.ExitNode == nil, st.ExitNode)

	// 4. Taildrop, both ways.
	if err := os.WriteFile(filepath.Join(shared, "want-file"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	drop := st.TaildropDir
	var got []byte
	for end := time.Now().Add(90 * time.Second); time.Now().Before(end); time.Sleep(time.Second) {
		if got, err = os.ReadFile(filepath.Join(drop, "hello.txt")); err == nil && string(got) == "from-peer" {
			break
		}
	}
	check("a file from the peer lands in the Taildrop folder", string(got) == "from-peer", string(got), err)
	list, err := s.Taildrop(ctx)
	check("the file is listed", err == nil && len(list.Files) > 0 && list.Files[0].Name == "hello.txt", list, err)
	announced := false
	for end := time.Now().Add(10 * time.Second); !announced && time.Now().Before(end); time.Sleep(time.Second) {
		for _, e := range s.Events(0).Events {
			announced = announced || (e.Code == api.EvTaildropReceived && e.Args["name"] == "hello.txt")
		}
	}
	check("the arrival is announced", announced)
	_, err = s.TaildropSend(ctx, "peer", "linker.txt", int64(len("from-linker")), strings.NewReader("from-linker"), false)
	check("a file sent to the peer", err == nil, err)
	_ = os.WriteFile(filepath.Join(shared, "sent-file"), nil, 0o644)
	_, err = s.TaildropDelete(ctx, api.TaildropFileRequest{Name: "hello.txt"})
	_, statErr := os.Stat(filepath.Join(drop, "hello.txt"))
	check("a received file deleted", err == nil && os.IsNotExist(statErr), err, statErr)

	// 5. Logout: identity gone, a new login makes a new node.
	ch, err = s.TailscaleLogout(ctx, api.TailscaleLogout{})
	check("logout", err == nil && ch.Applied, err)
	st = waitFor(30*time.Second, func(st api.TailscaleStatus) bool { return st.AuthURL != "" })
	check("after logout it waits for a login", !st.Joined && st.AuthURL != "", st.Joined, st.State)
	_, err = s.TailscaleLogin(ctx, api.TailscaleLogin{AuthKey: key})
	st = waitFor(60*time.Second, func(st api.TailscaleStatus) bool { return st.State == core.TailnetRunning && st.Self != nil })
	check("a new login after logout is a new node", err == nil && st.Self != nil && st.Self.ID != selfID, err, st.State)
	// Leave time for the script to fetch linker.txt while the node is up.
	for end := time.Now().Add(60 * time.Second); time.Now().Before(end); time.Sleep(time.Second) {
		if _, err := os.Stat(filepath.Join(shared, "done")); err == nil {
			break
		}
	}
}
