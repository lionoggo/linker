// Package sitecheck visits a few well-known sites through Linker's own
// proxy port, the way an app that uses the system proxy would, and says
// how each try went. It knows nothing of the core: the daemon finds each
// try's connection in the core (by the local port Visit reports) to tell
// which rule matched and which line it left through.
package sitecheck

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/chenhg5/linker/internal/region"
)

// Site categories.
const (
	China  = "china"  // sites in mainland China
	Russia = "russia" // sites in Russia
	Iran   = "iran"   // sites in Iran
	Global = "global" // sites often blocked in these countries
	AI     = "ai"     // AI services
)

// Site is one site the check visits.
type Site struct {
	ID       string
	Name     string
	Host     string
	Category string
}

// Sites is the fixed list, in the order shown.
var Sites = []Site{
	{"baidu", "Baidu", "www.baidu.com", China},
	{"bilibili", "Bilibili", "www.bilibili.com", China},
	{"yandex", "Yandex", "ya.ru", Russia},
	{"vk", "VK", "vk.com", Russia},
	{"digikala", "Digikala", "www.digikala.com", Iran},
	{"aparat", "Aparat", "www.aparat.com", Iran},
	{"google", "Google", "www.google.com", Global},
	{"youtube", "YouTube", "www.youtube.com", Global},
	{"github", "GitHub", "github.com", Global},
	{"chatgpt", "ChatGPT", "chatgpt.com", AI},
	{"claude", "Claude", "claude.ai", AI},
}

// local is the category of a country's sites, by its region id.
var local = map[string]string{region.China: China, region.Russia: Russia, region.Iran: Iran}

// Local says whether a site belongs to a country (it should open directly
// there), rather than to the world.
func (s Site) Local() bool {
	return s.Category == China || s.Category == Russia || s.Category == Iran
}

// Usual reports whether a check visits s when no site is asked for: every
// global and AI site, and those of the countries (region ids) the profile
// sends directly; China's when there is none.
func (s Site) Usual(direct []string) bool {
	if !s.Local() {
		return true
	}
	if len(direct) == 0 {
		return s.Category == China
	}
	return slices.ContainsFunc(direct, func(id string) bool { return local[id] == s.Category })
}

// Select returns the sites with these ids, in list order; none: all.
func Select(ids []string) ([]Site, error) {
	if len(ids) == 0 {
		return slices.Clone(Sites), nil
	}
	var out []Site
	for _, id := range ids {
		if !slices.ContainsFunc(Sites, func(s Site) bool { return s.ID == id }) {
			return nil, fmt.Errorf("unknown site %q (sites: %s)", id, strings.Join(IDs(), ", "))
		}
	}
	for _, s := range Sites {
		if slices.Contains(ids, s.ID) {
			out = append(out, s)
		}
	}
	return out, nil
}

// IDs are the sites' ids.
func IDs() []string {
	out := make([]string, len(Sites))
	for i, s := range Sites {
		out[i] = s.ID
	}
	return out
}

// UserAgent is a plain browser's: nothing of the person's is sent.
const UserAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

// Failure kinds of a try (Visit.Fail).
const (
	FailProxy   = "proxy"   // Linker's proxy port did not answer
	FailConnect = "connect" // Linker could not reach the site (or a rule rejected it)
	FailTimeout = "timeout" // no answer in time
	FailReset   = "reset"   // the connection was cut
	FailTLS     = "tls"     // the TLS handshake failed (or the certificate is not the site's)
	FailHTTP    = "http"    // no readable HTTP answer
)

// Visit is how one try went.
type Visit struct {
	// LocalPort is the port this side used to reach Linker's proxy port:
	// the core reports it as the connection's source port.
	LocalPort int
	// Status is the site's HTTP status code; 0 when it was not reached.
	// Any status means reached (a 403 too): what it means for the service
	// is for service checks to say.
	Status  int
	Latency time.Duration // from the start to the answer's headers
	Fail    string        // a Fail* kind; "" when the site answered
	Err     error
}

// Options are for tests: a server's own CA and port.
type Options struct {
	Roots   *x509.CertPool // nil: the system's
	Port    int            // 0: 443
	Timeout time.Duration  // whole try; 0: 10 s
}

// Port443 is the port a visit goes to.
func (o Options) Port443() int {
	if o.Port == 0 {
		return 443
	}
	return o.Port
}

