// Package unlocktest answers service checks offline, as the services do in
// each case (available with a region, own titles only, blocked, an
// "unavailable" page, 429, a timeout, a page no rule knows), through local
// TLS servers. It is imported only from _test.go files.
package unlocktest

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/chenhg5/linker/internal/core"
)

// Routes answer by host and path: "www.netflix.com/title/81280792".
type Routes map[string]http.HandlerFunc

// Merge joins routes; later ones win.
func Merge(rs ...Routes) Routes {
	out := Routes{}
	for _, r := range rs {
		maps.Copy(out, r)
	}
	return out
}

func (rs Routes) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h, ok := rs[r.Host+r.URL.Path]; ok {
		h(w, r)
		return
	}
	if h, ok := rs[r.Host+"/*"]; ok {
		h(w, r)
		return
	}
	http.NotFound(w, r)
}

// Prober is a core.Prober whose lines are local TLS servers: each line
// answers with its own routes, whatever host a probe names. A line with
// no routes fails to connect.
type Prober struct {
	mu      sync.Mutex
	servers map[string]*httptest.Server
	// Before, when set, is called at the start of every probe.
	Before func(line string, req core.ProbeRequest)
	calls  map[string]int
}

// New starts a server per line; a line with nil routes has none (it
// fails to connect).
func New(t testing.TB, lines map[string]Routes) *Prober {
	p := &Prober{servers: map[string]*httptest.Server{}, calls: map[string]int{}}
	for line, routes := range lines {
		if routes == nil {
			continue
		}
		srv := httptest.NewTLSServer(routes)
		t.Cleanup(srv.Close)
		p.servers[line] = srv
	}
	return p
}

// Calls counts the probes to a host ("" for all).
func (p *Prober) Calls(host string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	if host == "" {
		n := 0
		for _, c := range p.calls {
			n += c
		}
		return n
	}
	return p.calls[host]
}

// Probe implements core.Prober with core.HTTPProbe, the HTTP side of the
// real cores. The test servers' certificates are not checked.
func (p *Prober) Probe(ctx context.Context, line string, req core.ProbeRequest) (core.ProbeResponse, error) {
	if p.Before != nil {
		p.Before(line, req)
	}
	p.mu.Lock()
	srv := p.servers[line]
	host := req.URL
	if i := strings.Index(host, "://"); i >= 0 {
		host = host[i+3:]
	}
	host, _, _ = strings.Cut(host, "/")
	p.calls[host]++
	p.mu.Unlock()
	if srv == nil {
		return core.ProbeResponse{}, errors.New("connection refused")
	}
	addr := srv.Listener.Addr().String()
	dial := func(ctx context.Context, network, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, addr)
	}
	return core.HTTPProbe(ctx, dial, &tls.Config{InsecureSkipVerify: true}, req)
}

func trace(host, region string) Routes {
	return Routes{host + "/cdn-cgi/trace": func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "fl=1\nh=%s\nip=203.0.113.9\nts=1\nvisit_scheme=https\nloc=%s\ntls=TLSv1.3\n", host, region)
	}}
}

func ok(body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) }
}

func status(code int, body string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(code)
		fmt.Fprint(w, body)
	}
}

func redirect(to string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, to, http.StatusFound) }
}

// netflixCountry is Netflix's "page not found", naming the country.
func netflixCountry(region string) http.HandlerFunc {
	return status(404, strings.Repeat("<!-- -->", 3000)+`"requestCountry":{"supportedLocales":["en"],"id":"`+region+`","countryName":"X"}`)
}

// NetflixFull: the full library in region. Outside the US a title moves
// under the country's path (/jp-en/title/...); in the US it stays.
func NetflixFull(region string) Routes {
	r := Routes{"www.netflix.com/title/99999999": netflixCountry(region)}
	for _, id := range []string{"81280792", "70143836", "80018499"} {
		if region == "US" {
			r["www.netflix.com/title/"+id] = ok("<html>title</html>")
			continue
		}
		path := "/" + strings.ToLower(region) + "-en/title/" + id
		r["www.netflix.com/title/"+id] = redirect("https://www.netflix.com" + path)
		r["www.netflix.com"+path] = ok("<html>title</html>")
	}
	return r
}

// NetflixOriginals: only Netflix's own titles (US: the region comes from
// the "page not found" answer).
func NetflixOriginals(region string) Routes {
	return Routes{
		"www.netflix.com/title/81280792": status(404, "not here"),
		"www.netflix.com/title/70143836": status(404, "not here"),
		"www.netflix.com/title/80018499": ok("<html>original</html>"),
		"www.netflix.com/title/99999999": netflixCountry(region),
	}
}

// NetflixElsewhere sends every title to a page no rule knows.
func NetflixElsewhere() Routes {
	return Routes{"www.netflix.com/browse": ok("<html>browse</html>"), "www.netflix.com/*": redirect("https://www.netflix.com/browse")}
}

// NetflixBlocked: Netflix refuses the address.
func NetflixBlocked() Routes {
	return Routes{"www.netflix.com/*": status(403, "Forbidden")}
}

