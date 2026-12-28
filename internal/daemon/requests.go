package daemon

import (
	"cmp"
	"context"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/profile"
)

// requestLimit is how many closed connections the request history keeps.
const requestLimit = 1000

// requestLog keeps recently closed connections. It lives in the daemon,
// not the core, so the history survives core restarts and switching
// enhanced mode on or off.
type requestLog struct {
	mu     sync.Mutex
	cursor uint64            // the core's, for the next ClosedConnections
	items  []core.Connection // oldest first, at most requestLimit
	seen   map[string]bool   // IDs in items
	// layers is, by ID, the layer of the rule each kept connection matched,
	// taken from the config running when it was recorded (so a later
	// config does not relabel it).
	layers     map[string]string
	references map[string]requestReference
}

// add records closed connections, skipping ones already kept (a cursor
// from another core run returns everything that core remembers), and
// returns the ones that were new.
func (l *requestLog) add(conns []core.Connection, layerOf func(rule string) string, reference ...func(core.Connection) requestReference) (added []core.Connection) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.seen == nil {
		l.seen = map[string]bool{}
		l.layers = map[string]string{}
	}
	if l.references == nil {
		l.references = map[string]requestReference{}
	}
	for _, c := range conns {
		if c.ID == "" || l.seen[c.ID] {
			continue
		}
		l.seen[c.ID] = true
		if len(reference) > 0 {
			r := reference[0](c)
			if r.Revision != "" {
				l.references[c.ID] = r
			}
		}
		if layerOf != nil {
			if lay := layerOf(c.Rule); lay != "" {
				l.layers[c.ID] = lay
			}
		}
		l.items = append(l.items, c)
		added = append(added, c)
	}
	if n := len(l.items) - requestLimit; n > 0 {
		for _, c := range l.items[:n] {
			delete(l.seen, c.ID)
			delete(l.layers, c.ID)
			delete(l.references, c.ID)
		}
		l.items = append([]core.Connection(nil), l.items[n:]...)
	}
	return added
}

func (l *requestLog) reference(id string) requestReference {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.references[id]
}

func (l *requestLog) closed() []core.Connection {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.items)
}

// layer is the layer recorded for a kept connection.
func (l *requestLog) layer(id string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.layers[id]
}

// pollClosed fetches connections the core closed since the last call and
// returns the ones not seen before.
func (s *Service) pollClosed() []core.Connection {
	h, ok := s.core.(core.History)
	if !ok {
		return nil
	}
	s.reqs.mu.Lock()
	since := s.reqs.cursor
	s.reqs.mu.Unlock()
	conns, next, err := h.ClosedConnections(since)
	if err != nil {
		return nil
	}
	s.reqs.mu.Lock()
	s.reqs.cursor = next
	s.reqs.mu.Unlock()
	return s.reqs.add(conns, s.layerOfRule, s.ruleReference)
}

// TrackRequests collects closed connections and counts usage every two
// seconds until ctx ends, saving the usage every minute. The core
// remembers its last 1000 closed connections, so a pause (the computer
// asleep) loses only what overflowed meanwhile.
func (s *Service) TrackRequests(ctx context.Context) {
	tick := time.NewTicker(2 * time.Second)
	defer tick.Stop()
	save := time.NewTicker(time.Minute)
	defer save.Stop()
	for {
		select {
		case <-ctx.Done():
			s.usage.save()
			return
		case now := <-tick.C:
			s.sampleUsage(now)
		case <-save.C:
			s.usage.save()
		}
	}
}

// viaOf tells where a connection went from the last hop of its chain.
func viaOf(chain []string) string {
	if len(chain) == 0 {
		return ""
	}
	switch chain[len(chain)-1] {
	case profile.PolicyDirect:
		return api.ViaDirect
	case profile.PolicyReject:
		return api.ViaReject
	}
	return api.ViaProxy
}

// connReasons are the failure codes clients know; a core's other code
// reads as conn.failed, so the app always has a text for it.
var connReasons = map[string]bool{
	api.ReasonConnTimeout: true, api.ReasonConnRefused: true, api.ReasonConnDNS: true, api.ReasonConnTLS: true,
	api.ReasonConnClosed: true, api.ReasonConnUnreachable: true, api.ReasonConnFailed: true, api.ReasonConnIPv6Off: true,
}

func toRequest(c core.Connection, active bool) api.Request {
	if c.ErrorCode != "" && !connReasons[c.ErrorCode] {
		c.ErrorCode = api.ReasonConnFailed
	}
	r := api.Request{Connection: c, Via: viaOf(c.Chain), Active: active}
	if c.Process != "" {
		r.App = displayName(c.Process)
	}
	return r
}

