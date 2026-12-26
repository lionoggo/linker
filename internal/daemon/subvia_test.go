package daemon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/sysproxy"
)

// A subscription set to update through the system proxy goes through it,
// and only through it, when it is another program's; when it is Linker
// itself, none is set or only a PAC file, it updates automatically and
// says why.
func TestSubscriptionUpdateViaSystemProxy(t *testing.T) {
	var direct, proxied atomic.Int32
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Test-Proxy") != "" {
			proxied.Add(1)
		} else {
			direct.Add(1)
		}
		io.WriteString(w, providerYAML("HK-1"))
	}))
	defer origin.Close()
	// The system proxy: another program's HTTP proxy.
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req, _ := http.NewRequest(r.Method, r.URL.String(), nil)
		req.Header = r.Header.Clone()
		req.Header.Set("X-Test-Proxy", "1")
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		w.WriteHeader(resp.StatusCode)
		io.Copy(w, resp.Body)
	}))
	defer proxy.Close()
	proxyAddr := strings.TrimPrefix(proxy.URL, "http://")

	s, _ := newHistService(t)
	var sys sysproxy.Proxies
	var sysErr error
	s.sysProxies = func() (sysproxy.Proxies, error) { return sys, sysErr }
	count := func() (int32, int32) { return direct.Swap(0), proxied.Swap(0) }

	// Through the system proxy, not directly.
	sys = sysproxy.Proxies{HTTP: proxyAddr, HTTPS: proxyAddr}
	var req api.SubscriptionAdd
	req.Name, req.URL, req.Update, req.UpdateVia = "air", origin.URL+"/sub", true, "system-proxy"
	if _, err := s.AddSubscription(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if d, p := count(); d != 0 || p != 1 {
		t.Fatalf("add: %d direct, %d through the proxy", d, p)
	}
	info := s.Subscriptions(false)[0]
	if info.UpdateVia != profile.UpdateViaSystemProxy || info.UpdateViaNote != "" || info.Nodes != 1 {
		t.Fatalf("after add: %+v", info)
	}

	update := func() api.SubscriptionUpdateResult {
		t.Helper()
		res, err := s.UpdateSubscriptions(context.Background(), []string{"air"})
		if err != nil {
			t.Fatal(err)
		}
		return res[0]
	}
	// The system proxy is Linker's own port: automatically, saying so.
	_, port, _ := net.SplitHostPort(s.prof.Listen)
	for _, host := range []string{"127.0.0.1", "localhost", "::1"} {
		sys = sysproxy.Proxies{HTTPS: net.JoinHostPort(host, port), HTTP: net.JoinHostPort(host, port)}
		if res := update(); res.Error != "" {
			t.Fatalf("%s: %+v", host, res)
		}
		if d, p := count(); d != 1 || p != 0 {
			t.Fatalf("%s: %d direct, %d through the proxy", host, d, p)
		}
		if n := s.Subscriptions(false)[0].UpdateViaNote; n != viaNoteLinker {
			t.Fatalf("%s: note %q", host, n)
		}
	}
	found := false
	for _, e := range s.Events(0).Events {
		found = found || strings.Contains(e.Text, "air: set to update through the system proxy, but the system proxy is Linker itself; updating automatically")
	}
	if !found {
		t.Fatalf("no event: %+v", s.Events(0).Events)
	}
	for _, c := range []struct {
		sys  sysproxy.Proxies
		err  error
		note string
	}{
		{sysproxy.Proxies{}, nil, viaNoteNone},
		{sysproxy.Proxies{PAC: true}, nil, viaNotePAC},
		{sysproxy.Proxies{}, errors.New("no access"), viaNoteUnreadable},
		{sysproxy.Proxies{}, fmt.Errorf("%w (desktop: none detected)", sysproxy.ErrUnsupported), viaNoteNone},
		// Only an HTTPS proxy, for an http:// subscription: none to use.
		{sysproxy.Proxies{HTTPS: proxyAddr}, nil, viaNoteNone},
	} {
		sys, sysErr = c.sys, c.err
		if res := update(); res.Error != "" {
			t.Fatalf("%+v: %+v", c, res)
		}
		if n := s.Subscriptions(false)[0].UpdateViaNote; n != c.note {
			t.Fatalf("%+v: note %q", c, n)
		}
	}
	sysErr = nil
	count()

	// A system proxy that does not answer: an error naming it, no other way.
	dead, _ := net.Listen("tcp", "127.0.0.1:0")
	deadAddr := dead.Addr().String()
	dead.Close()
	sys = sysproxy.Proxies{HTTP: deadAddr}
	if res := update(); !strings.Contains(res.Error, "through the system proxy "+deadAddr) {
		t.Fatalf("dead proxy: %+v", res)
	}
	if d, p := count(); d != 0 || p != 0 {
		t.Fatalf("dead proxy: %d direct, %d through the proxy", d, p)
	}

	// Back to automatic: no note, directly.
	auto := "automatic"
	if _, err := s.SetSubscription(api.SubscriptionSet{Name: "air", UpdateVia: &auto}); err != nil {
		t.Fatal(err)
	}
	sys = sysproxy.Proxies{HTTP: proxyAddr}
	if res := update(); res.Error != "" {
		t.Fatal(res.Error)
	}
	if d, p := count(); d != 1 || p != 0 {
		t.Fatalf("automatic: %d direct, %d through the proxy", d, p)
	}
	if info := s.Subscriptions(false)[0]; info.UpdateVia != "" || info.UpdateViaNote != "" {
		t.Fatalf("automatic: %+v", info)
	}

	// Anything else is refused.
	bad := "vpn"
	if _, err := s.SetSubscription(api.SubscriptionSet{Name: "air", UpdateVia: &bad}); err == nil {
		t.Fatal("update_via vpn accepted")
	}
	req.Name, req.UpdateVia = "other", "bogus"
	if _, err := s.AddSubscription(context.Background(), req); err == nil {
		t.Fatal("update_via bogus accepted")
	}
	if err := profileCheck(t, "subscriptions:\n  - {name: x, url: \"https://e.example/s\", update_via: tunnel}\n"); err == nil {
		t.Fatal("profile with update_via tunnel accepted")
	}
}

// profileCheck parses and resolves a profile.
func profileCheck(t *testing.T, y string) error {
	t.Helper()
	p, err := profile.Parse([]byte(y))
	if err != nil {
		return err
	}
	_, err = p.Resolve(nil)
	return err
}
