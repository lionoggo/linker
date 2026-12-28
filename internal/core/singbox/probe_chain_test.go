package singbox

import (
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/profile"
)

// A service check through a chained node goes the way real traffic does,
// whether its via is a node or a select group (#315): the profile is
// compiled by Linker and run in the core; the chain's servers are local
// (a shadowsocks front, an HTTP proxy behind it).
func TestProbeThroughChainViaGroup(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "ok") }))
	defer srv.Close()
	pool := srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	pHome, pFront := freePort(t), freePort(t)
	servers := New()
	if err := servers.Start([]byte(fmt.Sprintf(`{"log":{"level":"error"},"inbounds":[`+
		`{"type":"mixed","listen":"127.0.0.1","listen_port":%d},`+
		`{"type":"shadowsocks","listen":"127.0.0.1","listen_port":%d,"method":"aes-128-gcm","password":"pw"}],`+
		`"outbounds":[{"type":"direct","tag":"d"}]}`, pHome, pFront))); err != nil {
		t.Fatal(err)
	}
	defer servers.Stop()

	for _, via := range []string{"Front 1", "Fronts"} {
		y := fmt.Sprintf(`mode: rule
listen: 127.0.0.1:%d
proxies:
  - {name: Front 1, type: shadowsocks, server: 127.0.0.1, port: %d, method: aes-128-gcm, password: pw}
  - {name: Front 2, type: shadowsocks, server: 127.0.0.1, port: %d, method: aes-128-gcm, password: pw}
  - {name: Home, type: http, server: localhost, port: %d}
groups:
  - {name: Fronts, type: select, proxies: [Front 2, Front 1]}
via:
  Home: %s
rules:
  - MATCH,DIRECT
`, freePort(t), pFront, pFront, pHome, via)
		p, err := profile.Parse([]byte(y))
		if err != nil {
			t.Fatal(err)
		}
		r, err := p.Resolve(nil)
		if err != nil {
			t.Fatal(err)
		}
		res, err := compile.SingBox(r, compile.Options{})
		if err != nil {
			t.Fatal(err)
		}
		c := New()
		if err := c.Start(res.JSON()); err != nil {
			t.Fatalf("via %s: %v", via, err)
		}
		addr := strings.TrimPrefix(srv.URL, "https://")
		c.probeTest = &probeHook{dialAddr: func(a string) string {
			if a == "example.com:443" {
				return addr
			}
			return a
		}, tls: &tls.Config{RootCAs: pool}}
		resp, err := c.Probe(context.Background(), "Home", core.ProbeRequest{Method: "GET", URL: "https://example.com/"})
		c.Stop()
		if err != nil || resp.Status != 200 || string(resp.Body) != "ok" {
			t.Fatalf("via %s: %d %q %v", via, resp.Status, resp.Body, err)
		}
	}
}
