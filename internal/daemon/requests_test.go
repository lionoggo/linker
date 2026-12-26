package daemon

import (
	"encoding/json"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
)

// histCore reports open connections and closed ones by cursor, like a
// real core; a restart (epoch++) answers an old cursor with everything.
type histCore struct {
	fakeCore
	open   []core.Connection
	closed []core.Connection
	epoch  uint64
}

func (h *histCore) Totals() (int64, int64, error)           { return 0, 0, nil }
func (h *histCore) Connections() ([]core.Connection, error) { return h.open, nil }
func (h *histCore) CloseConnection(string) error            { return nil }
func (h *histCore) ClosedConnections(since uint64) ([]core.Connection, uint64, error) {
	after := uint64(0)
	if since>>32 == h.epoch {
		after = since & 0xffffffff
	}
	var out []core.Connection
	for i, c := range h.closed {
		if uint64(i+1) > after {
			out = append(out, c)
		}
	}
	return out, h.epoch<<32 | uint64(len(h.closed)), nil
}

func newHistService(t *testing.T) (*Service, *histCore) {
	t.Helper()
	on := true
	h := &histCore{fakeCore: fakeCore{on: &on}, epoch: 1}
	s, err := New(Config{Home: t.TempDir(), Core: h, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	s.readNeighbors = func() (map[netip.Addr]string, error) { return map[netip.Addr]string{}, nil }
	return s, h
}

func reqs(t *testing.T, s *Service, query string) api.RequestList {
	t.Helper()
	v, _ := url.ParseQuery(query)
	l, err := s.Requests(v)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestRequestsHistory(t *testing.T) {
	s, h := newHistService(t)
	t0 := time.Unix(1000, 0)
	chrome := "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
	h.closed = []core.Connection{
		{ID: "a", Host: "openai.com", Process: chrome, Chain: []string{"Proxy", "jp-1"}, Start: t0, End: t0.Add(time.Second)},
		{ID: "b", Host: "baidu.com", Process: "/usr/bin/curl", Chain: []string{"DIRECT"}, Start: t0.Add(time.Second)},
	}
	h.open = []core.Connection{{ID: "c", Host: "github.com", Process: chrome, Chain: []string{"Proxy", "us-1"}, Start: t0.Add(2 * time.Second)}}

	l := reqs(t, s, "")
	if l.Total != 3 || l.Requests[0].ID != "c" || !l.Requests[0].Active || l.Requests[2].ID != "a" {
		t.Fatalf("all = %+v", l)
	}
	if r := l.Requests[2]; r.App != "Google Chrome" || r.Via != api.ViaProxy || r.Active {
		t.Fatalf("closed request = %+v", r)
	}
	if l := reqs(t, s, "via=direct"); l.Total != 1 || l.Requests[0].Host != "baidu.com" {
		t.Fatalf("via=direct = %+v", l)
	}
	if l := reqs(t, s, "app=chrome&state=closed"); l.Total != 1 || l.Requests[0].ID != "a" {
		t.Fatalf("app+state = %+v", l)
	}
	if l := reqs(t, s, "q=us-1"); l.Total != 1 || l.Requests[0].ID != "c" {
		t.Fatalf("q = %+v", l)
	}
	if l := reqs(t, s, "q=github+-chrome"); l.Total != 0 {
		t.Fatalf("exclude = %+v", l)
	}
	if l := reqs(t, s, "q=com+-baidu"); l.Total != 2 {
		t.Fatalf("and/exclude = %+v", l)
	}

	if l := reqs(t, s, "limit=1"); l.Total != 3 || len(l.Requests) != 1 {
		t.Fatalf("limit = %+v", l)
	}

	// c closes; the core restarts (new epoch) and still remembers a, b, c:
	// the history keeps one record each, and c is no longer active.
	h.open = nil
	h.closed = append(h.closed, core.Connection{ID: "c", Host: "github.com", Chain: []string{"Proxy", "us-1"}, Start: t0.Add(2 * time.Second), Download: 9})
	h.epoch = 2
	l = reqs(t, s, "")
	if l.Total != 3 || l.Requests[0].Active || l.Requests[0].Download != 9 {
		t.Fatalf("after restart = %+v", l)
	}

	for _, bad := range []string{"via=tunnel", "state=gone", "limit=x", "collapse=maybe"} {
		v, _ := url.ParseQuery(bad)
		if _, err := s.Requests(v); err == nil {
			t.Errorf("%s: no error", bad)
		}
	}
}

func TestRequestLogLimit(t *testing.T) {
	var l requestLog
	for i := range requestLimit + 10 {
		l.add([]core.Connection{{ID: string(rune('A'+i%26)) + time.Duration(i).String()}}, nil)
	}
	if got := len(l.closed()); got != requestLimit {
		t.Fatalf("kept %d", got)
	}
	if len(l.seen) != requestLimit {
		t.Fatalf("seen has %d", len(l.seen))
	}
}

// A failed connection keeps the core's reason in the request list, as
// error and error_code; state=failed lists only those; a code clients do
// not know reads as conn.failed.
func TestRequestsFailures(t *testing.T) {
	s, h := newHistService(t)
	t0 := time.Unix(1000, 0)
	h.closed = []core.Connection{
		{ID: "a", Host: "openai.com", Chain: []string{"Proxy", "jp-1"}, Start: t0, Error: core.ConnFailureText("jp-1", core.ReasonConnRefused), ErrorCode: core.ReasonConnRefused},
		{ID: "b", Host: "baidu.com", Chain: []string{"DIRECT"}, DestIP: "127.0.0.1", Start: t0.Add(time.Second)},
		{ID: "c", Host: "x.test", Chain: []string{"Proxy", "us-1"}, Start: t0.Add(2 * time.Second), Error: "us-1: something new", ErrorCode: "conn.new"},
	}
	l := reqs(t, s, "state=failed")
	if l.Total != 2 || l.Requests[0].ID != "c" || l.Requests[1].ID != "a" {
		t.Fatalf("state=failed = %+v", l)
	}
	if r := l.Requests[1]; r.Error != "jp-1: connection refused" || r.ErrorCode != api.ReasonConnRefused {
		t.Fatalf("failed request = %+v", r)
	}
	if r := l.Requests[0]; r.ErrorCode != api.ReasonConnFailed {
		t.Fatalf("unknown code = %q", r.ErrorCode)
	}
	direct := reqs(t, s, "host=127.0.0.1")
	if direct.Total != 1 || direct.Requests[0].ID != "b" {
		t.Fatalf("by dest_ip = %+v", direct)
	}
	// The JSON carries error and error_code once each.
	b, _ := json.Marshal(direct.Requests[0])
	if !strings.Contains(string(b), `"dest_ip":"127.0.0.1"`) {
		t.Fatalf("json = %s", b)
	}
	b, _ = json.Marshal(reqs(t, s, "state=failed").Requests[1])
	if !strings.Contains(string(b), `"error":"jp-1: connection refused","error_code":"conn.refused"`) {
		t.Fatalf("json = %s", b)
	}
}

// The search rules, shared with the Requests page (web/src/lib/requests.ts
// reads the same cases in its check).
func TestRequestQuery(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "request_query.json"))
	if err != nil {
		t.Fatal(err)
	}
	var tc struct {
		Requests []api.Request `json:"requests"`
		Cases    []struct {
			Q    string   `json:"q"`
			Want []string `json:"want"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(b, &tc); err != nil {
		t.Fatal(err)
	}
	for _, c := range tc.Cases {
		got := []string{}
		for _, r := range tc.Requests {
			if matchQuery(parseQuery(c.Q), r) {
				got = append(got, r.ID)
			}
		}
		if !slices.Equal(got, c.Want) {
			t.Errorf("q %q: %v, want %v", c.Q, got, c.Want)
		}
	}
}

func TestCollapseRequests(t *testing.T) {
	r := func(id, host, via string, active bool, errCode string) api.Request {
		x := api.Request{Connection: core.Connection{ID: id, Host: host, DestPort: "443", Process: "/Applications/Chrome.app/Contents/MacOS/Chrome", Chain: []string{"Proxy", via}}, Active: active}
		if errCode != "" {
			x.Error, x.ErrorCode = "failed", errCode
		}
		return x
	}
	in := []api.Request{
		r("1", "a.example", "hk", false, ""),
		r("2", "a.example", "hk", false, ""),
		r("3", "a.example", "hk", false, ""),
		r("4", "a.example", "jp", false, ""),                    // another line
		r("5", "a.example", "jp", true, ""),                     // still open
		r("6", "a.example", "jp", false, api.ReasonConnTimeout), // failed
		r("7", "a.example", "jp", false, api.ReasonConnTimeout),
		r("8", "a.example", "jp", false, api.ReasonConnRefused), // another failure
		r("9", "b.example", "hk", false, ""),
		r("10", "a.example", "hk", false, ""), // not next to 1-3
	}
	var got []string
	for _, x := range collapseRequests(in) {
		got = append(got, fmt.Sprintf("%s×%d", x.ID, x.Count))
	}
	want := []string{"1×3", "4×0", "5×0", "6×2", "8×0", "9×0", "10×0"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// collapse=true folds repeats, counts rows after folding and keeps the
// newest of each run.
func TestRequestsCollapse(t *testing.T) {
	s, h := newHistService(t)
	t0 := time.Unix(1000, 0)
	for i := range 5 {
		h.closed = append(h.closed, core.Connection{ID: fmt.Sprint(i), Host: "a.example", DestPort: "443", Process: "/usr/bin/curl", Chain: []string{"DIRECT"}, Start: t0.Add(time.Duration(i) * time.Second)})
	}
	h.closed = append(h.closed, core.Connection{ID: "b", Host: "b.example", DestPort: "443", Process: "/usr/bin/curl", Chain: []string{"DIRECT"}, Start: t0.Add(time.Minute)})
	if l := reqs(t, s, ""); l.Total != 6 || l.Requests[0].Count != 0 {
		t.Fatalf("plain = %+v", l)
	}
	l := reqs(t, s, "collapse=true")
	if l.Total != 2 || len(l.Requests) != 2 || l.Requests[0].ID != "b" || l.Requests[1].ID != "4" || l.Requests[1].Count != 5 {
		t.Fatalf("collapsed = %+v", l)
	}
}
