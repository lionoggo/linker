// Package quickaction turns linker:// links into a short list of allowed
// actions. Other programs and web pages can open such links, so parsing is
// strict: an unknown action, a missing, extra or repeated parameter, or a
// value out of range is an error, and the app then only opens its window.
// Actions that change something wait for the person to confirm them
// (Broker) unless they trusted that kind of action before.
package quickaction

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/net/idna"

	"github.com/chenhg5/linker/internal/api"
)

// Kinds of action. Trust is remembered per kind: trusting "select" trusts
// choosing any line, not one group and member.
const (
	KindMode   = "mode"   // linker://mode/rule|global|direct
	KindSelect = "select" // linker://select?group=…&member=…
	KindOpen   = "open"   // linker://open?page=…  (changes nothing)
	KindRoute  = "route"  // linker://route?site=…&via=…&for=1h|4h|tonight
	// KindInstall adds a subscription: linker://install-config?url=…&name=…
	// (the "one-click import" providers' sites offer, as clash:// links).
	// It always asks: it is never trusted.
	KindInstall = "install-config"
)

// TrustableKinds are the kinds a person can choose to stop being asked
// about, each on its own (open never asks).
var TrustableKinds = []string{KindMode, KindSelect, KindRoute}

// Durations linker://route accepts: an hour, four hours, or until 23:59
// tonight (local time).
var RouteDurations = []string{"1h", "4h", "tonight"}

// Now is the clock route links measure from (tests set it).
var Now = time.Now

// Pages are the app pages linker://open may show.
var Pages = []string{"home", "locations", "apps", "devices", "sites", "agents", "settings", "policies", "requests", "stats", "rules", "subscriptions", "overview", "diagnostics", "backups", "profile", "audit"}

// MaxLen bounds a whole link; MaxValue one parameter; MaxSubURL a
// subscription address; MaxSubName its name.
const (
	MaxLen     = 4096
	MaxValue   = 200
	MaxSubURL  = 2048
	MaxSubName = 64
)

// Action is one parsed link.
type Action struct {
	Kind   string `json:"kind"`
	Mode   string `json:"mode,omitempty"`
	Group  string `json:"group,omitempty"`
	Member string `json:"member,omitempty"`
	Page   string `json:"page,omitempty"`
	Site   string `json:"site,omitempty"`
	Via    string `json:"via,omitempty"`
	// For is the route link's duration as written (1h, 4h, tonight);
	// Until is when the temporary route ends, fixed when the link arrives,
	// so it ends when the confirmation said.
	For   string    `json:"for,omitempty"`
	Until time.Time `json:"until,omitempty"`
	// An install-config link: the subscription's name and where it is
	// (scheme://host/…). SubURL is the whole address, which carries the
	// provider's token: it never leaves the app (not in JSON, not in
	// logs). Insecure: the address is http. Existing: a subscription with
	// this address already exists (by that name): it is updated instead.
	SubName  string `json:"sub_name,omitempty"`
	SubHost  string `json:"sub_host,omitempty"`
	SubURL   string `json:"-"`
	Insecure bool   `json:"insecure,omitempty"`
	Existing string `json:"existing,omitempty"`
}

// NeedsConfirm says whether the action changes something.
func (a Action) NeedsConfirm() bool { return a.Kind != KindOpen }

// routeVia: where a route link may send a site: the Home choice, the
// fastest line, direct, a country (two letters) or one line. Not off or
// reject: a link cannot remove rules or block sites.
var routeVia = regexp.MustCompile(`^(proxy|auto|direct|[A-Z]{2}|node:[^\x00-\x1f]{1,180})$`)

var siteRe = regexp.MustCompile(`^(?i)[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$`)