// requestFilter is the query of GET /v1/requests.
type requestFilter struct {
	app, host, via, state string
	q                     []queryTerm
	collapse              bool
	limit                 int
}

// queryTerm is one word of a request search: every word must match
// (host, address, app, rule or a hop of the route), and one that starts
// with "-" must not. "quoted words" are one term.
type queryTerm struct {
	text string // lower case
	not  bool
}

// parseQuery splits a search into terms: words separated by spaces,
// "a phrase" in double quotes, -word or -"a phrase" to exclude. A lone
// "-" or "" is ignored.
func parseQuery(q string) []queryTerm {
	var out []queryTerm
	rs := []rune(strings.ToLower(q))
	for i := 0; i < len(rs); {
		if rs[i] == ' ' || rs[i] == '\t' {
			i++
			continue
		}
		t := queryTerm{}
		if rs[i] == '-' {
			t.not = true
			i++
		}
		var w []rune
		if i < len(rs) && rs[i] == '"' {
			i++
			for i < len(rs) && rs[i] != '"' {
				w = append(w, rs[i])
				i++
			}
			i++ // the closing quote
		} else {
			for i < len(rs) && rs[i] != ' ' && rs[i] != '\t' {
				w = append(w, rs[i])
				i++
			}
		}
		if t.text = strings.TrimSpace(string(w)); t.text != "" {
			out = append(out, t)
		}
	}
	return out
}

// matchQuery reports whether a request matches every term.
func matchQuery(terms []queryTerm, r api.Request) bool {
	fields := append([]string{r.Host, r.DestIP, r.App, r.Rule}, r.Chain...)
	for _, t := range terms {
		hit := slices.ContainsFunc(fields, func(v string) bool { return strings.Contains(strings.ToLower(v), t.text) })
		if hit == t.not {
			return false
		}
	}
	return true
}

// repeatKey is what makes two requests the same for collapsing: target,
// app, line (last hop) and outcome.
func repeatKey(r api.Request) string {
	target := cmp.Or(r.Host, r.DestIP)
	outcome := "ok"
	switch {
	case r.Active:
		outcome = "open"
	case r.Error != "":
		outcome = "failed:" + r.ErrorCode
	}
	last := ""
	if len(r.Chain) > 0 {
		last = r.Chain[len(r.Chain)-1]
	}
	return strings.Join([]string{target, r.DestPort, cmp.Or(r.Process, r.App), last, outcome}, "\x00")
}

// collapseRequests folds runs of the same request (repeatKey) next to
// each other into their first one (the newest), counting them in Count.
func collapseRequests(rs []api.Request) []api.Request {
	var out []api.Request
	prev := ""
	for _, r := range rs {
		k := repeatKey(r)
		if len(out) > 0 && k == prev {
			last := &out[len(out)-1]
			last.Count = max(last.Count, 1) + 1
			continue
		}
		out, prev = append(out, r), k
	}
	return out
}

func parseRequestFilter(v url.Values) (requestFilter, error) {
	f := requestFilter{
		app: strings.ToLower(strings.TrimSpace(v.Get("app"))), host: strings.ToLower(strings.TrimSpace(v.Get("host"))),
		via: strings.ToLower(v.Get("via")), state: strings.ToLower(v.Get("state")), q: parseQuery(v.Get("q")),
		limit: 200,
	}
	if c := v.Get("collapse"); c != "" {
		b, err := strconv.ParseBool(c)
		if err != nil {
			return f, errorf(api.CodeBadRequest, "use collapse=true or false", "bad collapse %q", c)
		}
		f.collapse = b
	}
	switch f.via {
	case "", api.ViaDirect, api.ViaProxy, api.ViaReject:
	default:
		return f, errorf(api.CodeBadRequest, "use direct, proxy or reject", "unknown via %q", f.via)
	}
	switch f.state {
	case "", "active", "closed", "failed":
	default:
		return f, errorf(api.CodeBadRequest, "use active, closed or failed", "unknown state %q", f.state)
	}
	if l := v.Get("limit"); l != "" {
		n, err := strconv.Atoi(l)
		if err != nil || n < 1 {
			return f, errorf(api.CodeBadRequest, "pass a positive number", "bad limit %q", l)
		}
		f.limit = min(n, requestLimit)
	}
	return f, nil
}

func (f requestFilter) match(r api.Request) bool {
	switch {
	case f.via != "" && r.Via != f.via:
		return false
	case f.state == "active" && !r.Active, f.state == "closed" && r.Active, f.state == "failed" && r.Error == "":
		return false
	case f.host != "" && !strings.Contains(strings.ToLower(r.Host), f.host) && !strings.Contains(r.DestIP, f.host):
		return false
	case f.app != "" && !strings.Contains(strings.ToLower(r.App), f.app) && !strings.Contains(strings.ToLower(r.Process), f.app):
		return false
	}
	return matchQuery(f.q, r)
}

