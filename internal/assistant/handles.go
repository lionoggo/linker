package assistant

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Handles keep secrets a person pastes into the chat on this computer:
// share links, addresses with a token, keys. The model sees ⟨secret:N⟩;
// when it passes one back in a tool call, Linker puts the value in.

var (
	// Share links of every scheme Linker reads, and other non-web links.
	shareLink = regexp.MustCompile(`\b(?:ss|ssr|vmess|vless|trojan|hysteria2?|hy2|tuic|anytls|wireguard|wg|socks5?|naive\+https?|ssh|http2|mieru|juicity|shadowtls)://[^\s"'<>]+`)
	// Web addresses; kept only when they look like they carry no token.
	webURL = regexp.MustCompile(`\bhttps?://[^\s"'<>]+`)
	// UUIDs (VMess, VLESS and TUIC use them as passwords).
	uuidRe = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`)
	// Long random-looking strings: keys, tokens, passwords.
	tokenRe = regexp.MustCompile(`[A-Za-z0-9+/_=.-]{24,}`)
	// A path segment that looks like a token.
	tokenSegment = regexp.MustCompile(`[A-Za-z0-9_-]{16,}`)
	handleRe     = regexp.MustCompile(`⟨secret:(\d+)⟩`)
	// "password: x", "uuid = x", "token": "x" (YAML, JSON, INI, prose):
	// the value is a secret whatever it looks like, even short.
	keyedSecret = regexp.MustCompile(`(?i)(\b(?:password|passwd|pass|uuid|token|secret|api[_-]?key|apikey|private[_-]?key|psk|pre[_-]?shared[_-]?key|auth|authorization)"?\s*[:=]\s*"?)([^\s",}\]'<>]{3,})`)
)

func handleText(n int) string { return "⟨secret:" + strconv.Itoa(n) + "⟩" }

// Handles maps handle numbers to the values they stand for.
type Handles map[int]string

// add returns the handle for v, making one when v has none yet.
func (h Handles) add(v string) string {
	for n, x := range h {
		if x == v {
			return handleText(n)
		}
	}
	n := len(h) + 1
	h[n] = v
	return handleText(n)
}

// webTokenish says a web address may carry a token: a query, a user
// part, or a path segment that looks random.
func webTokenish(u string) bool {
	rest := u[strings.Index(u, "://")+3:]
	if strings.ContainsAny(rest, "?@#") {
		return true
	}
	for _, seg := range strings.Split(rest, "/")[1:] {
		if tokenSegment.MatchString(seg) && looksRandom(seg) {
			return true
		}
	}
	return false
}

// looksRandom: letters and digits mixed, as keys and tokens are; not a
// long ordinary word or a domain name.
func looksRandom(s string) bool {
	var lower, upper, digit bool
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z':
			lower = true
		case r >= 'A' && r <= 'Z':
			upper = true
		case r >= '0' && r <= '9':
			digit = true
		}
	}
	n := 0
	for _, b := range []bool{lower, upper, digit} {
		if b {
			n++
		}
	}
	return n >= 2 && digit || n == 3
}

// Mask replaces the secrets in text with handles, adding them to h. It
// returns the text to send and how many handles it used.
func (h Handles) Mask(text string) (string, int) {
	count := 0
	repl := func(v string) string {
		count++
		return h.add(v)
	}
	text = shareLink.ReplaceAllStringFunc(text, repl)
	// Web addresses without a token stay, untouched by the checks below.
	var kept []string
	text = webURL.ReplaceAllStringFunc(text, func(u string) string {
		if webTokenish(u) {
			return repl(u)
		}
		kept = append(kept, u)
		return "\x00" + strconv.Itoa(len(kept)-1) + "\x00"
	})
	text = keyedSecret.ReplaceAllStringFunc(text, func(m string) string {
		sub := keyedSecret.FindStringSubmatch(m)
		if strings.HasPrefix(sub[2], "⟨") || !keyedValue(sub[2]) {
			return m
		}
		return sub[1] + repl(sub[2])
	})
	text = uuidRe.ReplaceAllStringFunc(text, repl)
	text = tokenRe.ReplaceAllStringFunc(text, func(s string) string {
		if !looksRandom(s) || strings.Count(s, ".") >= 2 {
			return s // a domain name like a.b.example.com
		}
		return repl(s)
	})
	for i, u := range kept {
		text = strings.Replace(text, "\x00"+strconv.Itoa(i)+"\x00", u, 1)
	}
	return text, count
}

