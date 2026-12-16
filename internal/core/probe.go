package core

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Prober is implemented by cores that can make one HTTP request through a
// named outbound (node or group) and report what came back: the service
// availability checks (internal/unlock). The request never goes through
// the person's rules, never reuses their connections and carries no
// cookies or credentials; ValidateProbe says what a request may ask for.
type Prober interface {
	Probe(ctx context.Context, outbound string, req ProbeRequest) (ProbeResponse, error)
}

// ProbeRequest is one request of a service check.
type ProbeRequest struct {
	Method          string            `json:"method"`           // GET or HEAD
	URL             string            `json:"url"`              // https only, port 443, a public host name
	Header          map[string]string `json:"header,omitempty"` // ProbeHeaders only; others are dropped
	FollowRedirects bool              `json:"follow_redirects,omitempty"`
	MaxBody         int64             `json:"max_body,omitempty"` // 0: DefaultProbeBody; at most MaxProbeBody
}

// ProbeResponse is what came back.
type ProbeResponse struct {
	Status int `json:"status"`
	// Header holds the response headers (canonical names, values joined
	// with ", "), without cookies.
	Header   map[string]string `json:"header,omitempty"`
	FinalURL string            `json:"final_url"`
	Body     []byte            `json:"body,omitempty"` // at most MaxBody bytes
	// Truncated: the body was longer than MaxBody and was cut.
	Truncated bool `json:"truncated,omitempty"`
}

// Probe limits. A service's pages can be large (the markers a check
// reads sit hundreds of kilobytes in), so a request may ask for up to
// 1 MB; most ask for far less.
const (
	DefaultProbeBody = 64 << 10
	MaxProbeBody     = 1 << 20
	ProbeTimeout     = 10 * time.Second
	MaxProbeRedirect = 5
)

// ProbeHeaders are the request headers a probe may send.
var ProbeHeaders = []string{"User-Agent", "Accept", "Accept-Language", "Referer"}

// ValidateProbe checks what a probe may ask for: GET or HEAD, an https
// URL on port 443 whose host is a public name (ValidateProbeURL), and a
// body cap within MaxProbeBody. Headers outside ProbeHeaders are not an
// error here; cores drop them.
func ValidateProbe(req ProbeRequest) error {
	if req.Method != "GET" && req.Method != "HEAD" {
		return errors.New("probe: only GET and HEAD")
	}
	if req.MaxBody < 0 || req.MaxBody > MaxProbeBody {
		return errors.New("probe: body cap out of range")
	}
	return ValidateProbeURL(req.URL)
}

// localSuffixes are names that never reach a public service.
var localSuffixes = []string{"localhost", "local", "lan", "internal", "intranet", "home", "home.arpa", "localdomain", "corp", "private", "test", "invalid", "onion", "example"}

// ValidateProbeURL accepts https URLs on port 443 whose host is a name
// with a dot: no IP address, no localhost and no local-only name
// (.local, .lan, .internal, .home.arpa, ...), and no user info.
func ValidateProbeURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return errors.New("probe: not a URL")
	}
	if u.Scheme != "https" {
		return errors.New("probe: https only")
	}
	if u.User != nil {
		return errors.New("probe: no user info in the URL")
	}
	if p := u.Port(); p != "" && p != "443" {
		return errors.New("probe: port 443 only")
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" {
		return errors.New("probe: no host")
	}
	if net.ParseIP(host) != nil || strings.Trim(host, "0123456789.") == "" || strings.HasPrefix(host, "0x") {
		return errors.New("probe: a host name, not an address")
	}
	if !strings.Contains(host, ".") {
		return errors.New("probe: a public host name")
	}
	for _, s := range localSuffixes {
		if host == s || strings.HasSuffix(host, "."+s) {
			return errors.New("probe: a public host name")
		}
	}
	for _, r := range host {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '.') {
			return errors.New("probe: a public host name")
		}
	}
	return nil
}

// HTTPProbe makes the request of a probe over connections from dial, on
// a client of its own: no keep-alive, no cookie jar, no proxy from the
// environment, within ProbeTimeout. It checks req (ValidateProbe), sends
// only ProbeHeaders, follows redirects only when asked, at most
// MaxProbeRedirect times and only to addresses a probe may visit
// (otherwise the redirect itself is the answer), drops the response's
// cookies and caps the body. tlsConf is nil but in tests.
func HTTPProbe(ctx context.Context, dial func(ctx context.Context, network, addr string) (net.Conn, error), tlsConf *tls.Config, req ProbeRequest) (ProbeResponse, error) {
	var out ProbeResponse
	if err := ValidateProbe(req); err != nil {
		return out, err
	}
	max := req.MaxBody
	if max == 0 {
		max = DefaultProbeBody
	}
	ctx, cancel := context.WithTimeout(ctx, ProbeTimeout)
	defer cancel()
	tr := &http.Transport{
		DialContext:            dial,
		TLSClientConfig:        tlsConf,
		DisableKeepAlives:      true,
		MaxResponseHeaderBytes: 64 << 10,
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{Transport: tr, CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if !req.FollowRedirects || len(via) > MaxProbeRedirect || ValidateProbeURL(r.URL.String()) != nil {
			return http.ErrUseLastResponse
		}
		return nil
	}}
	hreq, err := http.NewRequestWithContext(ctx, req.Method, req.URL, nil)
	if err != nil {
		return out, errors.New("probe: bad request")
	}
	for k, v := range req.Header {
		if name := ProbeHeader(k); name != "" {
			hreq.Header.Set(name, v)
		}
	}
	resp, err := client.Do(hreq)
	if err != nil {
		return out, err
	}
	defer resp.Body.Close()
	out.Status = resp.StatusCode
	out.FinalURL = resp.Request.URL.String()
	out.Header = map[string]string{}
	for k, v := range resp.Header {
		if k == "Set-Cookie" || k == "Set-Cookie2" {
			continue
		}
		out.Header[k] = strings.Join(v, ", ")
	}
	if req.Method == http.MethodHead {
		return out, nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return out, err
	}
	if int64(len(body)) > max {
		body, out.Truncated = body[:max], true
	}
	out.Body = body
	return out, nil
}

// ProbeHeader is the canonical name of an allowed probe header, or "".
func ProbeHeader(name string) string {
	for _, h := range ProbeHeaders {
		if strings.EqualFold(h, name) {
			return h
		}
	}
	return ""
}
