package daemon

import (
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
	api.ReasonConnClosed: true, api.ReasonConnUnreachable: true, api.ReasonConnFailed: true,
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
	app, host, via, state, q string
	limit                    int
}

func parseRequestFilter(v url.Values) (requestFilter, error) {
	f := requestFilter{
		app: strings.ToLower(strings.TrimSpace(v.Get("app"))), host: strings.ToLower(strings.TrimSpace(v.Get("host"))),
		via: strings.ToLower(v.Get("via")), state: strings.ToLower(v.Get("state")), q: strings.ToLower(strings.TrimSpace(v.Get("q"))),
		limit: 200,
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
	if f.q == "" {
		return true
	}
	for _, v := range append([]string{r.Host, r.DestIP, r.App, r.Rule}, r.Chain...) {
		if strings.Contains(strings.ToLower(v), f.q) {
			return true
		}
	}
	return false
}

// Requests lists open and recently closed connections, newest first.
func (s *Service) Requests(v url.Values) (api.RequestList, error) {
	f, err := parseRequestFilter(v)
	if err != nil {
		return api.RequestList{}, err
	}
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
	sort.SliceStable(out, func(i, j int) bool { return out[i].Start.After(out[j].Start) })
	list := api.RequestList{Total: len(out), Requests: out}
	if len(out) > f.limit {
		list.Requests = out[:f.limit]
	}
	if list.Requests == nil {
		list.Requests = []api.Request{}
	}
	return list, nil
}
