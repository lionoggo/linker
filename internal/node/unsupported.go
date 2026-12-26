package node

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"
)

// Codes of lines Linker recognises but cannot connect with. Apps show
// their own words for them (SkippedItem.Code); Reason stays English.
const (
	SkipXHTTP         = "xhttp"          // VMess/Trojan over XHTTP (SplitHTTP); VLESS too in builds without with_xhttp
	SkipAmneziaWG     = "amneziawg"      // no longer sent: an AmneziaWG line, before AmneziaWG support
	SkipAmneziaWGConf = "amneziawg_conf" // no longer sent: an AmneziaWG .conf, before AmneziaWG support
	SkipAmneziaKey    = "amnezia_key"    // an Amnezia app connection key, vpn://
	SkipAmneziaWG15   = "amneziawg_15"   // AmneziaWG 1.5's J1-J3/Itime, which 2.0 dropped
	SkipTLS           = "tls"            // a SOCKS5 line over TLS, which the core can't dial
)

// UnsupportedError is a line Linker understood but cannot connect with:
// Code says which kind, for words the apps translate.
type UnsupportedError struct {
	Code string
	Msg  string
}

func (e *UnsupportedError) Error() string { return e.Msg }

func unsupported(code, format string, args ...any) error {
	return &UnsupportedError{Code: code, Msg: fmt.Sprintf(format, args...)}
}

// skipCode is the code of an UnsupportedError in err, or "".
func skipCode(err error) string {
	var u *UnsupportedError
	if errors.As(err, &u) {
		return u.Code
	}
	return ""
}

// clashSkip is the skipped item of a Clash proxy: the name is the item, so
// it is not repeated in the reason.
func clashSkip(name string, err error) SkippedItem {
	reason := strings.TrimPrefix(err.Error(), fmt.Sprintf("clash proxy %q: ", name))
	return SkippedItem{Item: name, Reason: reason, Code: skipCode(err)}
}

// ClashReason is err's text without the "clash proxy NAME: " the item
// already says, and its skip code.
func ClashReason(name string, err error) (reason, code string) {
	s := clashSkip(name, err)
	return s.Reason, s.Code
}

// schemeLike is a URI scheme (RFC 3986: a letter, then letters, digits,
// "+", "-" or "."), short enough to be one.
func schemeLike(s string) bool {
	if s == "" || len(s) > 16 {
		return false
	}
	for i, r := range s {
		letter := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
		if !letter && (i == 0 || !(r >= '0' && r <= '9' || r == '+' || r == '-' || r == '.')) {
			return false
		}
	}
	return true
}

// lineLabel names a share link that was not imported without showing the
// link itself: its rest is a password or a UUID. It is the link's name
// (#fragment, or a v2rayN vmess "ps"), else "<scheme> line to host:port",
// else "<scheme> line <n>" (n counts the entries from 1).
func lineLabel(line string, n int) string {
	scheme, rest, ok := strings.Cut(line, "://")
	scheme = strings.ToLower(scheme)
	if !ok || !schemeLike(scheme) {
		return fmt.Sprintf("line %d", n)
	}
	if scheme == "vpn" {
		return fmt.Sprintf("Amnezia key (line %d)", n)
	}
	if _, frag, ok := strings.Cut(rest, "#"); ok {
		if name, err := url.PathUnescape(frag); err == nil && strings.TrimSpace(name) != "" {
			return strings.TrimSpace(name)
		}
	}
	if scheme == "vmess" {
		// v2rayN: vmess://base64(JSON with ps, add, port).
		body, _, _ := strings.Cut(rest, "?")
		if dec, err := decodeB64(body); err == nil {
			var v struct {
				PS   string `json:"ps"`
				Add  string `json:"add"`
				Port any    `json:"port"`
			}
			if json.Unmarshal(dec, &v) == nil {
				if strings.TrimSpace(v.PS) != "" {
					return strings.TrimSpace(v.PS)
				}
				if v.Add != "" {
					return fmt.Sprintf("vmess line to %s", net.JoinHostPort(v.Add, fmt.Sprint(v.Port)))
				}
			}
		}
	}
	if u, err := url.Parse(line); err == nil && plainHost(u.Hostname()) {
		host := u.Hostname()
		if p := u.Port(); p != "" {
			host = net.JoinHostPort(host, p)
		}
		return fmt.Sprintf("%s line to %s", scheme, host)
	}
	return fmt.Sprintf("%s line %d", scheme, n)
}

// plainHost is a dotted host name or an IP address, not the base64 blob a
// legacy ss:// link carries where the host would be (it holds the
// password; base64 has no dots).
func plainHost(h string) bool {
	if h == "" {
		return false
	}
	if net.ParseIP(h) != nil {
		return true
	}
	if !strings.Contains(h, ".") {
		return false
	}
	for _, r := range h {
		if !(r == '.' || r == '-' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return false
		}
	}
	for _, l := range strings.Split(h, ".") {
		if l == "" || len(l) > 63 {
			return false
		}
	}
	return true
}