// Parse reads a link for scheme ("linker", or "linker-preview" for the
// preview app). It accepts only the actions above, with exactly their
// parameters.
func Parse(raw, scheme string) (Action, error) {
	if len(raw) > MaxLen {
		return Action{}, fmt.Errorf("link longer than %d characters", MaxLen)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return Action{}, errors.New("not a link")
	}
	if !strings.EqualFold(u.Scheme, scheme) {
		return Action{}, fmt.Errorf("not a %s:// link", scheme)
	}
	path := strings.Trim(u.Path, "/")
	if strings.EqualFold(u.Host, KindInstall) && u.Opaque == "" && u.User == nil && u.Port() == "" {
		if path != "" {
			return Action{}, errors.New("install-config takes no path")
		}
		// An unencoded address's #name ends up as the link's fragment.
		return parseInstall(u.RawQuery, u.Fragment)
	}
	if u.Opaque != "" || u.User != nil || u.Fragment != "" || u.Port() != "" {
		return Action{}, errors.New("unexpected parts in the link")
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return Action{}, errors.New("malformed parameters")
	}
	switch kind := strings.ToLower(u.Host); kind {
	case KindMode:
		if len(q) != 0 {
			return Action{}, errors.New("mode takes no parameters")
		}
		if !slices.Contains([]string{"rule", "global", "direct"}, path) {
			return Action{}, errors.New("mode must be rule, global or direct")
		}
		return Action{Kind: KindMode, Mode: path}, nil
	case KindSelect:
		if path != "" {
			return Action{}, errors.New("select takes no path")
		}
		v, err := values(q, []string{"group", "member"}, nil)
		if err != nil {
			return Action{}, err
		}
		return Action{Kind: KindSelect, Group: v["group"], Member: v["member"]}, nil
	case KindOpen:
		if path != "" {
			return Action{}, errors.New("open takes no path")
		}
		v, err := values(q, nil, []string{"page"})
		if err != nil {
			return Action{}, err
		}
		page := v["page"]
		if page == "" {
			page = "home"
		}
		if !slices.Contains(Pages, page) {
			return Action{}, errors.New("unknown page")
		}
		return Action{Kind: KindOpen, Page: page}, nil
	case KindRoute:
		if path != "" {
			return Action{}, errors.New("route takes no path")
		}
		v, err := values(q, []string{"site", "via", "for"}, nil)
		if err != nil {
			return Action{}, err
		}
		site := strings.ToLower(v["site"])
		if len(site) > 253 || !siteRe.MatchString(site) {
			return Action{}, errors.New("site must be a domain such as example.com")
		}
		if !routeVia.MatchString(v["via"]) {
			return Action{}, errors.New("via must be proxy, auto, direct, a country code or node:<line>")
		}
		now := Now()
		var until time.Time
		switch v["for"] {
		case "1h":
			until = now.Add(time.Hour)
		case "4h":
			until = now.Add(4 * time.Hour)
		case "tonight":
			y, m, d := now.Date()
			until = time.Date(y, m, d, 23, 59, 0, 0, now.Location())
			if until.Sub(now) < time.Minute {
				return Action{}, errors.New("tonight has already ended")
			}
		default:
			return Action{}, errors.New("for must be " + strings.Join(RouteDurations, ", "))
		}
		return Action{Kind: KindRoute, Site: site, Via: v["via"], For: v["for"], Until: until.Truncate(time.Second)}, nil
	default:
		return Action{}, errors.New("unknown action")
	}
}

