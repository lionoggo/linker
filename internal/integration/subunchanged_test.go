package integration

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
)

// With the real core and the real compiler: a subscription update that
// brings the same lines keeps an open connection, and one with another line
// is loaded.
func TestSubscriptionUpdateKeepsConnections(t *testing.T) {
	var lines atomic.Value
	const two = `
  - {name: "HK 01", type: ss, server: 127.0.0.1, port: 9, cipher: aes-128-gcm, password: pw}
  - {name: "US 01", type: trojan, server: 127.0.0.1, port: 9, password: pw}`
	lines.Store(two)
	sub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, "proxies:%s\nproxy-groups: [{name: Auto, type: url-test, proxies: [\"HK 01\", \"US 01\"]}]\n", lines.Load())
	}))
	defer sub.Close()
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer echo.Close()
	go func() {
		for {
			c, err := echo.Accept()
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(c, c); c.Close() }()
		}
	}()

	h := newHarness(t)
	h.ok(nil, "sub", "add", "--name", "air", "--url", sub.URL, "--group", "Airport")
	if _, err := h.svc.Start(api.StartRequest{}); err != nil {
		t.Fatal(err)
	}
	h.ok(nil, "group", "select", "--group", "Airport", "--member", "US 01")

	conn, err := net.Dial("tcp", fmt.Sprintf("127.0.0.1:%d", h.mixed))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	r := bufio.NewReader(conn)
	fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: x\r\n\r\n", echo.Addr())
	if resp, err := http.ReadResponse(r, nil); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("connect: %v %v", resp, err)
	}
	alive := func() bool {
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		if _, err := conn.Write([]byte("ping")); err != nil {
			return false
		}
		_, err := io.ReadFull(r, make([]byte, 4))
		return err == nil
	}
	for i := range 5 {
		h.ok(nil, "sub", "update")
		if !alive() {
			t.Fatalf("update %d ended the open connection", i+1)
		}
	}
	lines.Store(two + "\n  - {name: \"JP 01\", type: trojan, server: 127.0.0.1, port: 9, password: pw}")
	h.ok(nil, "sub", "update")
	if alive() {
		t.Fatal("the core was not reloaded for a new line")
	}
}
