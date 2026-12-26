package singbox

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/helper"
)

// lanIPv4 is one of this computer's non-loopback IPv4 addresses.
func lanIPv4(t *testing.T) netip.Addr {
	t.Helper()
	ifs, err := net.Interfaces()
	if err != nil {
		t.Skip("no interfaces:", err)
	}
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || i.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if p, err := netip.ParsePrefix(a.String()); err == nil && p.Addr().Is4() && !p.Addr().IsLoopback() && !p.Addr().IsLinkLocalUnicast() {
				return p.Addr()
			}
		}
	}
	t.Skip("this computer has no LAN IPv4 address")
	return netip.Addr{}
}

// TestLANPasswordLoopbackOpen: with allow_lan and lan_auth, the proxy
// port listens on loopback and on a LAN address at once (no OS refuses
// that pair, unlike a wildcard and loopback on Linux). This computer
// connects without a password; the LAN address asks for it.
func TestLANPasswordLoopbackOpen(t *testing.T) {
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "ok") }))
	defer target.Close()
	lan := lanIPv4(t)
	port, socks := freePort(t), freePort(t)
	const user, pass = "phone", "p@ss:w/rd"
	b := compileProfile(t, fmt.Sprintf(`mode: direct
listen: 127.0.0.1:%d
socks_listen: 127.0.0.1:%d
allow_lan: true
lan_auth: {username: %s, password: %q}
`, port, socks, user, pass), compile.Options{LANAddrs: []netip.Addr{lan}})
	if _, err := helper.Sanitize(b, t.TempDir(), t.TempDir()); err != nil {
		t.Fatal("rejected by the Helper's policy:", err)
	}
	c := New()
	if err := c.Start(b); err != nil {
		t.Fatalf("start with loopback and %s on port %d: %v", lan, port, err)
	}
	defer c.Stop()
	get := func(proxy *url.URL) int {
		t.Helper()
		hc := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxy), DisableKeepAlives: true}}
		resp, err := hc.Get(target.URL)
		if err != nil {
			t.Fatalf("via %s: %v", proxy.Redacted(), err)
		}
		defer resp.Body.Close()
		return resp.StatusCode
	}
	host := func(ip string) string { return net.JoinHostPort(ip, fmt.Sprint(port)) }
	for _, tc := range []struct {
		name  string
		proxy *url.URL
		want  int
	}{
		{"loopback, no password", &url.URL{Scheme: "http", Host: host("127.0.0.1")}, http.StatusOK},
		{"LAN, no password", &url.URL{Scheme: "http", Host: host(lan.String())}, http.StatusProxyAuthRequired},
		{"LAN, wrong password", &url.URL{Scheme: "http", User: url.UserPassword(user, "nope"), Host: host(lan.String())}, http.StatusProxyAuthRequired},
		{"LAN, password", &url.URL{Scheme: "http", User: url.UserPassword(user, pass), Host: host(lan.String())}, http.StatusOK},
	} {
		if got := get(tc.proxy); got != tc.want {
			t.Errorf("%s: status %d, want %d", tc.name, got, tc.want)
		}
	}
	// The extra SOCKS port listens on loopback and the LAN address too;
	// on the LAN address a client without the password is turned away
	// (SOCKS5: no acceptable method, 0xFF).
	for _, tc := range []struct {
		ip   string
		want byte
	}{{"127.0.0.1", 0x00}, {lan.String(), 0xFF}} {
		conn, err := net.DialTimeout("tcp", net.JoinHostPort(tc.ip, fmt.Sprint(socks)), 5*time.Second)
		if err != nil {
			t.Fatalf("socks on %s: %v", tc.ip, err)
		}
		conn.SetDeadline(time.Now().Add(5 * time.Second))
		conn.Write([]byte{5, 1, 0}) // version 5, one method: no authentication
		reply := make([]byte, 2)
		_, err = io.ReadFull(conn, reply)
		conn.Close()
		if err != nil {
			t.Fatalf("socks on %s: %v", tc.ip, err)
		}
		if reply[1] != tc.want {
			t.Errorf("socks on %s without a password: method %#x, want %#x", tc.ip, reply[1], tc.want)
		}
	}
}
