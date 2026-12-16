package daemon

import (
	"errors"
	"net"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

// A subscription URL is a credential: it usually carries a token (in the
// query or the path) that gives anyone who has it the provider's nodes.
// It must not reach logs, errors, the event log, the API (unless asked for
// with ?secrets=true) or the UI. Go's HTTP errors quote the whole URL
// ("Get \"https://…?token=…\": dial tcp …"), so every message about a
// subscription goes through subError first.

// anyURL matches http(s) URLs in free text, up to a quote or space.
var anyURL = regexp.MustCompile(`https?://[^\s"'<>]+`)

// MaskURL shows only where a URL points: "https://example.com/…".
func MaskURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "…"
	}
	return u.Scheme + "://" + u.Host + "/…"
}

// scrubURLs masks every URL in s, and the secret parts of known (the
// subscription's own URL) wherever they appear on their own: the whole
// URL, its path and query, and each query value or path segment long
// enough to be a token.
func scrubURLs(s string, known ...string) string {
	var parts []string
	for _, raw := range known {
		parts = append(parts, urlSecretParts(raw)...)
	}
	// Longest first, so a whole URL goes before its pieces.
	sort.Slice(parts, func(i, j int) bool { return len(parts[i]) > len(parts[j]) })
	s = anyURL.ReplaceAllStringFunc(s, MaskURL)
	for _, p := range parts {
		s = strings.ReplaceAll(s, p, "…")
	}
	return s
}

// urlSecretParts are the pieces of a secret URL to mask wherever they
// show up: the whole URL, its path and query, each query value or path
// segment long enough to be a token, and its user info.
func urlSecretParts(raw string) []string {
	if raw == "" {
		return nil
	}
	parts := []string{raw}
	u, err := url.Parse(raw)
	if err != nil {
		return parts
	}
	if u.RawQuery != "" {
		parts = append(parts, u.RawQuery)
	}
	for _, vs := range u.Query() {
		for _, v := range vs {
			if len(v) >= 6 {
				parts = append(parts, v, url.QueryEscape(v))
			}
		}
	}
	if len(u.Path) > 1 {
		parts = append(parts, u.Path, u.EscapedPath())
	}
	for _, seg := range strings.Split(u.Path, "/") {
		if len(seg) >= 12 {
			parts = append(parts, seg)
		}
	}
	if u.User != nil {
		parts = append(parts, u.User.String())
	}
	return parts
}

// subError is the message to show for a failed subscription fetch: the
// cause without the URL (url.Error's "Get \"<url>\":" prefix dropped), and
// anything left that looks like the URL or its token masked.
func subError(err error, rawURL string) string {
	if err == nil {
		return ""
	}
	var ue *url.Error
	if errors.As(err, &ue) && ue.Err != nil {
		err = ue.Err
	}
	return scrubURLs(err.Error(), rawURL)
}

// Retrying a failing subscription: 5 minutes after the first failure,
// doubling, but never waiting longer than the subscription's interval.
const subRetryFirst = 5 * time.Minute

// subRetryAfter is how long to wait after the last attempt, given how many
// attempts in a row failed and the subscription's update interval.
func subRetryAfter(failures int, interval time.Duration) time.Duration {
	if failures <= 0 {
		return interval
	}
	d := subRetryFirst
	for i := 1; i < failures && d < interval; i++ {
		d *= 2
	}
	return min(d, interval)
}

// tokenURLParts is urlSecretParts for a URL that may or may not carry a
// token (a rule list, the test URL, a DNS server): nothing when it has no
// query, user info or long path segment, so a plain address stays
// readable in the log.
func tokenURLParts(raw string) []string {
	u, err := url.Parse(raw)
	if raw == "" || err != nil || u.Host == "" {
		return nil
	}
	token := u.RawQuery != "" || u.User != nil
	for _, seg := range strings.Split(u.Path, "/") {
		token = token || len(seg) >= 12
	}
	if !token {
		return nil
	}
	return urlSecretParts(raw)
}

// commonDNSLabels are first labels of resolver hosts that name the
// service, not an account.
var commonDNSLabels = map[string]bool{"dns": true, "doh": true, "dot": true, "one": true, "public": true, "family": true, "security": true,
	"adblock": true, "unfiltered": true, "common": true, "base": true, "dns64": true, "cloudflare-dns": true}

// dnsAccountID is the account ID some resolvers put in their host's first
// label (NextDNS tls://abc123.dns.nextdns.io): for an encrypted DNS URL
// with a host of three or more labels whose first is not a common name.
func dnsAccountID(raw string) []string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return nil
	}
	switch u.Scheme {
	case "tls", "quic", "h3", "https":
	default:
		return nil
	}
	host := u.Hostname()
	labels := strings.Split(host, ".")
	if len(labels) < 3 || net.ParseIP(host) != nil || commonDNSLabels[strings.ToLower(labels[0])] || len(labels[0]) < 4 {
		return nil
	}
	return []string{labels[0]}
}

// maskDNSServer shows a DNS server without what could identify an
// account: an account ID label in the host, and any path or query.
func maskDNSServer(raw string) string {
	if !strings.Contains(raw, "://") {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "…"
	}
	host := u.Host
	if id := dnsAccountID(raw); len(id) > 0 {
		host = "***" + strings.TrimPrefix(host, id[0])
	}
	out := u.Scheme + "://" + host
	if (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.User != nil {
		out += "/…"
	}
	return out
}