// parseInstall reads install-config's parameters as Clash Verge Rev does:
// url (required) and name. Providers often leave the subscription address
// unencoded, so parameters other than url and name belong to it and are put
// back in order (…?url=https://x/sub?token=1&flag=clash). Without a name
// parameter, the name is the address's #fragment or its own name=
// parameter, else its host. Errors never quote the address.
func parseInstall(rawQuery, fragment string) (Action, error) {
	var sub, name string
	var haveURL, haveName bool
	var extra []string
	for _, part := range strings.Split(rawQuery, "&") {
		if part == "" {
			continue
		}
		k, v, _ := strings.Cut(part, "=")
		key, err := url.QueryUnescape(k)
		if err != nil {
			return Action{}, errors.New("malformed parameters")
		}
		val, err := url.QueryUnescape(v)
		if err != nil {
			return Action{}, errors.New("malformed parameters")
		}
		switch key {
		case "url":
			if haveURL {
				return Action{}, errors.New(`parameter "url" given more than once`)
			}
			sub, haveURL = val, true
		case "name":
			if haveName {
				return Action{}, errors.New(`parameter "name" given more than once`)
			}
			name, haveName = val, true
		default:
			if !haveURL {
				return Action{}, fmt.Errorf("unknown parameter %q", key)
			}
			extra = append(extra, part) // part of the unencoded address
		}
	}
	if len(extra) > 0 {
		sep := "?"
		if strings.Contains(sub, "?") {
			sep = "&"
		}
		sub += sep + strings.Join(extra, "&")
	}
	if strings.IndexFunc(sub, notPrintable) >= 0 {
		return Action{}, errors.New("subscription address has control or invisible characters")
	}
	sub = strings.TrimSpace(sub)
	if sub == "" {
		return Action{}, errors.New(`parameter "url" is required`)
	}
	if len(sub) > MaxSubURL {
		return Action{}, fmt.Errorf("subscription address longer than %d characters", MaxSubURL)
	}
	if strings.Contains(sub, " ") {
		return Action{}, errors.New("subscription address has spaces")
	}
	u, err := url.Parse(sub)
	if err != nil || u.Host == "" || u.Opaque != "" {
		return Action{}, errors.New("subscription address is not a web address")
	}
	switch strings.ToLower(u.Scheme) {
	case "https", "http":
	default:
		return Action{}, errors.New("subscription address must be http or https")
	}
	if u.User != nil {
		return Action{}, errors.New("subscription address must not carry a user name or password")
	}
	if !haveName {
		if f := u.Fragment; f != "" {
			name = f
		} else if fragment != "" {
			name = fragment
		} else if n := u.Query().Get("name"); n != "" {
			name = n
		}
	}
	name = strings.TrimSpace(name)
	if name == "" {
		name = strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	}
	if utf8.RuneCountInString(name) > MaxSubName {
		return Action{}, fmt.Errorf("subscription name longer than %d characters", MaxSubName)
	}
	if strings.IndexFunc(name, notPrintable) >= 0 {
		return Action{}, errors.New("subscription name has control or invisible characters")
	}
	// The dialog shows the host as punycode: a look-alike such as аpple.com
	// (Cyrillic а) shows as xn--pple-43d.com, not as apple.com.
	host, err := idna.ToASCII(strings.ToLower(u.Hostname()))
	if err != nil || host == "" {
		return Action{}, errors.New("subscription address has an invalid host name")
	}
	if p := u.Port(); p != "" {
		host = net.JoinHostPort(host, p)
	}
	return Action{Kind: KindInstall, SubName: name, SubHost: strings.ToLower(u.Scheme) + "://" + host + "/…", SubURL: sub,
		Insecure: strings.EqualFold(u.Scheme, "http")}, nil
}

// notPrintable: control and format characters (U+202E, which reverses
// the text after it, U+200B, ...), and any other character not printable.
func notPrintable(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || !unicode.IsPrint(r)
}

// FromClash reads a clash:// link (providers' one-click import buttons) as
// the same link for scheme: clash://install-config?url=… becomes
// linker://install-config?url=…. ok says raw was a clash:// link; from those
// only install-config is taken (DecideClash).
func FromClash(raw, scheme string) (string, bool) {
	if len(raw) < len("clash:") || !strings.EqualFold(raw[:len("clash:")], "clash:") {
		return raw, false
	}
	return scheme + raw[len("clash"):], true
}

// DecideClash is Decide for a clash:// link: only a subscription import is
// taken; anything else only brings the window up.
func DecideClash(raw, scheme string) (Action, Outcome, error) {
	link, ok := FromClash(raw, scheme)
	if !ok {
		return Action{}, ShowWindow, errors.New("not a clash:// link")
	}
	a, outcome, err := Decide(link, scheme, nil)
	if err == nil && a.Kind != KindInstall {
		return Action{}, ShowWindow, errors.New("clash:// links may only add a subscription")
	}
	return a, outcome, err
}

// values checks that q has every required key and no others besides the
// optional ones, each once, and returns them.
func values(q url.Values, required, optional []string) (map[string]string, error) {
	out := map[string]string{}
	for k, vs := range q {
		if !slices.Contains(required, k) && !slices.Contains(optional, k) {
			return nil, fmt.Errorf("unknown parameter %q", k)
		}
		if len(vs) != 1 {
			return nil, fmt.Errorf("parameter %q given more than once", k)
		}
		v := vs[0]
		if len(v) > MaxValue {
			return nil, fmt.Errorf("parameter %q is too long", k)
		}
		if strings.IndexFunc(v, unicode.IsControl) >= 0 {
			return nil, fmt.Errorf("parameter %q has control characters", k)
		}
		out[k] = v
	}
	for _, k := range required {
		if strings.TrimSpace(out[k]) == "" {
			return nil, fmt.Errorf("parameter %q is required", k)
		}
	}
	return out, nil
}

// Runner is what actions call: the daemon's Service.
type Runner interface {
	SetMode(api.ModeRequest) (api.Change, error)
	Select(api.SelectRequest) (api.Change, error)
	RouteSite(api.SiteRouteRequest) (api.Change, error)
	InstallSubscription(api.SubscriptionInstall) (api.Change, error)
}

