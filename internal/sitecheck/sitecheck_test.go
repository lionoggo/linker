package sitecheck

import (
	"bufio"
	"context"
	"crypto/x509"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"
)

// connectProxy is a minimal HTTP CONNECT proxy; refuse answers 502.
func connectProxy(t *testing.T, refuse bool) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				req, err := http.ReadRequest(bufio.NewReader(c))
				if err != nil || req.Method != http.MethodConnect {
					return
				}
				if refuse {
					io.WriteString(c, "HTTP/1.1 502 Bad Gateway\r\n\r\n")
					return
				}
				up, err := net.Dial("tcp", req.Host)
				if err != nil {
					return
				}
				defer up.Close()
				io.WriteString(c, "HTTP/1.1 200 Connection established\r\n\r\n")
				go io.Copy(up, c)
				io.Copy(c, up)
			}()
		}
	}()
	return ln.Addr().String()
}

func TestDo(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodHead || r.Header.Get("User-Agent") != UserAgent {
			t.Errorf("%s %q", r.Method, r.Header.Get("User-Agent"))
		}
		w.WriteHeader(http.StatusForbidden)
	}))
	defer srv.Close()
	_, ps, _ := net.SplitHostPort(srv.Listener.Addr().String())
	port, _ := strconv.Atoi(ps)
	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	ok := Options{Roots: roots, Port: port}
	proxy := connectProxy(t, false)

	var seen int
	v := Do(context.Background(), proxy, "127.0.0.1", ok, func(lp int) { seen = lp })
	if v.Fail != "" || v.Status != http.StatusForbidden || v.Latency <= 0 || v.LocalPort == 0 || seen != v.LocalPort {
		t.Fatalf("reached: %+v (seen %d)", v, seen)
	}
	// A certificate that is not the site's: tls.
	if v := Do(context.Background(), proxy, "127.0.0.1", Options{Port: port}, nil); v.Fail != FailTLS {
		t.Fatalf("untrusted certificate: %+v", v)
	}
	// Linker could not reach the site: connect.
	if v := Do(context.Background(), connectProxy(t, true), "127.0.0.1", ok, nil); v.Fail != FailConnect {
		t.Fatalf("502: %+v", v)
	}
	// Nothing listens on the proxy port: proxy.
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	dead := ln.Addr().String()
	ln.Close()
	if v := Do(context.Background(), dead, "127.0.0.1", ok, nil); v.Fail != FailProxy {
		t.Fatalf("no proxy: %+v", v)
	}
	// A site that never answers: timeout.
	slow, _ := net.Listen("tcp", "127.0.0.1:0")
	defer slow.Close()
	go func() {
		for {
			c, err := slow.Accept()
			if err != nil {
				return
			}
			defer c.Close()
		}
	}()
	_, sp, _ := net.SplitHostPort(slow.Addr().String())
	spn, _ := strconv.Atoi(sp)
	if v := Do(context.Background(), proxy, "127.0.0.1", Options{Roots: roots, Port: spn, Timeout: 300 * time.Millisecond}, nil); v.Fail != FailTimeout {
		t.Fatalf("silent site: %+v", v)
	}
}

func TestMedianSelectHint(t *testing.T) {
	ms := time.Millisecond
	if Median(nil) != 0 || Median([]time.Duration{3 * ms, 1 * ms, 2 * ms}) != 2*ms || Median([]time.Duration{4 * ms, 1 * ms}) != 2500*time.Microsecond {
		t.Fatal("median")
	}
	if s, err := Select([]string{"claude", "baidu"}); err != nil || len(s) != 2 || s[0].ID != "baidu" {
		t.Fatalf("select: %v %v", s, err)
	}
	if _, err := Select([]string{"nope"}); err == nil {
		t.Fatal("unknown site selected")
	}
	bySite := func(id string) Site {
		s, err := Select([]string{id})
		if err != nil {
			t.Fatal(err)
		}
		return s[0]
	}
	baidu, vk, aparat, google := bySite("baidu"), bySite("vk"), bySite("aparat"), bySite("google")
	for _, c := range []struct {
		site            Site
		f               Facts
		direct, reached bool
		fail, want      string
	}{
		{baidu, Facts{LocalDirect: []string{"cn"}}, false, true, "", HintChinaViaLine},
		{vk, Facts{LocalDirect: []string{"ru"}}, false, true, "", HintRussiaViaLine},
		{aparat, Facts{LocalDirect: []string{"ru", "ir"}}, false, true, "", HintIranViaLine},
		{vk, Facts{LocalDirect: []string{"cn"}}, false, true, "", ""},
		{vk, Facts{}, true, false, FailTimeout, ""}, // down, not blocked
		{baidu, Facts{}, false, true, "", ""},       // no sign the person is in China
		{baidu, Facts{LocalDirect: []string{"cn"}}, true, true, "", ""},
		{google, Facts{}, true, false, FailTimeout, HintBlockedDirect},
		{google, Facts{}, true, true, FailTimeout, ""}, // reached on another try
		{google, Facts{}, false, false, FailTimeout, ""},
		{google, Facts{}, true, false, FailProxy, ""}, // Linker's own port
	} {
		if got := Hint(c.site, c.f, c.direct, c.reached, c.fail); got != c.want {
			t.Errorf("%s %+v direct %v reached %v %s: %q, want %q", c.site.ID, c.f, c.direct, c.reached, c.fail, got, c.want)
		}
	}
}