// DisneyAvailable: Disney+ answers with its region in a header.
func DisneyAvailable(region string) Routes {
	return Routes{"www.disneyplus.com/": func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Region", strings.ToLower(region))
		w.Header().Set("Physical-Location", region)
		fmt.Fprint(w, "<html>disney</html>")
	}}
}

// DisneyUnavailable: Disney+ sends the visitor to its "unavailable" page.
func DisneyUnavailable() Routes {
	return Routes{
		"www.disneyplus.com/":                    redirect("https://www.disneyplus.com/welcome/unavailable"),
		"www.disneyplus.com/welcome/unavailable": ok("<html>Disney+ is not available in your region</html>"),
	}
}

func youtube(body string) Routes {
	return Routes{"m.youtube.com/premium": ok(body)}
}

// YouTubeAvailable: Premium is offered; the page is long and the region
// sits in its config.
func YouTubeAvailable(region string) Routes {
	return youtube(`<html><script>ytcfg.set({"INNERTUBE_CONTEXT_GL":"` + region + `","INNERTUBE_CONTEXT_HL":"en"})</script>` +
		strings.Repeat("<div>ad-free</div>", 20000) + `{"title":{"content":"YouTube Premium"}}</html>`)
}

// YouTubeBlocked: the page says Premium is not offered here.
func YouTubeBlocked(region string) Routes {
	return youtube(`<html><script>ytcfg.set({"INNERTUBE_CONTEXT_GL":"` + region + `"})</script>` +
		strings.Repeat("<div>x</div>", 1000) + `{"title":{"content":"YouTube Premium is not available in your country"}}</html>`)
}

// YouTubeHuge: a page longer than the check reads, without the marker in
// what it read: nothing can be said.
func YouTubeHuge(region string) Routes {
	return youtube(`<html><script>ytcfg.set({"INNERTUBE_CONTEXT_GL":"` + region + `"})</script>` + strings.Repeat("x", 1100<<10))
}

// YouTubeConsent: in Europe, a redirect to cookie consent naming the region.
func YouTubeConsent(region string) Routes {
	return Routes{"m.youtube.com/premium": redirect("https://consent.youtube.com/m?continue=https%3A%2F%2Fm.youtube.com%2Fpremium&gl=" + region + "&m=1&pc=yt&hl=en&src=1")}
}

// ChatGPTAvailable and ChatGPTBlocked answer as OpenAI's API does.
func ChatGPTAvailable(region string) Routes {
	return Merge(Routes{"api.openai.com/compliance/cookie_requirements": ok(`{"cookie_consent_required": false}`)}, trace("chatgpt.com", region))
}

func ChatGPTBlocked(region string) Routes {
	return Merge(Routes{"api.openai.com/compliance/cookie_requirements": status(403, `{"error":{"code":"unsupported_country","message":"Country, region, or territory not supported"}}`)}, trace("chatgpt.com", region))
}

// ClaudeAvailable answers the page; ClaudeChallenge has Cloudflare ask
// the browser to wait; ClaudeUnavailable redirects to Anthropic's
// "unavailable in region" page.
func ClaudeAvailable(region string) Routes {
	return Merge(Routes{"claude.ai/": ok("<html>Claude</html>")}, trace("claude.ai", region))
}

func ClaudeChallenge(region string) Routes {
	return Merge(Routes{"claude.ai/": status(403, "<html><head><title>Just a moment...</title></head></html>")}, trace("claude.ai", region))
}

func ClaudeUnavailable(region string) Routes {
	return Merge(Routes{
		"claude.ai/": redirect("https://www.anthropic.com/app-unavailable-in-region"),
		"www.anthropic.com/app-unavailable-in-region": ok("<html>unavailable</html>"),
	}, trace("claude.ai", region))
}

// GeminiPage carries the region as three letters, deep in the page.
func GeminiPage(alpha3 string) Routes {
	return Routes{"gemini.google.com/": ok(strings.Repeat("<div></div>", 50000) + `[null,2,1,200,"` + alpha3 + `"]`)}
}

// GeminiConsent: in Europe, a redirect to cookie consent naming the region.
func GeminiConsent(region string) Routes {
	return Routes{
		"gemini.google.com/":    redirect("https://consent.google.com/ml?continue=https://gemini.google.com/&gl=" + region + "&m=0&pc=bard&hl=en&src=1"),
		"consent.google.com/ml": ok("<html>Before you continue</html>"),
	}
}

// RateLimited answers 429 for every path of host.
func RateLimited(host string) Routes {
	return Routes{host + "/*": status(http.StatusTooManyRequests, "slow down")}
}

// Hang never answers host until the request is given up.
func Hang(host string) Routes {
	return Routes{host + "/*": func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }}
}

// Unrecognised answers every path of host with a page no rule knows.
func Unrecognised(host string) Routes {
	return Routes{host + "/*": ok("<html>something else</html>")}
}

// Everything: every built-in service available in region (alpha3 for
// Gemini), the full Netflix library.
func Everything(region, alpha3 string) Routes {
	return Merge(NetflixFull(region), DisneyAvailable(region), YouTubeAvailable(region), ChatGPTAvailable(region),
		ClaudeAvailable(region), GeminiPage(alpha3))
}
