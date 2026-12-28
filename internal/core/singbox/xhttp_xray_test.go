//go:build with_xhttp

package singbox

import (
	"bufio"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/core"
	"github.com/xtls/xray-core/app/dispatcher"
	"github.com/xtls/xray-core/app/proxyman"
	_ "github.com/xtls/xray-core/app/proxyman/inbound"
	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/protocol"
	"github.com/xtls/xray-core/common/serial"
	xcore "github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/proxy/freedom"
	"github.com/xtls/xray-core/proxy/vless"
	vlessin "github.com/xtls/xray-core/proxy/vless/inbound"
	"github.com/xtls/xray-core/transport/internet"
	"github.com/xtls/xray-core/transport/internet/reality"
	"github.com/xtls/xray-core/transport/internet/splithttp"
	xtls "github.com/xtls/xray-core/transport/internet/tls"
)

const xhttpTestUUID = "b831381d-6324-4d53-ad4f-8cda48b30811"

// skipXHTTPUnderRace: xray-core's XHTTP code has data races of its own
// (splithttp WaitReadCloser.Set/Read on the client, uploadQueue.Close/Read
// on the server), which the race detector stops at. make test runs these
// tests a second time without it.
func skipXHTTPUnderRace(t *testing.T) {
	if raceEnabled {
		t.Skip("xray-core's splithttp races (upstream); run without -race (make test does)")
	}
}

// The test's Xray server shares the process with the lines, and so
// Xray's one system dialer: its own dials (freedom, to the backend) go
// out plainly.
func init() {
	xhttpFallbackDial = func(ctx context.Context, network, addr string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, addr)
	}
}

// xrayServer starts an Xray VLESS server over XHTTP on 127.0.0.1 with
// the given security, as a real one is set up (3x-ui and the like).
func xrayServer(t *testing.T, mode string, security func() (string, *serial.TypedMessage)) int {
	t.Helper()
	for try := 0; ; try++ {
		port := freePort(t)
		stream := &internet.StreamConfig{
			ProtocolName: "splithttp",
			TransportSettings: []*internet.TransportConfig{{ProtocolName: "splithttp",
				Settings: serial.ToTypedMessage(&splithttp.Config{Path: "/xh", Mode: mode})}},
		}
		if security != nil {
			typ, s := security()
			stream.SecurityType, stream.SecuritySettings = typ, []*serial.TypedMessage{s}
		}
		cfg := &xcore.Config{
			App: []*serial.TypedMessage{serial.ToTypedMessage(&dispatcher.Config{}), serial.ToTypedMessage(&proxyman.InboundConfig{}), serial.ToTypedMessage(&proxyman.OutboundConfig{})},
			Inbound: []*xcore.InboundHandlerConfig{{
				ReceiverSettings: serial.ToTypedMessage(&proxyman.ReceiverConfig{
					PortList: &xnet.PortList{Range: []*xnet.PortRange{xnet.SinglePortRange(xnet.Port(port))}},
					Listen:   xnet.NewIPOrDomain(xnet.LocalHostIP), StreamSettings: stream,
				}),
				ProxySettings: serial.ToTypedMessage(&vlessin.Config{Decryption: "none",
					Clients: []*protocol.User{{Account: serial.ToTypedMessage(&vless.Account{Id: xhttpTestUUID})}}}),
			}},
			Outbound: []*xcore.OutboundHandlerConfig{{ProxySettings: serial.ToTypedMessage(&freedom.Config{})}},
		}
		inst, err := xcore.New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := inst.Start(); err != nil {
			if try < 3 && (portBusy(err) || strings.Contains(err.Error(), "bind")) {
				continue
			}
			t.Fatal(err)
		}
		t.Cleanup(func() { inst.Close() })
		return port
	}
}