// Fill puts the values back for the handles in a proposal's arguments,
// when the person applies it. A handle counts only as a whole argument
// value: one inside a longer string (an address with a handle in its
// query) would send the secret somewhere else, and is refused. An unknown
// handle is refused too: the model made it up.
func (h Handles) Fill(args map[string]any) error {
	var bad error
	var walk func(v any) any
	walk = func(v any) any {
		switch x := v.(type) {
		case string:
			if m := handleRe.FindStringSubmatch(x); m != nil && m[0] == x {
				n, _ := strconv.Atoi(m[1])
				if val, ok := h[n]; ok {
					return val
				}
				bad = fmt.Errorf("%s is not a link or key the person gave in this conversation", x)
				return x
			}
			if handleRe.MatchString(x) {
				bad = errors.New("a link or key kept on this computer can only be passed alone, as a whole argument")
			}
			return x
		case []any:
			for i := range x {
				x[i] = walk(x[i])
			}
			return x
		case map[string]any:
			for k := range x {
				x[k] = walk(x[k])
			}
			return x
		}
		return v
	}
	walk(args)
	return bad
}

// HasHandle says the arguments mention a handle anywhere.
func HasHandle(args map[string]any) bool {
	b, _ := json.Marshal(args)
	return handleRe.Match(b) || strings.Contains(string(b), `\u27e8secret:`)
}

// replacer turns the handles' values back into handles, for text that
// goes to the model (a tool result that echoes a value it was given).
func (h Handles) replacer() *strings.Replacer {
	type pair struct{ v, h string }
	var ps []pair
	for n, v := range h {
		if len(v) >= MinRemembered {
			ps = append(ps, pair{v, handleText(n)})
		}
		// The secrets inside a link (its UUID, user part, a token) stand
		// for the same handle: a result may echo one alone.
		for _, part := range secretParts(v) {
			ps = append(ps, pair{part, handleText(n)})
		}
	}
	if len(ps) == 0 {
		return nil
	}
	sort.Slice(ps, func(i, j int) bool { return len(ps[i].v) > len(ps[j].v) })
	var old []string
	for _, p := range ps {
		old = append(old, p.v, p.h)
	}
	return strings.NewReplacer(old...)
}

// seal encrypts the handles with key (32 bytes, hex) for the
// conversation's .secrets file.
func (h Handles) seal(keyHex string) ([]byte, error) {
	gcm, err := handleCipher(keyHex)
	if err != nil {
		return nil, err
	}
	plain, err := json.Marshal(h)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return gcm.Seal(nonce, nonce, plain, nil), nil
}

func openHandles(keyHex string, b []byte) (Handles, error) {
	gcm, err := handleCipher(keyHex)
	if err != nil {
		return nil, err
	}
	if len(b) < gcm.NonceSize() {
		return nil, errors.New("damaged")
	}
	plain, err := gcm.Open(nil, b[:gcm.NonceSize()], b[gcm.NonceSize():], nil)
	if err != nil {
		return nil, err
	}
	h := Handles{}
	return h, json.Unmarshal(plain, &h)
}

func handleCipher(keyHex string) (cipher.AEAD, error) {
	key, err := hex.DecodeString(keyHex)
	if err != nil || len(key) != 32 {
		return nil, errors.New("bad key")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func newKey() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

var partToken = regexp.MustCompile(`[A-Za-z0-9+/_=-]{8,}`)

// plainWords are values after "auth:", "token:" and the like that are
// settings, not secrets ("auth: true").
var plainWords = []string{"true", "false", "yes", "no", "on", "off", "none", "null", "nil", "empty", "required", "optional", "enabled", "disabled", "default", "auto", "basic", "bearer"}

// keyedValue says a value after a secret's name is worth keeping local:
// at least 4 characters, not a plain word, and a number only when it has
// 6 digits or more (a PIN-like password, not a port or a count).
func keyedValue(v string) bool {
	if len(v) < 4 || slices.Contains(plainWords, strings.ToLower(v)) {
		return false
	}
	if _, err := strconv.ParseFloat(v, 64); err == nil {
		return len(v) >= 6
	}
	return true
}

// MinRemembered is the shortest value given to the log masking: a short
// one would mask ordinary words everywhere.
const MinRemembered = 6

// secretParts are the secrets inside a pasted value: UUIDs, the user part
// of a link, and random-looking tokens (at least 8 characters).
func secretParts(v string) []string {
	var out []string
	out = append(out, uuidRe.FindAllString(v, -1)...)
	if i := strings.Index(v, "://"); i >= 0 {
		rest := v[i+3:]
		if at := strings.Index(rest, "@"); at > 0 {
			user := rest[:at]
			out = append(out, user)
			if u, p, ok := strings.Cut(user, ":"); ok {
				out = append(out, u, p)
			}
		}
	}
	for _, m := range partToken.FindAllString(v, -1) {
		if looksRandom(m) {
			out = append(out, m)
		}
	}
	return slices.DeleteFunc(out, func(s string) bool { return len(s) < 6 })
}
