package node

import (
	"encoding/base64"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Amnezia are a WireGuard line's AmneziaWG settings (versions 1.0, 2.0 and
// 3.x, as amneziawg-go v3 takes them). They change how WireGuard's packets
// look on the wire, so they must match the server's. A line without them
// is plain WireGuard.
type Amnezia struct {
	// Junk packets sent before each handshake: Jc of them, Jmin to Jmax
	// bytes each.
	Jc   int `yaml:"jc,omitempty" json:"jc,omitempty"`
	Jmin int `yaml:"jmin,omitempty" json:"jmin,omitempty"`
	Jmax int `yaml:"jmax,omitempty" json:"jmax,omitempty"`
	// Padding of the handshake init (S1), response (S2), cookie (S3, 2.0)
	// and transport (S4, 2.0) messages.
	S1 int `yaml:"s1,omitempty" json:"s1,omitempty"`
	S2 int `yaml:"s2,omitempty" json:"s2,omitempty"`
	S3 int `yaml:"s3,omitempty" json:"s3,omitempty"`
	S4 int `yaml:"s4,omitempty" json:"s4,omitempty"`
	// Message types of the four messages: a number, or a range "a-b" (2.0).
	H1 string `yaml:"h1,omitempty" json:"h1,omitempty"`
	H2 string `yaml:"h2,omitempty" json:"h2,omitempty"`
	H3 string `yaml:"h3,omitempty" json:"h3,omitempty"`
	H4 string `yaml:"h4,omitempty" json:"h4,omitempty"`
	// Signature packets sent before each handshake, in order: tags
	// <b 0x..>, <r n>, <rd n>, <rc n>, <t>.
	I1 string `yaml:"i1,omitempty" json:"i1,omitempty"`
	I2 string `yaml:"i2,omitempty" json:"i2,omitempty"`
	I3 string `yaml:"i3,omitempty" json:"i3,omitempty"`
	I4 string `yaml:"i4,omitempty" json:"i4,omitempty"`
	I5 string `yaml:"i5,omitempty" json:"i5,omitempty"`
	// 3.x: header protection (a key shared with the server, a secret;
	// needs S1-S4 of 12 or more), content padding, timers (seconds, a
	// number or a range), random trailers (3.1) and no cookie replies (3.1).
	HeaderProtectionKey    string `yaml:"header_protection_key,omitempty" json:"header_protection_key,omitempty"`
	ContentPaddingAddition string `yaml:"content_padding_addition,omitempty" json:"content_padding_addition,omitempty"`
	RekeyAfterTime         string `yaml:"rekey_after_time,omitempty" json:"rekey_after_time,omitempty"`
	RekeyTimeout           string `yaml:"rekey_timeout,omitempty" json:"rekey_timeout,omitempty"`
	RejectAfterTime        string `yaml:"reject_after_time,omitempty" json:"reject_after_time,omitempty"`
	KeepaliveTimeout       string `yaml:"keepalive_timeout,omitempty" json:"keepalive_timeout,omitempty"`
	MaxHandshakeAttempts   string `yaml:"max_handshake_attempts,omitempty" json:"max_handshake_attempts,omitempty"`
	RandomTrailers         bool   `yaml:"random_trailers,omitempty" json:"random_trailers,omitempty"`
	DisableCookies         bool   `yaml:"disable_cookies,omitempty" json:"disable_cookies,omitempty"`
}

// amneziaOnly15 are AmneziaWG 1.5's keys that 2.0 removed: amneziawg-go v3
// (and so Linker) has nothing to do with them.
var amneziaOnly15 = map[string]bool{"j1": true, "j2": true, "j3": true, "itime": true}

// amneziaConfKeys maps the keys of a .conf [Interface] (lower-cased) and of
// Clash's amnezia-wg-option to a setting.
var amneziaConfKeys = map[string]bool{
	"jc": true, "jmin": true, "jmax": true, "s1": true, "s2": true, "s3": true, "s4": true,
	"h1": true, "h2": true, "h3": true, "h4": true,
	"i1": true, "i2": true, "i3": true, "i4": true, "i5": true,
	"headerprotectionkey": true, "contentpaddingaddition": true,
	"rekeyaftertime": true, "rekeytimeout": true, "rejectaftertime": true,
	"keepalivetimeout": true, "maxhandshakeattempts": true,
	"randomtrailers": true, "disablecookies": true,
}

// isAmneziaKey says whether k (any case, with or without - or _) is an
// AmneziaWG setting, 1.5's too.
func isAmneziaKey(k string) bool {
	k = normAmneziaKey(k)
	return amneziaConfKeys[k] || amneziaOnly15[k]
}

func normAmneziaKey(k string) string {
	return strings.NewReplacer("-", "", "_", "").Replace(strings.ToLower(strings.TrimSpace(k)))
}

// set takes one setting by its .conf or Clash name. A 1.5-only key is
// refused only when it is used (not empty or 0).
func (a *Amnezia) set(k, v string) error {
	k, v = normAmneziaKey(k), strings.TrimSpace(v)
	if amneziaOnly15[k] {
		if v == "" || v == "0" {
			return nil
		}
		return unsupported(SkipAmneziaWG15, "uses AmneziaWG 1.5's %s, which later versions dropped and Linker doesn't support; ask for an AmneziaWG 2.0 or newer configuration", strings.ToUpper(k[:1])+k[1:])
	}
	num := func(dst *int) error {
		if v == "" {
			return nil
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return fmt.Errorf("AmneziaWG %s: %q is not a number", k, v)
		}
		*dst = n
		return nil
	}
	flag := func(dst *bool) error {
		if v == "" {
			return nil
		}
		b, err := strconv.ParseBool(v)
		if err != nil {
			return fmt.Errorf("AmneziaWG %s: %q is not true or false", k, v)
		}
		*dst = b
		return nil
	}
	switch k {
	case "jc":
		return num(&a.Jc)
	case "jmin":
		return num(&a.Jmin)
	case "jmax":
		return num(&a.Jmax)
	case "s1":
		return num(&a.S1)
	case "s2":
		return num(&a.S2)
	case "s3":
		return num(&a.S3)
	case "s4":
		return num(&a.S4)
	case "h1":
		a.H1 = v
	case "h2":
		a.H2 = v
	case "h3":
		a.H3 = v
	case "h4":
		a.H4 = v
	case "i1":
		a.I1 = v
	case "i2":
		a.I2 = v
	case "i3":
		a.I3 = v
	case "i4":
		a.I4 = v
	case "i5":
		a.I5 = v
	case "headerprotectionkey":
		a.HeaderProtectionKey = v
	case "contentpaddingaddition":
		a.ContentPaddingAddition = v
	case "rekeyaftertime":
		a.RekeyAfterTime = v
	case "rekeytimeout":
		a.RekeyTimeout = v
	case "rejectaftertime":
		a.RejectAfterTime = v
	case "keepalivetimeout":
		a.KeepaliveTimeout = v
	case "maxhandshakeattempts":
		a.MaxHandshakeAttempts = v
	case "randomtrailers":
		return flag(&a.RandomTrailers)
	case "disablecookies":
		return flag(&a.DisableCookies)
	default:
		return fmt.Errorf("AmneziaWG: unknown setting %q", k)
	}
	return nil
}

// Plain says whether the settings leave WireGuard's packets as they are:
// no junk, padding or signature packets, H1-H4 empty or WireGuard's own 1-4,
// and nothing of 3.x. Such a line is plain WireGuard.
func (a *Amnezia) Plain() bool {
	if a == nil {
		return true
	}
	if a.Jc != 0 || a.S1 != 0 || a.S2 != 0 || a.S3 != 0 || a.S4 != 0 {
		return false
	}
	for i, h := range []string{a.H1, a.H2, a.H3, a.H4} {
		if h != "" && h != strconv.Itoa(i+1) {
			return false
		}
	}
	return a.I1 == "" && a.I2 == "" && a.I3 == "" && a.I4 == "" && a.I5 == "" &&
		a.HeaderProtectionKey == "" && a.ContentPaddingAddition == "" &&
		a.RekeyAfterTime == "" && a.RekeyTimeout == "" && a.RejectAfterTime == "" &&
		a.KeepaliveTimeout == "" && a.MaxHandshakeAttempts == "" && !a.RandomTrailers && !a.DisableCookies
}

var (
	amneziaRange = regexp.MustCompile(`^[0-9]{1,10}(-[0-9]{1,10})?$`)
	amneziaTag   = regexp.MustCompile(`^<(b 0x(?:[0-9a-fA-F]{2})+|r [0-9]{1,5}|rd [0-9]{1,5}|rc [0-9]{1,5}|t)>`)
)

func checkRange(name, v string, max uint64) error {
	if v == "" {
		return nil
	}
	if !amneziaRange.MatchString(v) {
		return fmt.Errorf("amnezia %s: %q is not a number or a range a-b", name, v)
	}
	lo, hi, _ := strings.Cut(v, "-")
	a, _ := strconv.ParseUint(lo, 10, 64)
	b := a
	if hi != "" {
		b, _ = strconv.ParseUint(hi, 10, 64)
	}
	if a > b || b > max {
		return fmt.Errorf("amnezia %s: %q is out of range", name, v)
	}
	return nil
}

func checkSignature(name, v string) error {
	for rest := v; rest != ""; {
		m := amneziaTag.FindString(rest)
		if m == "" {
			return fmt.Errorf("amnezia %s: not a signature packet (tags <b 0x..>, <r n>, <rd n>, <rc n>, <t>)", name)
		}
		rest = rest[len(m):]
	}
	return nil
}

// validate checks the settings as amneziawg-go would, before the core does.
func (a *Amnezia) validate() error {
	if a == nil {
		return nil
	}
	if a.Jc < 0 || a.Jc > 128 {
		return fmt.Errorf("amnezia jc: %d, want 0 to 128", a.Jc)
	}
	if a.Jmin < 0 || a.Jmax < 0 || a.Jmax > 65535 || a.Jmin > a.Jmax && a.Jc > 0 {
		return fmt.Errorf("amnezia jmin/jmax: %d-%d, want jmin <= jmax <= 65535", a.Jmin, a.Jmax)
	}
	for i, s := range []int{a.S1, a.S2, a.S3, a.S4} {
		if s < 0 || s > 65535 {
			return fmt.Errorf("amnezia s%d: %d, want 0 to 65535", i+1, s)
		}
		if a.HeaderProtectionKey != "" && s < 12 {
			return fmt.Errorf("amnezia s%d: header protection needs S1-S4 of 12 or more", i+1)
		}
	}
	for i, h := range []string{a.H1, a.H2, a.H3, a.H4} {
		if err := checkRange(fmt.Sprintf("h%d", i+1), h, 1<<32-1); err != nil {
			return err
		}
	}
	for i, s := range []string{a.I1, a.I2, a.I3, a.I4, a.I5} {
		if err := checkSignature(fmt.Sprintf("i%d", i+1), s); err != nil {
			return err
		}
	}
	for _, kv := range [][2]string{
		{"content_padding_addition", a.ContentPaddingAddition}, {"rekey_after_time", a.RekeyAfterTime},
		{"rekey_timeout", a.RekeyTimeout}, {"reject_after_time", a.RejectAfterTime},
		{"keepalive_timeout", a.KeepaliveTimeout}, {"max_handshake_attempts", a.MaxHandshakeAttempts},
	} {
		if err := checkRange(kv[0], kv[1], 1<<32-1); err != nil {
			return err
		}
	}
	if k := a.HeaderProtectionKey; k != "" && k != "***" && !isPlaceholder(k) {
		if b, err := base64.StdEncoding.DecodeString(k); err != nil || len(b) != 32 {
			return fmt.Errorf("amnezia header_protection_key: not a 32-byte base64 key")
		}
	}
	return nil
}

// isPlaceholder is an export placeholder (YOUR_...), kept until filled.
func isPlaceholder(s string) bool { return strings.HasPrefix(s, "YOUR_") }