// TestXHTTPThroughXray connects through XHTTP lines imported from share
// links to a local Xray server: REALITY in each upload mode, and TLS.
// Delay tests, an Automatic group and per-line traffic work as for any
// line. Everything stays on 127.0.0.1.
func TestXHTTPThroughXray(t *testing.T) {
	if os.Getenv("LINKER_SKIP_E2E") != "" {
		t.Skip("LINKER_SKIP_E2E set")
	}
	skipXHTTPUnderRace(t)
	release := make(chan struct{})
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("hold") != "" {
			// Some bytes, then the response stays open until the test
			// has looked at the connection.
			_, _ = w.Write(make([]byte, 1000))
			w.(http.Flusher).Flush()
			select {
			case <-release:
			case <-r.Context().Done():
			}
			return
		}
		if n := r.URL.Query().Get("bytes"); n != "" {
			var size int
			fmt.Sscan(n, &size)
			_, _ = w.Write(make([]byte, size))
			return
		}
		body, _ := io.ReadAll(r.Body)
		_, _ = fmt.Fprintf(w, "hello via %s (%d bytes up)", r.Header.Get("X-Case"), len(body))
	}))
	defer backend.Close()
	defer close(release)

	// A REALITY server borrows the handshake of a real TLS site.
	site := httptest.NewUnstartedServer(http.NotFoundHandler())
	site.TLS = &tls.Config{MinVersion: tls.VersionTLS13, NextProtos: []string{"h2", "http/1.1"}}
	site.StartTLS()
	defer site.Close()
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	pub := base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes())
	realityServer := func() (string, *serial.TypedMessage) {
		r := &reality.Config{Dest: site.Listener.Addr().String(), Type: "tcp", ServerNames: []string{"localhost"},
			PrivateKey: priv.Bytes(), ShortIds: [][]byte{{0xab, 0x12, 0, 0, 0, 0, 0, 0}}, MaxTimeDiff: 0}
		return serial.GetMessageType(r), serial.ToTypedMessage(r)
	}
	cert, key := selfSigned(t)
	tlsServer := func() (string, *serial.TypedMessage) {
		c := &xtls.Config{NextProtocol: []string{"h2", "http/1.1"}, Certificate: []*xtls.Certificate{{
			Certificate: []byte(strings.Join(cert, "\n")), Key: []byte(strings.Join(key, "\n")),
		}}}
		return serial.GetMessageType(c), serial.ToTypedMessage(c)
	}
	realityLink := func(name, mode, extra string) func(int) string {
		return func(p int) string {
			l := fmt.Sprintf("vless://%s@127.0.0.1:%d?encryption=none&security=reality&sni=localhost&fp=chrome&pbk=%s&sid=ab12&type=xhttp&path=%%2Fxh&mode=%s",
				xhttpTestUUID, p, pub, mode)
			if extra != "" {
				l += "&extra=" + url.QueryEscape(extra)
			}
			return l + "#" + name
		}
	}
	for _, tc := range []struct {
		name     string
		mode     string // the server's
		security func() (string, *serial.TypedMessage)
		link     func(port int) string
		refused  bool
	}{
		{"REALITY-PACKET-UP", "", realityServer, realityLink("REALITY-PACKET-UP", "packet-up", ""), false},
		{"REALITY-STREAM-UP", "", realityServer, realityLink("REALITY-STREAM-UP", "stream-up", ""), false},
		{"REALITY-STREAM-ONE", "", realityServer, realityLink("REALITY-STREAM-ONE", "stream-one", `{"xPaddingBytes":"200-400","xmux":{"maxConcurrency":"2-4"}}`), false},
		{"REALITY-AUTO", "", realityServer, realityLink("REALITY-AUTO", "auto", ""), false},
		{"TLS-AUTO", "", tlsServer, func(p int) string {
			return fmt.Sprintf("vless://%s@127.0.0.1:%d?security=tls&sni=localhost&allowInsecure=1&type=xhttp&path=%%2Fxh&extra=%s#TLS-AUTO",
				xhttpTestUUID, p, url.QueryEscape(`{"noGRPCHeader":true,"scMaxEachPostBytes":"300000"}`))
		}, false},
		{"PLAIN-PACKET-UP", "packet-up", nil, func(p int) string {
			return fmt.Sprintf("vless://%s@127.0.0.1:%d?type=xhttp&path=%%2Fxh&host=localhost&mode=packet-up#PLAIN-PACKET-UP", xhttpTestUUID, p)
		}, false},
		// The control: a wrong key must not get through.
		{"REALITY-WRONG-KEY", "", realityServer, func(p int) string {
			other, _ := ecdh.X25519().GenerateKey(rand.Reader)
			return fmt.Sprintf("vless://%s@127.0.0.1:%d?security=reality&sni=localhost&pbk=%s&sid=ab12&type=xhttp&path=%%2Fxh#REALITY-WRONG-KEY",
				xhttpTestUUID, p, base64.RawURLEncoding.EncodeToString(other.PublicKey().Bytes()))
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			port := xrayServer(t, tc.mode, tc.security)
			mixed := freePort(t)
			y := fmt.Sprintf("mode: rule\nlisten: 127.0.0.1:%d\ndns: {remote: [], direct: [system]}\nproxies:\n  - {uri: %q}\ngroups:\n  - {name: Proxy, type: select, proxies: [%s]}\nrules:\n  - MATCH,Proxy\n",
				mixed, tc.link(port), tc.name)
			cfg := compileProfile(t, y, compile.Options{Controller: fmt.Sprintf("127.0.0.1:%d", freePort(t)), Secret: "s"})
			if typ := outboundField(t, cfg, tc.name, "type"); typ != "linker-xhttp" {
				t.Fatalf("outbound type %v", typ)
			}
			c := New()
			if err := c.Start(cfg); err != nil {
				t.Fatalf("client: %v\n%s", err, cfg)
			}
			defer c.Stop()

			pu, _ := url.Parse(fmt.Sprintf("http://127.0.0.1:%d", mixed))
			tr := &http.Transport{Proxy: http.ProxyURL(pu)}
			defer tr.CloseIdleConnections()
			client := &http.Client{Transport: tr, Timeout: 10 * time.Second}
			upload := strings.Repeat("u", 300<<10) // over several packet-up posts
			req, _ := http.NewRequest(http.MethodPost, backend.URL, strings.NewReader(upload))
			req.Header.Set("X-Case", tc.name)
			resp, err := client.Do(req)
			var body string
			if err == nil {
				b, _ := io.ReadAll(resp.Body)
				resp.Body.Close()
				body = string(b)
			}
			want := fmt.Sprintf("hello via %s (%d bytes up)", tc.name, len(upload))
			if tc.refused {
				if body == want {
					t.Fatalf("%s got through", tc.name)
				}
				d, _ := c.Test(context.Background(), []string{tc.name}, backend.URL, 3*time.Second)
				if len(d) != 1 || d[0].Error == "" {
					t.Fatalf("delay test of %s: %+v, want an error", tc.name, d)
				}
				return
			}
			if err != nil || body != want {
				t.Fatalf("through %s: %q, %v", tc.name, body, err)
			}

			// A download of 2 MB arrives whole.
			resp, err = client.Get(backend.URL + "/?bytes=2000000")
			if err != nil {
				t.Fatal(err)
			}
			n, _ := io.Copy(io.Discard, resp.Body)
			resp.Body.Close()
			if n != 2000000 {
				t.Fatalf("download: %d bytes", n)
			}

			// Per-line traffic: an open connection is the line's, with
			// bytes both ways.
			resp, err = client.Get(backend.URL + "/?hold=1")
			if err != nil {
				t.Fatal(err)
			}
			if _, err := io.ReadFull(resp.Body, make([]byte, 1000)); err != nil {
				t.Fatal(err)
			}
			// The counters can trail the bytes the client has read.
			var conns []core.Connection
			var found bool
			for deadline := time.Now().Add(2 * time.Second); !found && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
				if conns, err = c.Connections(); err != nil {
					t.Fatal(err)
				}
				for _, cn := range conns {
					if len(cn.Chain) > 0 && cn.Chain[len(cn.Chain)-1] == tc.name && cn.Upload > 0 && cn.Download >= 1000 {
						found = true
					}
				}
			}
			resp.Body.Close()
			if !found {
				t.Errorf("no connection on %s with traffic: %+v", tc.name, conns)
			}

			d, err := c.Test(context.Background(), []string{tc.name}, backend.URL, 5*time.Second)
			if err != nil || len(d) != 1 || d[0].Error != "" || d[0].MS <= 0 {
				t.Fatalf("delay test: %+v %v", d, err)
			}
		})
	}
}