// Run carries out a confirmed action. Open is the caller's (it shows a
// page).
func Run(r Runner, a Action) (api.Change, error) {
	switch a.Kind {
	case KindMode:
		return r.SetMode(api.ModeRequest{Mode: a.Mode})
	case KindSelect:
		return r.Select(api.SelectRequest{Group: a.Group, Member: a.Member})
	case KindRoute:
		// A temporary route (LNK-49): laid over the profile, ending by
		// itself at Until.
		return r.RouteSite(api.SiteRouteRequest{Domain: a.Site, Via: a.Via, Temporary: api.Temporary{Until: a.Until.Format(time.RFC3339)}})
	case KindInstall:
		return r.InstallSubscription(api.SubscriptionInstall{Name: a.SubName, URL: a.SubURL})
	}
	return api.Change{}, fmt.Errorf("nothing to run for %q", a.Kind)
}

// Outcome is what the app does with a link.
type Outcome int

const (
	// ShowWindow: the link did not parse; the app only brings its window
	// up.
	ShowWindow Outcome = iota
	// ShowPage: open the window on Action.Page.
	ShowPage
	// RunNow: a kind of action the person trusts; run it without asking.
	RunNow
	// AskFirst: show the window and wait for the person to allow it.
	AskFirst
)

// Decide parses raw and says what to do with it. trusted reports whether
// the person chose not to be asked about a kind of action.
func Decide(raw, scheme string, trusted func(kind string) bool) (Action, Outcome, error) {
	a, err := Parse(raw, scheme)
	switch {
	case err != nil:
		return a, ShowWindow, err
	case !a.NeedsConfirm():
		return a, ShowPage, nil
	case trusted != nil && slices.Contains(TrustableKinds, a.Kind) && trusted(a.Kind):
		return a, RunNow, nil
	default:
		return a, AskFirst, nil
	}
}

// ErrNotPending: the action expired, was replaced by a newer link, or was
// already answered.
var ErrNotPending = errors.New("this link expired or was already answered")

// Answer settles the pending action id: cancelled ones are dropped;
// allowed ones run, and with remember their kind is trusted from now on
// (trust is per kind: every line choice, not one group and member).
func Answer(b *Broker, id string, allow, remember bool, r Runner, trust func(kind string)) (api.Change, bool, error) {
	a, ok := b.Take(id)
	if !ok {
		return api.Change{}, false, ErrNotPending
	}
	if !allow {
		return api.Change{}, false, nil
	}
	if remember && trust != nil && slices.Contains(TrustableKinds, a.Kind) {
		trust(a.Kind)
	}
	ch, err := Run(r, a)
	return ch, err == nil, err
}

// Pending is an action waiting for the person to allow or cancel it.
type Pending struct {
	ID      string    `json:"id"`
	Action  Action    `json:"action"`
	Expires time.Time `json:"expires"`
}

// Broker holds at most one pending action: a newer link replaces it, and
// it expires after TTL so an old link never runs later by surprise.
type Broker struct {
	TTL time.Duration
	Now func() time.Time

	mu      sync.Mutex
	pending *Pending
}

func (b *Broker) now() time.Time {
	if b.Now != nil {
		return b.Now()
	}
	return time.Now()
}

func (b *Broker) ttl() time.Duration {
	if b.TTL > 0 {
		return b.TTL
	}
	return 2 * time.Minute
}

// Offer makes a the pending action.
func (b *Broker) Offer(a Action) Pending {
	var id [8]byte
	_, _ = rand.Read(id[:])
	p := Pending{ID: hex.EncodeToString(id[:]), Action: a, Expires: b.now().Add(b.ttl())}
	b.mu.Lock()
	b.pending = &p
	b.mu.Unlock()
	return p
}

// Current is the pending action, if one has not expired.
func (b *Broker) Current() (Pending, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pending == nil || b.now().After(b.pending.Expires) {
		b.pending = nil
		return Pending{}, false
	}
	return *b.pending, true
}

// Take removes the pending action with id and returns it, if it is still
// pending: each one is answered once.
func (b *Broker) Take(id string) (Action, bool) {
	// One critical section: two answers with the same id cannot both get it.
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.pending == nil || b.now().After(b.pending.Expires) || b.pending.ID != id {
		return Action{}, false
	}
	a := b.pending.Action
	b.pending = nil
	return a, true
}
