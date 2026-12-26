package singbox

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/helper"
)

// TestGoneHopDoesNotConnect: a node whose via hop is gone never reaches
// its server, which would see this computer's own address; without the via
// entry it does.
func TestGoneHopDoesNotConnect(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var seen atomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			seen.Add(1)
			c.Close()
		}
	}()
	for _, tc := range []struct {
		name, via string
		reached   bool
	}{
		{"no via", "", true},
		{"hop gone", "via: {A: Gone}\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			seen.Store(0)
			port := freePort(t)
			b := compileProfile(t, fmt.Sprintf(`mode: rule
listen: 127.0.0.1:%d
proxies:
  - {name: A, type: socks, server: 127.0.0.1, port: %d}
groups:
  - {name: Proxy, type: select, proxies: [A]}
%srules:
  - MATCH,Proxy
`, port, ln.Addr().(*net.TCPAddr).Port, tc.via), compile.Options{})
			c := New()
			filtered, err := helper.Sanitize(b, t.TempDir(), t.TempDir())
			if err != nil {
				t.Fatal("rejected by the Helper's policy:", err)
			}
			if err := c.Check(filtered); err != nil {
				t.Fatal(err)
			}
			if err := c.Start(b); err != nil {
				t.Fatal(err)
			}
			defer c.Stop()
			proxy := &url.URL{Scheme: "http", Host: fmt.Sprintf("127.0.0.1:%d", port)}
			hc := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}}
			if resp, err := hc.Get("http://192.0.2.1/"); err == nil {
				resp.Body.Close()
			}
			if got := seen.Load() > 0; got != tc.reached {
				t.Fatalf("the node's server was reached: %v, want %v", got, tc.reached)
			}
		})
	}
}