// An Automatic (url-test) group picks the XHTTP line that works over one
// that does not, and a reload with changed lines replaces the Xray side.
func TestXHTTPAutoGroupAndReload(t *testing.T) {
	if os.Getenv("LINKER_SKIP_E2E") != "" {
		t.Skip("LINKER_SKIP_E2E set")
	}
	skipXHTTPUnderRace(t)
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	defer backend.Close()
	good := xrayServer(t, "", nil)
	dead := freePort(t) // nothing listens
	link := func(name string, port int, path string) string {
		return fmt.Sprintf("vless://%s@127.0.0.1:%d?type=xhttp&path=%s#%s", xhttpTestUUID, port, url.QueryEscape(path), name)
	}
	mixed := freePort(t)
	profileFor := func(goodPath string) []byte {
		y := fmt.Sprintf("mode: rule\nlisten: 127.0.0.1:%d\ndns: {remote: [], direct: [system]}\nproxies:\n  - {uri: %q}\n  - {uri: %q}\ngroups:\n  - {name: Auto, type: url-test, proxies: [DEAD, GOOD], url: %q, interval: 1h}\nrules:\n  - MATCH,Auto\n",
			mixed, link("DEAD", dead, "/xh"), link("GOOD", good, goodPath), backend.URL)
		return compileProfile(t, y, compile.Options{})
	}
	c := New()
	if err := c.Start(profileFor("/xh")); err != nil {
		t.Fatal(err)
	}
	defer c.Stop()
	d, err := c.Test(context.Background(), []string{"DEAD", "GOOD"}, backend.URL, 5*time.Second)
	if err != nil || len(d) != 2 || d[0].Error == "" || d[1].Error != "" {
		t.Fatalf("delay tests: %+v %v", d, err)
	}
	// The group tests its members on first use and settles on GOOD.
	var now string
	for i := 0; i < 50 && now != "GOOD"; i++ {
		_, _ = get(t, mixed, backend.URL)
		groups, err := c.Groups()
		if err != nil {
			t.Fatal(err)
		}
		for _, g := range groups {
			if g.Name == "Auto" {
				now = g.Now
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if now != "GOOD" {
		t.Fatalf("Auto is on %q, want GOOD", now)
	}
	if body, err := get(t, mixed, backend.URL); err != nil || body != "ok" {
		t.Fatalf("through Auto: %q %v", body, err)
	}

	// Reload with GOOD on a path the server does not serve: it stops
	// working, so the old Xray instance is not the one answering.
	if err := c.Start(profileFor("/elsewhere")); err != nil {
		t.Fatal(err)
	}
	d, err = c.Test(context.Background(), []string{"GOOD"}, backend.URL, 3*time.Second)
	if err != nil || len(d) != 1 || d[0].Error == "" {
		t.Fatalf("after reload: %+v %v, want an error", d, err)
	}
	if err := c.Start(profileFor("/xh")); err != nil {
		t.Fatal(err)
	}
	d, err = c.Test(context.Background(), []string{"GOOD"}, backend.URL, 5*time.Second)
	if err != nil || len(d) != 1 || d[0].Error != "" {
		t.Fatalf("after reloading back: %+v %v", d, err)
	}

	// Stopped, the lines leave no connection to the server behind (Xray
	// itself would keep its HTTP clients' idle ones).
	xhttpLines.mu.Lock()
	running := append([]*xhttpLine(nil), xhttpLines.lines...)
	xhttpLines.mu.Unlock()
	if len(running) == 0 {
		t.Fatal("no running lines")
	}
	c.Stop()
	for _, l := range running {
		l.mu.Lock()
		n := len(l.conns)
		l.mu.Unlock()
		if n != 0 {
			t.Errorf("%d server connections left open", n)
		}
	}
	xhttpLines.mu.Lock()
	left := len(xhttpLines.lines)
	xhttpLines.mu.Unlock()
	if left != 0 {
		t.Errorf("%d lines still registered", left)
	}
}

// TestXHTTPServerProcess is the Xray server of TestXHTTPMemory, run in a
// child process so that only the client's memory is measured.
func TestXHTTPServerProcess(t *testing.T) {
	mode := os.Getenv("LINKER_XHTTP_SERVER")
	if mode == "" {
		t.Skip("child process of TestXHTTPMemory")
	}
	sink, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		// Each connection: read everything sent, and send without end.
		for {
			c, err := sink.Accept()
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(io.Discard, c) }()
			go func() {
				b := make([]byte, 32<<10)
				for {
					if _, err := c.Write(b); err != nil {
						return
					}
					if os.Getenv("LINKER_XHTTP_PACE") != "" {
						time.Sleep(16 * time.Millisecond) // about 2 MB/s
					}
				}
			}()
		}
	}()
	site := httptest.NewUnstartedServer(http.NotFoundHandler())
	site.TLS = &tls.Config{MinVersion: tls.VersionTLS13, NextProtos: []string{"h2", "http/1.1"}}
	site.StartTLS()
	priv, _ := ecdh.X25519().GenerateKey(rand.Reader)
	port := xrayServer(t, "", func() (string, *serial.TypedMessage) {
		r := &reality.Config{Dest: site.Listener.Addr().String(), Type: "tcp", ServerNames: []string{"localhost"},
			PrivateKey: priv.Bytes(), ShortIds: [][]byte{{0xab, 0x12, 0, 0, 0, 0, 0, 0}}}
		return serial.GetMessageType(r), serial.ToTypedMessage(r)
	})
	fmt.Printf("XHTTP-SERVER %d %s %s\n", port, base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes()), sink.Addr())
	select {}
}

