package profile

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Listener types: the protocols an extra local proxy port speaks.
const (
	ListenerMixed = "mixed" // HTTP and SOCKS5 on one port
	ListenerSOCKS = "socks"
	ListenerHTTP  = "http"
)

// ListenerTypes lists the types a Listener takes.
var ListenerTypes = []string{ListenerMixed, ListenerSOCKS, ListenerHTTP}

// IN-TYPE values: the listener types and enhanced mode's interface.
const InTypeTUN = "tun"

// ListenerTagPrefix starts the core's inbound tag of every listener, so a
// listener name never collides with Linker's own inbounds.
const ListenerTagPrefix = "listener:"

// ListenerTag is the core's inbound tag of the listener called name.
func ListenerTag(name string) string { return ListenerTagPrefix + name }

// MaxSubRuleDepth is how deep SUB-RULE rules may nest (a SUB-RULE in a
// sub-rule table pointing at another table, and so on).
const MaxSubRuleDepth = 8

// Listener is an extra local proxy port with its own routing: the rules of
// a sub-rule table (Rules), one policy for everything (Policy), or, with
// neither, the main rules. Listen is used as written: 0.0.0.0 or :: opens
// the port to other devices (allow_lan does not apply to listeners).
type Listener struct {
	Name   string         `yaml:"name" json:"name"`
	Type   string         `yaml:"type" json:"type"`
	Listen string         `yaml:"listen" json:"listen"`
	Users  []ListenerUser `yaml:"users,omitempty" json:"users,omitempty"`
	// Rules names a table of SubRules; its rules decide this listener's
	// connections first. Without a MATCH, connections no rule of the table
	// matches fall back to the main rules.
	Rules string `yaml:"rules,omitempty" json:"rules,omitempty"`
	// Policy sends every connection of this listener to one proxy, group,
	// DIRECT or REJECT.
	Policy string `yaml:"policy,omitempty" json:"policy,omitempty"`
	// Limit caps the listener's speed; nil: no limit.
	Limit *ListenerLimit `yaml:"limit,omitempty" json:"limit,omitempty"`
}

// ListenerLimit is a listener's speed limit in Mbit/s: Down toward its
// clients, Up from them, each shared by all its connections (TCP and UDP)
// together. 0 or left out: that direction has no limit. A cap, not a
// priority: it does not lend unused bandwidth to other ports, and neither
// the main port nor enhanced mode is capped.
type ListenerLimit struct {
	Down float64 `yaml:"down,omitempty" json:"down,omitempty"`
	Up   float64 `yaml:"up,omitempty" json:"up,omitempty"`
}

// Limit bounds, in Mbit/s.
const (
	MinListenerLimit = 0.1
	MaxListenerLimit = 100000
)

// Any says whether a direction has a limit.
func (l *ListenerLimit) Any() bool { return l != nil && (l.Down > 0 || l.Up > 0) }

// Bytes is the limit in bytes per second, 0 for no limit.
func (l *ListenerLimit) Bytes() (down, up int64) {
	if l == nil {
		return 0, 0
	}
	return int64(l.Down * 1e6 / 8), int64(l.Up * 1e6 / 8)
}

// ListenerUser is a username and password a listener asks for. The
// password is a secret: the API masks it unless asked.
type ListenerUser struct {
	Username string `yaml:"username" json:"username"`
	Password string `yaml:"password" json:"password"`
}

// MaxLANUser and MaxLANPassword bound lan_auth's username and password.
const (
	MaxLANUser     = 64
	MaxLANPassword = 128
)

// CheckLANAuth checks lan_auth's username and password (an empty password
// only when noPassword is allowed). HTTP Basic authentication splits at
// the first colon, so the username has none; neither has control
// characters, which a device's settings cannot type.
func CheckLANAuth(user, password string, noPassword bool) error {
	switch {
	case user == "":
		return errors.New("needs a username")
	case len(user) > MaxLANUser:
		return fmt.Errorf("username longer than %d bytes", MaxLANUser)
	case strings.Contains(user, ":"):
		return errors.New("the username cannot contain a colon (:)")
	case password == "" && !noPassword:
		return errors.New("needs a password")
	case len(password) > MaxLANPassword:
		return fmt.Errorf("password longer than %d bytes", MaxLANPassword)
	}
	for _, s := range []string{user, password} {
		if strings.IndexFunc(s, unicode.IsControl) >= 0 || !utf8.ValidString(s) {
			return errors.New("the username and password cannot contain control characters")
		}
	}
	return nil
}

var listenerName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// ListenerPort is the port of a listener's address.
func ListenerPort(addr string) (string, int, error) {
	host, ps, err := net.SplitHostPort(addr)
	if err != nil {
		return "", 0, fmt.Errorf("listen %q: want host:port, such as 127.0.0.1:7920", addr)
	}
	port, err := strconv.Atoi(ps)
	if err != nil || port <= 0 || port > 65535 {
		return "", 0, fmt.Errorf("listen %q: bad port", addr)
	}
	return host, port, nil
}

// Open reports whether the listener takes connections from other devices
// (it does not listen on a loopback address).
func (l Listener) Open() bool {
	host, _, err := ListenerPort(l.Listen)
	if err != nil {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return false
	}
	ip := net.ParseIP(host)
	return ip == nil || !ip.IsLoopback()
}