// Do visits https://host/ through the HTTP proxy at proxy (host:port):
// CONNECT, a TLS handshake that checks the certificate, then one HEAD
// request without cookies. open is called with the local port while the
// connection is still open, after the answer or the failure, so the
// caller can find it in the core.
func Do(ctx context.Context, proxy, host string, opt Options, open func(localPort int)) Visit {
	port := opt.Port443()
	timeout := opt.Timeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	start := time.Now()
	var v Visit
	fail := func(kind string, err error) Visit {
		v.Fail, v.Err = classify(kind, err), err
		return v
	}
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", proxy)
	if err != nil {
		return fail(FailProxy, err)
	}
	defer conn.Close()
	if a, ok := conn.LocalAddr().(*net.TCPAddr); ok {
		v.LocalPort = a.Port
	}
	defer func() {
		if open != nil {
			open(v.LocalPort)
		}
	}()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	target := net.JoinHostPort(host, strconv.Itoa(port))
	if _, err := fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target); err != nil {
		return fail(FailProxy, err)
	}
	br := bufio.NewReader(conn)
	res, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil {
		return fail(FailConnect, err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fail(FailConnect, fmt.Errorf("Linker answered %s", res.Status))
	}
	tc := tls.Client(&bufConn{Conn: conn, r: br}, &tls.Config{ServerName: host, RootCAs: opt.Roots, NextProtos: []string{"http/1.1"}})
	if err := tc.HandshakeContext(ctx); err != nil {
		return fail(FailTLS, err)
	}
	if _, err := fmt.Fprintf(tc, "HEAD / HTTP/1.1\r\nHost: %s\r\nUser-Agent: %s\r\nAccept: */*\r\nConnection: close\r\n\r\n", host, UserAgent); err != nil {
		return fail(FailHTTP, err)
	}
	ans, err := http.ReadResponse(bufio.NewReader(tc), &http.Request{Method: http.MethodHead})
	if err != nil {
		return fail(FailHTTP, err)
	}
	ans.Body.Close()
	v.Status, v.Latency = ans.StatusCode, time.Since(start)
	return v
}

// bufConn reads through r, which may hold bytes read after the CONNECT
// answer.
type bufConn struct {
	net.Conn
	r *bufio.Reader
}

func (c *bufConn) Read(p []byte) (int, error) { return c.r.Read(p) }

// classify refines kind by what err says: a timeout or a cut connection
// reads the same at every step.
func classify(kind string, err error) string {
	var ne net.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, os.ErrDeadlineExceeded), errors.As(err, &ne) && ne.Timeout():
		return FailTimeout
	case kind != FailProxy && (errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, syscall.ECONNRESET) || errors.Is(err, net.ErrClosed)):
		if kind == FailConnect {
			return FailConnect // Linker closed it: the site could not be reached
		}
		return FailReset
	}
	return kind
}

// Median of ds; 0 for none.
func Median(ds []time.Duration) time.Duration {
	if len(ds) == 0 {
		return 0
	}
	s := slices.Clone(ds)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	if len(s)%2 == 1 {
		return s[len(s)/2]
	}
	return (s[len(s)/2-1] + s[len(s)/2]) / 2
}

// Hints: what looks wrong, in plain words in the app. A hint, not an
// error: people have their own rules, and not everyone is in one of these countries.
const (
	// These: a site of the country went through a line although the
	// profile sends that country's sites directly (an earlier rule catches
	// it): slower, and some of these sites refuse foreign exits.
	HintChinaViaLine  = "china_via_line"
	HintRussiaViaLine = "russia_via_line"
	HintIranViaLine   = "iran_via_line"
	// HintBlockedDirect: a site often blocked in these countries went
	// directly and could not be reached.
	HintBlockedDirect = "blocked_direct"
	// HintDiffers: the rule the connection really matched is not the one
	// route explain predicts (an app rule, a temporary rule, a module).
	HintDiffers = "differs"
)

// Facts are what Linker already knows that decides whether a hint means
// something. Nothing is asked of an outside service for them.
type Facts struct {
	// LocalDirect are the countries (region ids) whose sites the profile
	// sends directly (such as GEOSITE,cn or GEOIP,ru with DIRECT).
	LocalDirect []string
}

// Hint is the hint for a site's outcome, "" for none. direct: the
// connection went out directly; reached: at least one try got an answer;
// fail is the last failure kind.
func Hint(s Site, f Facts, direct, reached bool, fail string) string {
	switch {
	case s.Local() && !direct && slices.ContainsFunc(f.LocalDirect, func(id string) bool { return local[id] == s.Category }):
		return s.Category + "_via_line"
	case !s.Local() && direct && !reached && fail != "" && fail != FailProxy:
		return HintBlockedDirect
	}
	return ""
}