// TestXHTTPMemory measures the client side's memory with XHTTP lines idle
// and with connections uploading and downloading at once, in packet-up
// mode (the one that buffers most). Run by hand:
//
//	LINKER_XHTTP_MEM=1 go test -tags "$(TAGS)" -run TestXHTTPMemory -v ./internal/core/singbox
//
// and with ",with_low_memory" added for the iOS Packet Tunnel's caps.
func TestXHTTPMemory(t *testing.T) {
	if os.Getenv("LINKER_XHTTP_MEM") == "" {
		t.Skip("set LINKER_XHTTP_MEM=1 to measure")
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestXHTTPServerProcess$")
	cmd.Env = append(os.Environ(), "LINKER_XHTTP_SERVER=1", "LINKER_XHTTP_MEM=")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	var port int
	var pub, sinkAddr string
	sc := bufio.NewScanner(out)
	for sc.Scan() {
		if _, err := fmt.Sscanf(sc.Text(), "XHTTP-SERVER %d %s %s", &port, &pub, &sinkAddr); err == nil {
			break
		}
	}
	if port == 0 {
		t.Fatal("no server")
	}
	go func() { _, _ = io.Copy(io.Discard, out) }()

	if os.Getenv("LINKER_XHTTP_IOS") != "" {
		// As the iOS Packet Tunnel runs (mobile/linkerkit).
		debug.SetMemoryLimit(45 << 20)
		debug.SetGCPercent(50)
	}
	paced := os.Getenv("LINKER_XHTTP_PACE") != ""
	// live is the heap that survives a collection, plus stacks: what the
	// buffers really hold.
	type sample struct{ live, rss uint64 }
	measure := func() sample {
		runtime.GC()
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		return sample{m.HeapAlloc + m.StackInuse, rss()}
	}
	mb := func(b uint64) string { return fmt.Sprintf("%.1f MB", float64(b)/(1<<20)) }

	for _, mode := range []string{"packet-up", "stream-up"} {
		debug.FreeOSMemory()
		before := measure()
		mixed := freePort(t)
		var proxies, names []string
		const lines = 5
		for i := 0; i < lines; i++ {
			name := fmt.Sprintf("X%d", i)
			names = append(names, name)
			proxies = append(proxies, fmt.Sprintf("  - {uri: %q}", fmt.Sprintf(
				"vless://%s@127.0.0.1:%d?security=reality&sni=localhost&fp=chrome&pbk=%s&sid=ab12&type=xhttp&path=%%2Fxh&mode=%s#%s",
				xhttpTestUUID, port, pub, mode, name)))
		}
		y := fmt.Sprintf("mode: rule\nlisten: 127.0.0.1:%d\nlog_level: error\ndns: {remote: [], direct: [system]}\nproxies:\n%s\ngroups:\n  - {name: Proxy, type: select, proxies: [%s]}\nrules:\n  - MATCH,Proxy\n",
			mixed, strings.Join(proxies, "\n"), strings.Join(names, ", "))
		c := New()
		if err := c.Start(compileProfile(t, y, compile.Options{})); err != nil {
			t.Fatal(err)
		}
		debug.FreeOSMemory()
		idle := measure()
		t.Logf("%s: before %s live / %s RSS; %d XHTTP lines idle: %s live / %s RSS", mode, mb(before.live), mb(before.rss), lines, mb(idle.live), mb(idle.rss))

		for _, conns := range []int{1, 4, 8} {
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			var peak sample
			var moved atomic.Int64
			var wg sync.WaitGroup
			for i := 0; i < conns; i++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					d := net.Dialer{}
					conn, err := d.DialContext(ctx, "tcp", fmt.Sprintf("127.0.0.1:%d", mixed))
					if err != nil {
						return
					}
					defer conn.Close()
					fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", sinkAddr, sinkAddr)
					br := bufio.NewReader(conn)
					if _, err := http.ReadResponse(br, nil); err != nil {
						return
					}
					go func() {
						<-ctx.Done()
						conn.Close()
					}()
					go func() {
						b := make([]byte, 32<<10)
						for ctx.Err() == nil {
							n, err := conn.Write(b)
							moved.Add(int64(n))
							if err != nil {
								return
							}
							if paced {
								time.Sleep(16 * time.Millisecond)
							}
						}
					}()
					n, _ := io.Copy(io.Discard, br)
					moved.Add(n)
				}()
			}
			time.Sleep(time.Second) // under way
			for ctx.Err() == nil {
				s := measure()
				peak.live, peak.rss = max(peak.live, s.live), max(peak.rss, s.rss)
				time.Sleep(250 * time.Millisecond)
			}
			wg.Wait()
			cancel()
			pace := "unthrottled"
			if paced {
				pace = "2 MB/s each way"
			}
			t.Logf("%s, %d connections up+down (%s): peak live %s (+%s over idle), peak RSS %s; moved %s",
				mode, conns, pace, mb(peak.live), mb(peak.live-min(peak.live, idle.live)), mb(peak.rss), mb(uint64(moved.Load())))
		}
		c.Stop()
	}
}

// rss is this process's resident memory (Linux), 0 elsewhere.
func rss() uint64 {
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return 0
	}
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "VmRSS:") {
			var kb uint64
			fmt.Sscanf(strings.TrimSpace(strings.TrimPrefix(l, "VmRSS:")), "%d", &kb)
			return kb << 10
		}
	}
	return 0
}
