package daemon

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/profile"
)

// The current subscription: the main group takes lines from one source,
// its line moves to the source's fastest when it is not one of them, and
// removing the subscription goes back to every line.
func TestSetLinesFrom(t *testing.T) {
	cred := base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:fixture"))
	ss := func(names ...string) string {
		var out string
		for _, n := range names {
			out += "ss://" + cred + "@127.0.0.1:9#" + n + "\n"
		}
		return out
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/a":
			w.Write([]byte(ss("a-1", "a-2", "a-3")))
		case "/b":
			w.Write([]byte(ss("b-1")))
		case "/c":
			w.Write([]byte(ss("c-1")))
		}
	}))
	defer srv.Close()
	s, _ := newHistService(t)
	ctx := context.Background()
	for _, n := range []string{"a", "b"} {
		var req api.SubscriptionAdd
		req.Name, req.URL, req.Group, req.Update = n, srv.URL+"/"+n, "Proxy", true
		if _, err := s.AddSubscription(ctx, req); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.Select(api.SelectRequest{Group: "Proxy", Member: "b-1"}); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); st.LinesFrom != "" || len(st.Sources) != 2 || st.Sources[0].ID != "subscription:a" || st.Sources[0].Lines != 3 {
		t.Fatalf("status: %q %+v", st.LinesFrom, st.Sources)
	}
	// a-2 answered fastest.
	s.delays.record([]core.Delay{{Name: "a-1", MS: 300}, {Name: "a-2", MS: 80}, {Name: "a-3", Error: "timeout"}}, time.Now(), nil)

	ch, err := s.SetLinesFrom(api.LinesFromRequest{Source: "subscription:a"})
	if err != nil {
		t.Fatal(err)
	}
	if ch.SummaryCode != api.SumLinesSubMoved || ch.SummaryArgs["node"] != "a-2" || ch.SummaryArgs["name"] != "a" {
		t.Fatalf("change: %+v", ch)
	}
	if s.st.Selected["Proxy"] != "a-2" || s.prof.LinesFrom != "subscription:a" {
		t.Fatalf("selected %q, lines_from %q", s.st.Selected["Proxy"], s.prof.LinesFrom)
	}
	r, _ := s.resolve(s.prof)
	if g, _ := r.Group("Proxy"); !slices.Equal(g.Members, []string{"DIRECT", "a-1", "a-2", "a-3"}) {
		t.Fatalf("members: %v", g.Members)
	}
	if st := s.Status(); st.LinesFrom != "subscription:a" {
		t.Fatalf("status lines_from %q", st.LinesFrom)
	}
	// The line is in the source: it stays.
	if ch, _ := s.SetLinesFrom(api.LinesFromRequest{Source: "subscription:a"}); ch.SummaryCode != api.SumLinesSub {
		t.Fatalf("again: %+v", ch)
	}
	// Unknown sources are refused; "all" is every line.
	if _, err := s.SetLinesFrom(api.LinesFromRequest{Source: "subscription:nope"}); err == nil {
		t.Fatal("unknown subscription accepted")
	}
	if ch, err := s.SetLinesFrom(api.LinesFromRequest{Source: "all", DryRun: true}); err != nil || ch.SummaryCode != api.SumLinesAll || s.prof.LinesFrom != "subscription:a" {
		t.Fatalf("dry run: %+v %v (%q)", ch, err, s.prof.LinesFrom)
	}
	// Without measurements the first line of the source is taken.
	if _, err := s.Select(api.SelectRequest{Group: "Proxy", Member: "DIRECT"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetLinesFrom(api.LinesFromRequest{Source: "all"}); err != nil {
		t.Fatal(err)
	}
	s.Select(api.SelectRequest{Group: "Proxy", Member: "a-1"})
	if ch, _ := s.SetLinesFrom(api.LinesFromRequest{Source: "subscription:b"}); ch.SummaryArgs["node"] != "b-1" {
		t.Fatalf("to b: %+v", ch)
	}
	// Removing the current subscription goes back to every line.
	if _, err := s.RemoveSubscription(api.NamesRequest{Names: []string{"b"}}); err != nil {
		t.Fatal(err)
	}
	if s.prof.LinesFrom != "" {
		t.Fatalf("after removal: %q", s.prof.LinesFrom)
	}
	// Kept in the profile.
	if _, err := s.SetLinesFrom(api.LinesFromRequest{Source: "subscription:a"}); err != nil {
		t.Fatal(err)
	}
	p, err := profile.Load(s.profilePath())
	if err != nil || p.LinesFrom != "subscription:a" {
		t.Fatalf("saved profile: %q %v", p.LinesFrom, err)
	}
}

// Turning single sources on and off: the others stay, the original form
// still means "only this one" and clears the list, the last source in use
// cannot be turned off, and removing a subscription drops it from the list.
func TestSetLinesFromEnabled(t *testing.T) {
	cred := base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:fixture"))
	ss := func(names ...string) string {
		var out string
		for _, n := range names {
			out += "ss://" + cred + "@127.0.0.1:9#" + n + "\n"
		}
		return out
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/a":
			w.Write([]byte(ss("a-1", "a-2", "a-3")))
		case "/b":
			w.Write([]byte(ss("b-1")))
		case "/c":
			w.Write([]byte(ss("c-1")))
		}
	}))
	defer srv.Close()
	s, _ := newHistService(t)
	ctx := context.Background()
	for _, n := range []string{"a", "b"} {
		var req api.SubscriptionAdd
		req.Name, req.URL, req.Group, req.Update = n, srv.URL+"/"+n, "Proxy", true
		if _, err := s.AddSubscription(ctx, req); err != nil {
			t.Fatal(err)
		}
	}
	off, on := false, true
	if _, err := s.Select(api.SelectRequest{Group: "Proxy", Member: "b-1"}); err != nil {
		t.Fatal(err)
	}
	ch, err := s.SetLinesFrom(api.LinesFromRequest{Source: "subscription:b", Enabled: &off})
	if err != nil || ch.SummaryCode != api.SumLinesSubOffMoved || ch.SummaryArgs["name"] != "b" || ch.SummaryArgs["node"] != "a-1" {
		t.Fatalf("b off: %+v %v", ch, err)
	}
	if s.prof.LinesFrom != "" || !slices.Equal(s.prof.LinesOff, []string{"subscription:b"}) {
		t.Fatalf("profile: %q %v", s.prof.LinesFrom, s.prof.LinesOff)
	}
	if st := s.Status(); !st.Sources[0].Enabled || st.Sources[1].Enabled {
		t.Fatalf("sources: %+v", st.Sources)
	}
	r, _ := s.resolve(s.prof)
	if g, _ := r.Group("Proxy"); slices.Contains(g.Members, "b-1") {
		t.Fatalf("members: %v", g.Members)
	}
	// The last source in use stays on.
	if _, err := s.SetLinesFrom(api.LinesFromRequest{Source: "subscription:a", Enabled: &off}); err == nil {
		t.Fatal("last source turned off")
	}
	// "all" names no single source.
	if _, err := s.SetLinesFrom(api.LinesFromRequest{Source: "all", Enabled: &off}); err == nil {
		t.Fatal("all accepted with enabled")
	}
	if ch, err := s.SetLinesFrom(api.LinesFromRequest{Source: "subscription:b", Enabled: &on}); err != nil || ch.SummaryCode != api.SumLinesSubOn || len(s.prof.LinesOff) != 0 {
		t.Fatalf("b on: %+v %v %v", ch, err, s.prof.LinesOff)
	}
	// The original form: only b; turning a on from there leaves nothing out.
	if _, err := s.SetLinesFrom(api.LinesFromRequest{Source: "subscription:b"}); err != nil {
		t.Fatal(err)
	}
	if st := s.Status(); st.LinesFrom != "subscription:b" || st.Sources[0].Enabled || !st.Sources[1].Enabled {
		t.Fatalf("only b: %+v", st)
	}
	if _, err := s.SetLinesFrom(api.LinesFromRequest{Source: "subscription:a", Enabled: &on}); err != nil {
		t.Fatal(err)
	}
	if s.prof.LinesFrom != "" || len(s.prof.LinesOff) != 0 {
		t.Fatalf("a on: %q %v", s.prof.LinesFrom, s.prof.LinesOff)
	}
	// The original form clears the list.
	must := func(req api.LinesFromRequest) {
		t.Helper()
		if _, err := s.SetLinesFrom(req); err != nil {
			t.Fatalf("%+v: %v", req, err)
		}
	}
	must(api.LinesFromRequest{Source: "subscription:a", Enabled: &off})
	must(api.LinesFromRequest{Source: "all"})
	if len(s.prof.LinesOff) != 0 {
		t.Fatalf("all: %v", s.prof.LinesOff)
	}
	// A third subscription; removing the only source in use uses every
	// line again rather than none.
	var add api.SubscriptionAdd
	add.Name, add.URL, add.Group, add.Update = "c", srv.URL+"/c", "Proxy", true
	if _, err := s.AddSubscription(ctx, add); err != nil {
		t.Fatal(err)
	}
	must(api.LinesFromRequest{Source: "subscription:a", Enabled: &off})
	must(api.LinesFromRequest{Source: "subscription:b", Enabled: &off})
	if _, err := s.RemoveSubscription(api.NamesRequest{Names: []string{"c"}}); err != nil {
		t.Fatal(err)
	}
	if s.prof.LinesOff != nil {
		t.Fatalf("after removing the source in use: %v", s.prof.LinesOff)
	}
	// Removing a subscription that is off forgets it; the one in use stays.
	if _, err := s.AddSubscription(ctx, add); err != nil {
		t.Fatal(err)
	}
	must(api.LinesFromRequest{Source: "subscription:c", Enabled: &off})
	// Removing the subscription whose line is in use moves to a line left.
	if _, err := s.Select(api.SelectRequest{Group: "Proxy", Member: "b-1"}); err != nil {
		t.Fatal(err)
	}
	if ch, err := s.RemoveSubscription(api.NamesRequest{Names: []string{"b"}}); err != nil || ch.Selected == nil || ch.Selected.Member != "a-1" || s.st.Selected["Proxy"] != "a-1" {
		t.Fatalf("remove b: %+v %v", ch, err)
	}
	if !slices.Equal(s.prof.LinesOff, []string{"subscription:c"}) {
		t.Fatalf("lines_off after removing b: %v", s.prof.LinesOff)
	}
	if _, err := s.RemoveSubscription(api.NamesRequest{Names: []string{"c"}}); err != nil {
		t.Fatal(err)
	}
	if s.prof.LinesOff != nil {
		t.Fatalf("after removing c: %v", s.prof.LinesOff)
	}
	// No lines added by hand: "profile" is not a source to switch.
	if _, err := s.SetLinesFrom(api.LinesFromRequest{Source: "profile", Enabled: &off}); err == nil {
		t.Fatal("profile switched without lines added by hand")
	}
}
