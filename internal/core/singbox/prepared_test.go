package singbox

import (
	"fmt"
	"net"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/compile"
)

func proxyConfig(port int, final string) []byte {
	return []byte(fmt.Sprintf(`{"log":{"level":"error"},
"inbounds":[{"type":"mixed","tag":"mixed-in","listen":"127.0.0.1","listen_port":%d}],
"outbounds":[{"type":"direct","tag":"DIRECT"},{"type":"block","tag":"REJECT"}],
"route":{"rules":[{"domain_suffix":["example.com"],"action":"route","outbound":"REJECT"}],"final":%q}}`, port, final))
}

func listening(t *testing.T, port int) {
	t.Helper()
	conn, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 2*time.Second)
	if err != nil {
		t.Fatalf("proxy port %d: %v", port, err)
	}
	_ = conn.Close()
}

func pendingBox(c *Core) *prepared {
	c.pmu.Lock()
	defer c.pmu.Unlock()
	return c.pending
}

// TestStartRunsTheCheckedBox: a Start right after a check of the same
// config starts the box the check built rather than building it again,
// and a second check of it builds nothing either.
func TestStartRunsTheCheckedBox(t *testing.T) {
	port := freePort(t)
	cfg := proxyConfig(port, "DIRECT")
	c := New()
	defer c.Stop()
	names, err := c.CheckRules(cfg)
	if err != nil {
		t.Fatal(err)
	}
	p := pendingBox(c)
	if p == nil {
		t.Fatal("the check kept no box")
	}
	again, err := c.CheckRules(cfg)
	if err != nil || strings.Join(again, "|") != strings.Join(names, "|") || pendingBox(c) != p {
		t.Fatalf("second check: names %q (want %q), err %v, rebuilt %v", again, names, err, pendingBox(c) != p)
	}
	// The same config, written otherwise (the daemon's and the Helper's
	// bytes need not match byte for byte).
	if err := c.Start([]byte(strings.ReplaceAll(string(cfg), "\n", ""))); err != nil {
		t.Fatal(err)
	}
	if c.box != p.box || pendingBox(c) != nil {
		t.Fatal("Start built a new box instead of starting the checked one")
	}
	listening(t, port)

	// The next start (a reload, the same config) builds afresh: the
	// checked box was used.
	if err := c.Start(cfg); err != nil {
		t.Fatal(err)
	}
	if c.box == p.box {
		t.Fatal("a started box was started again")
	}
	listening(t, port)
}

// TestRefusedConfigKeepsTheRunningCore: a config the core refuses is
// refused by the check with the same message as before, and the running
// box keeps running and serving.
func TestRefusedConfigKeepsTheRunningCore(t *testing.T) {
	port := freePort(t)
	c := New()
	defer c.Stop()
	if err := c.Start(proxyConfig(port, "DIRECT")); err != nil {
		t.Fatal(err)
	}
	running := c.box
	for _, tc := range []struct {
		cfg  []byte
		want string
	}{
		{proxyConfig(port, "NOPE"), "sing-box: "},
		{[]byte(`{"outbounds":[{"type":"direct","tag":"DIRECT","no_such_field":1}]}`), "sing-box config: "},
	} {
		_, err := c.CheckRules(tc.cfg)
		if err == nil || !strings.HasPrefix(err.Error(), tc.want) {
			t.Fatalf("check: %v, want an error starting %q", err, tc.want)
		}
		if pendingBox(c) != nil {
			t.Fatal("a refused config was kept")
		}
		if !c.Running() || c.box != running {
			t.Fatal("a refused check touched the running core")
		}
		listening(t, port)
	}
}

// TestCheckedBoxClosedUnlessStarted: a kept box goes when another config
// is checked, when a different config starts, and after preparedTTL.
func TestCheckedBoxClosedUnlessStarted(t *testing.T) {
	defer func(d time.Duration) { preparedTTL = d }(preparedTTL)
	preparedTTL = 200 * time.Millisecond
	a, b := proxyConfig(freePort(t), "DIRECT"), proxyConfig(freePort(t), "DIRECT")
	c := New()
	defer c.Stop()
	if _, err := c.CheckRules(a); err != nil {
		t.Fatal(err)
	}
	pa := pendingBox(c)
	if _, err := c.CheckRules(b); err != nil {
		t.Fatal(err)
	}
	if pb := pendingBox(c); pb == nil || pb == pa {
		t.Fatal("checking another config did not replace the kept box")
	}
	if err := c.Start(a); err != nil {
		t.Fatal(err)
	}
	if pendingBox(c) != nil || c.box == pa.box {
		t.Fatal("starting another config left the kept box, or started a closed one")
	}
	if _, err := c.CheckRules(b); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for pendingBox(c) != nil && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if pendingBox(c) != nil {
		t.Fatal("the kept box outlived preparedTTL")
	}
}

// TestKeptWireGuardReleased: checks of changing WireGuard configs, none
// started, leak no network stacks once their boxes go. The same holds for
// AmneziaWG lines, and for plain WireGuard lines on Android, which run on
// the AmneziaWG endpoint.
func TestKeptWireGuardReleased(t *testing.T) {
	defer func(d time.Duration) { preparedTTL = d }(preparedTTL)
	preparedTTL = 200 * time.Millisecond
	priv, pub := wgKey(t)
	for _, k := range []struct {
		name    string
		amnezia string
		opt     compile.Options
	}{
		{"WireGuard", "", compile.Options{}},
		{"AmneziaWG", ", amnezia: {jc: 4, jmin: 40, jmax: 70, h1: 1020}", compile.Options{}},
		{"WireGuard on Android", "", compile.Options{Platform: compile.PlatformAndroid}},
	} {
		t.Run(k.name, func(t *testing.T) {
			cfg := func(port int) []byte {
				return compileProfile(t, fmt.Sprintf("mode: rule\nproxies:\n  - {name: WG, type: wireguard, server: 127.0.0.1, port: %d, wireguard: {private_key: %q, local_address: [10.0.0.2/32], peers: [{public_key: %q}]%s}}\ngroups:\n  - {name: P, type: select, proxies: [WG]}\nrules:\n  - MATCH,P\n", port, priv, pub, k.amnezia), k.opt)
			}
			c := New()
			wait := func() {
				deadline := time.Now().Add(3 * time.Second)
				for pendingBox(c) != nil && time.Now().Before(deadline) {
					time.Sleep(20 * time.Millisecond)
				}
			}
			if err := c.Check(cfg(51820)); err != nil { // warm up lazily started runtime goroutines
				t.Fatal(err)
			}
			wait()
			before := runtime.NumGoroutine()
			for i := 0; i < 5; i++ {
				if err := c.Check(cfg(51821 + i)); err != nil {
					t.Fatal(err)
				}
			}
			wait()
			deadline := time.Now().Add(3 * time.Second)
			for runtime.NumGoroutine() > before+2 && time.Now().Before(deadline) {
				time.Sleep(50 * time.Millisecond)
			}
			if after := runtime.NumGoroutine(); after > before+2 {
				t.Fatalf("goroutines grew from %d to %d over 5 checks", before, after)
			}
		})
	}
}
