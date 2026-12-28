package singbox

import (
	"context"
	"crypto/tls"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/unlock"
)

// A service check's probe through the real core, failing at each stage,
// gets the cause that stage stands for (issue #245: every failure read
// as a bare "failed"), and a probe keeps working when the core is
// reloaded under it into another config: it looks the line up in the
// core that runs now, not the one the run started with.
func TestProbeFailureCauses(t *testing.T) {
	if testing.Short() {
		t.Skip("starts sing-box")
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "ok") }))
	defer srv.Close()
	srv.Config.ErrorLog = log.New(io.Discard, "", 0) // the untrusted-certificate case
	pool := srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	addr := strings.TrimPrefix(srv.URL, "https://")
	// A port nothing listens on: taken and released.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedPort := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	// A server that closes every connection at once (a node that refuses).
	rude, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer rude.Close()
	go func() {
		for {
			c, err := rude.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	ssPort, _ := serverOnFreePort(t, "e2e-secret")
	y := fmt.Sprintf(`
mode: rule
listen: 127.0.0.1:%d
dns: {remote: [], direct: [system]}
proxies:
  - {name: Good, type: shadowsocks, server: 127.0.0.1, port: %d, method: aes-128-gcm, password: e2e-secret}
  - {name: Refused, type: shadowsocks, server: 127.0.0.1, port: %d, method: aes-128-gcm, password: e2e-secret}
  - {name: Hangs up, type: shadowsocks, server: 127.0.0.1, port: %d, method: aes-128-gcm, password: e2e-secret}
groups:
  - {name: Proxy, type: select, proxies: [Good, Refused, Hangs up]}
rules:
  - MATCH,Proxy
`, freePort(t), ssPort, closedPort, rude.Addr().(*net.TCPAddr).Port)
	c := New()
	cfg := compileProfile(t, y, compile.Options{})
	if err := c.Start(cfg); err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	trusted := &tls.Config{RootCAs: pool}
	c.probeTest = &probeHook{dialAddr: func(string) string { return addr }, tls: trusted}
	req := core.ProbeRequest{Method: "GET", URL: "https://example.com/"}
	cause := func(line string) string {
		t.Helper()
		_, err := c.Probe(context.Background(), line, req)
		if err != nil && (strings.Contains(unlock.Cause(err), "127.0.0.1") || strings.Contains(unlock.Cause(err), "example")) {
			t.Fatalf("a cause with an address: %q", unlock.Cause(err))
		}
		return unlock.Cause(err)
	}
	if got := cause("Good"); got != "" {
		t.Fatalf("Good: %q", got)
	}
	for line, want := range map[string]string{
		"Refused":  api.UnlockCauseConnect,
		"Hangs up": api.UnlockCauseClosed,
		"Ghost":    api.UnlockCauseCore,
	} {
		if got := cause(line); got != want {
			_, err := c.Probe(context.Background(), line, req)
			t.Errorf("%s: %q, want %q (error: %v)", line, got, want, err)
		}
	}
	// The service's certificate is not trusted: TLS.
	c.probeTest = &probeHook{dialAddr: func(string) string { return addr }, tls: &tls.Config{}}
	if got := cause("Good"); got != api.UnlockCauseTLS {
		t.Errorf("untrusted certificate: %q", got)
	}
	c.probeTest = &probeHook{dialAddr: func(string) string { return addr }, tls: trusted}

	// Reloaded (as when enhanced mode is turned off: a new box in the
	// same process), probes go through the new core.
	cfg2 := compileProfile(t, strings.Replace(y, "mode: rule", "mode: global", 1), compile.Options{})
	if err := c.Start(cfg2); err != nil {
		t.Fatal(err)
	}
	if got := cause("Good"); got != "" {
		t.Fatalf("after a reload: %q", got)
	}
	if err := c.Stop(); err != nil {
		t.Fatal(err)
	}
	if got := cause("Good"); got != api.UnlockCauseCore {
		t.Errorf("stopped core: %q", got)
	}
}
