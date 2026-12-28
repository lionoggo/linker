package integration

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/chenhg5/linker/internal/api"
)

// V2EX #327: a subscription address blocked on the user's network. When
// the direct download fails, Linker tries again through the line chosen
// on Home, whatever the rules say: before, the retry went through the
// proxy port and the rules sent it DIRECT again, where it failed again.
func TestSubscriptionRetryUsesTheChosenLine(t *testing.T) {
	h := newHarness(t)
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "proxies:\n  - {name: Sub HK, type: trojan, server: hk.example.com, port: 443, password: sub-retry-secret}\n")
	}))
	defer origin.Close()
	// The subscription's address: nothing listens there, so the direct
	// download fails as a blocked one would.
	blockedAddr := fmt.Sprintf("127.0.0.1:%d", freePort(t))
	blocked := "http://" + blockedAddr + "/sub"

	// The line: an HTTP proxy that reaches the subscription at its address
	// (counted: Linker also tests the line's speed through it).
	var viaLine atomic.Int32
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				req, err := http.ReadRequest(bufio.NewReader(c))
				if err != nil || req.Method != http.MethodConnect {
					return
				}
				if req.Host != blockedAddr {
					return
				}
				viaLine.Add(1)
				up, err := net.Dial("tcp", strings.TrimPrefix(origin.URL, "http://"))
				if err != nil {
					return
				}
				defer up.Close()
				io.WriteString(c, "HTTP/1.1 200 Connection established\r\n\r\n")
				go io.Copy(up, c)
				io.Copy(c, up)
			}(c)
		}
	}()
	linePort := ln.Addr().(*net.TCPAddr).Port

	// Everything goes DIRECT by the rules, the subscription's address too.
	prof := fmt.Sprintf(`mode: rule
listen: 127.0.0.1:%d
dns: {direct: [system]}
proxies:
  - {name: Line, type: http, server: 127.0.0.1, port: %d}
groups:
  - {name: Proxy, type: select, proxies: [Line, DIRECT]}
rules:
  - MATCH,DIRECT
`, h.mixed, linePort)
	if err := os.WriteFile(filepath.Join(h.home, "profile.yaml"), []byte(prof), 0o600); err != nil {
		t.Fatal(err)
	}
	h.ok(nil, "profile", "set", "--file", filepath.Join(h.home, "profile.yaml"))
	h.ok(nil, "core", "start")
	defer h.run("core", "stop")

	// The rules still send the address DIRECT through the proxy port.
	if _, err := fetchVia(h.mixed, blocked); err == nil {
		t.Fatal("the proxy port reached the blocked address")
	}
	var ch api.Change
	h.ok(&ch, "sub", "add", "--name", "air", "--url", blocked)
	var subs []api.SubscriptionInfo
	h.ok(&subs, "sub", "list")
	if len(subs) != 1 || subs[0].Nodes != 1 {
		t.Fatalf("subscription not fetched through the line: %+v %+v", ch, subs)
	}
	if viaLine.Load() == 0 {
		t.Fatal("the line was not used")
	}
	// Nothing else goes through the line: the proxy port keeps the rules.
	before := viaLine.Load()
	if _, err := fetchVia(h.mixed, blocked); err == nil || viaLine.Load() != before {
		t.Fatalf("the proxy port went through the line: %v", err)
	}
}