// Requests lists open and recently closed connections, newest first.
// Open ones carry their live speed (up_bps, down_bps) once it is known.
func (s *Service) Requests(v url.Values) (api.RequestList, error) {
	f, err := parseRequestFilter(v)
	if err != nil {
		return api.RequestList{}, err
	}
	out := s.requestRows(f)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start.After(out[j].Start) })
	if f.collapse {
		out = collapseRequests(out)
	}
	list := api.RequestList{Total: len(out), Requests: out}
	if len(out) > f.limit {
		list.Requests = out[:f.limit]
	}
	if list.Requests == nil {
		list.Requests = []api.Request{}
	}
	return list, nil
}

// requestRows is every open and kept closed connection that f matches,
// newest first, open ones with their speed.
func (s *Service) requestRows(f requestFilter) []api.Request {
	var all []api.Request
	if st, ok := s.core.(core.Stats); ok && s.core.Running() {
		if conns, err := st.Connections(); err == nil {
			for _, c := range conns {
				r := toRequest(c, true)
				r.Layer = s.layerOfRule(c.Rule)
				ref := s.ruleReference(c)
				if ref.Revision != "" {
					r.RuleIndex, r.RuleRevision, r.Layer = ref.Index, ref.Revision, ref.Layer
				}
				all = append(all, r)
			}
		}
		s.sampleUsage(time.Now()) // so a connection that just ended shows at once
	}
	for _, c := range s.reqs.closed() {
		r := toRequest(c, false)
		r.Layer = s.reqs.layer(c.ID) // as when it closed
		ref := s.reqs.reference(c.ID)
		if ref.Revision != "" {
			r.RuleIndex, r.RuleRevision, r.Layer = ref.Index, ref.Revision, ref.Layer
		}
		all = append(all, r)
	}
	// A connection can be both open in one listing and closed in the
	// next: keep the closed (final) record.
	byID := map[string]int{}
	out := all[:0]
	for _, r := range all {
		if i, ok := byID[r.ID]; ok {
			if !r.Active {
				out[i] = r
			}
			continue
		}
		if !f.match(r) {
			continue
		}
		byID[r.ID] = len(out)
		out = append(out, r)
	}
	for i := range out {
		if out[i].Active {
			if up, down, ok := s.connSpeed.of(out[i].ID); ok {
				out[i].UpBps, out[i].DownBps = up, down
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start.After(out[j].Start) })
	return out
}

// RequestApps sums the request rows by app (GET /v1/requests/apps): open
// connections and their live speed, and the bytes of every row kept (open
// and the last closed ones), sorted by speed (the default) or total. It
// takes the same app, host, via, state and q filters as GET /v1/requests.
func (s *Service) RequestApps(v url.Values) (api.RequestAppList, error) {
	f, err := parseRequestFilter(v)
	if err != nil {
		return api.RequestAppList{}, err
	}
	by := v.Get("sort")
	switch by {
	case "", "speed", "total":
	default:
		return api.RequestAppList{}, errorf(api.CodeBadRequest, "use speed or total", "unknown sort %q", by)
	}
	idx := map[string]int{}
	var apps []api.RequestApp
	for _, r := range s.requestRows(f) {
		key := r.App
		if key == "" {
			key = r.Process
		}
		i, ok := idx[key]
		if !ok {
			i = len(apps)
			idx[key] = i
			apps = append(apps, api.RequestApp{App: r.App, Process: r.Process})
		}
		a := &apps[i]
		a.Requests++
		a.Upload += r.Upload
		a.Download += r.Download
		if r.Active {
			a.Active++
			a.UpBps += r.UpBps
			a.DownBps += r.DownBps
		}
	}
	total := func(a api.RequestApp) int64 { return a.Upload + a.Download }
	speed := func(a api.RequestApp) int64 { return a.UpBps + a.DownBps }
	sort.SliceStable(apps, func(i, j int) bool {
		x, y := apps[i], apps[j]
		if by == "total" {
			if total(x) != total(y) {
				return total(x) > total(y)
			}
			return speed(x) > speed(y)
		}
		if speed(x) != speed(y) {
			return speed(x) > speed(y)
		}
		if x.Active != y.Active {
			return x.Active > y.Active
		}
		return total(x) > total(y)
	})
	if apps == nil {
		apps = []api.RequestApp{}
	}
	return api.RequestAppList{Apps: apps}, nil
}