// ListenerWarnings are the listeners open to other devices without a
// password: anyone on the network can use them.
func (p *Profile) ListenerWarnings() []string {
	var out []string
	for _, l := range p.Listeners {
		if l.Open() && len(l.Users) == 0 {
			out = append(out, fmt.Sprintf("listener %s listens on %s without a password: any device that can reach it can use it (add users, or listen on 127.0.0.1)", l.Name, l.Listen))
		}
	}
	return out
}

// builtinPorts are the ports Linker's own local proxies use, by setting.
func (p *Profile) builtinPorts() map[int]string {
	out := map[int]string{}
	browser := p.BrowserListen
	if browser == "" {
		browser = DefaultBrowserListen
	}
	for _, x := range []struct{ setting, addr string }{
		{"listen", p.Listen}, {"socks_listen", p.SOCKSListen}, {"http_listen", p.HTTPListen}, {"browser_listen", browser},
	} {
		if x.addr == "" {
			continue
		}
		if _, port, err := ListenerPort(x.addr); err == nil {
			if _, ok := out[port]; !ok {
				out[port] = x.setting
			}
		}
	}
	if p.GatewayOn() {
		if _, port, err := ListenerPort(p.GatewayDNS()); err == nil {
			if _, ok := out[port]; !ok {
				out[port] = "gateway dns_listen"
			}
		}
	}
	return out
}

// checkListeners checks the listeners on their own and against Linker's
// ports; policies names the proxies and groups a listener may use.
func (p *Profile) checkListeners(policies map[string]string) []error {
	var errs []error
	taken := p.builtinPorts()
	names := map[string]bool{}
	for i, l := range p.Listeners {
		where := fmt.Sprintf("listeners[%d]", i)
		if l.Name != "" {
			where = fmt.Sprintf("listener %q", l.Name)
		}
		switch {
		case !listenerName.MatchString(l.Name):
			errs = append(errs, fmt.Errorf("%s: name must be 1-64 letters, digits, - or _, starting with a letter or digit", where))
		case names[l.Name]:
			errs = append(errs, fmt.Errorf("%s: name already used by another listener", where))
		}
		names[l.Name] = true
		switch l.Type {
		case ListenerMixed, ListenerSOCKS, ListenerHTTP:
		default:
			errs = append(errs, fmt.Errorf("%s: type %q, want mixed, socks or http", where, l.Type))
		}
		if _, port, err := ListenerPort(l.Listen); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", where, err))
		} else if other, ok := taken[port]; ok {
			errs = append(errs, fmt.Errorf("%s: port %d is already used by %s", where, port, other))
		} else {
			taken[port] = where
		}
		for j, u := range l.Users {
			if u.Username == "" || u.Password == "" {
				errs = append(errs, fmt.Errorf("%s: users[%d] needs a username and a password", where, j))
			}
		}
		if l.Limit != nil {
			for _, d := range []struct {
				name string
				v    float64
			}{{"down", l.Limit.Down}, {"up", l.Limit.Up}} {
				if d.v != 0 && (d.v < MinListenerLimit || d.v > MaxListenerLimit || math.IsNaN(d.v)) {
					errs = append(errs, fmt.Errorf("%s: limit %s %g Mbit/s, want %g to %g (or none)", where, d.name, d.v, float64(MinListenerLimit), float64(MaxListenerLimit)))
				}
			}
		}
		switch {
		case l.Rules != "" && l.Policy != "":
			errs = append(errs, fmt.Errorf("%s: set rules or policy, not both", where))
		case l.Rules != "":
			if _, ok := p.SubRules[l.Rules]; !ok {
				errs = append(errs, fmt.Errorf("%s: unknown sub-rule table %q", where, l.Rules))
			}
		}
		// A policy that does not exist now is a line a subscription
		// dropped: Resolve falls back and warns (Resolved.Gone).
	}
	return errs
}

// Listener returns the listener called name.
func (p *Profile) Listener(name string) (Listener, bool) {
	for _, l := range p.Listeners {
		if l.Name == name {
			return l, true
		}
	}
	return Listener{}, false
}

// subRuleCycle finds a loop or a too deep chain of SUB-RULE rules between
// tables (edges: table -> tables its SUB-RULE rules enter). main is the
// main rules' edges.
func subRuleCycle(main []string, edges map[string][]string) error {
	var visit func(name string, path []string) error
	visit = func(name string, path []string) error {
		for i, n := range path {
			if n == name {
				return fmt.Errorf("sub_rules: SUB-RULE loop %s", strings.Join(append(path[i:], name), " -> "))
			}
		}
		path = append(path, name)
		if len(path) > MaxSubRuleDepth {
			return fmt.Errorf("sub_rules: SUB-RULE nests more than %d tables deep (%s)", MaxSubRuleDepth, strings.Join(path, " -> "))
		}
		for _, next := range edges[name] {
			if err := visit(next, path); err != nil {
				return err
			}
		}
		return nil
	}
	seen := map[string]bool{}
	for _, n := range main {
		if seen[n] {
			continue
		}
		seen[n] = true
		if err := visit(n, nil); err != nil {
			return err
		}
	}
	for _, n := range slices.Sorted(maps.Keys(edges)) {
		if err := visit(n, nil); err != nil {
			return err
		}
	}
	return nil
}
