package quickaction

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
)

func TestParseAllowed(t *testing.T) {
	for _, c := range []struct {
		link string
		want Action
	}{
		{"linker://mode/rule", Action{Kind: KindMode, Mode: "rule"}},
		{"LINKER://MODE/global", Action{Kind: KindMode, Mode: "global"}},
		{"linker://mode/direct/", Action{Kind: KindMode, Mode: "direct"}},
		{"linker://select?group=Proxy&member=%E9%A6%99%E6%B8%AF%2001", Action{Kind: KindSelect, Group: "Proxy", Member: "香港 01"}},
		{"linker://select/?member=US&group=Main", Action{Kind: KindSelect, Group: "Main", Member: "US"}},
		{"linker://open", Action{Kind: KindOpen, Page: "home"}},
		{"linker://open?page=rules", Action{Kind: KindOpen, Page: "rules"}},
	} {
		got, err := Parse(c.link, "linker")
		if err != nil || got != c.want {
			t.Errorf("%s: got %+v, %v; want %+v", c.link, got, err, c.want)
		}
	}
}

func TestParseRejects(t *testing.T) {
	long := "linker://select?group=" + strings.Repeat("a", MaxValue+1) + "&member=x"
	for _, link := range []string{
		"",
		"https://mode/rule",
		"linker-preview://mode/rule", // another app's scheme
		"linker:mode/rule",           // opaque
		"linker://mode/",
		"linker://mode/fast",
		"linker://mode/rule/extra",
		"linker://mode/rule?x=1",
		"linker://user:pw@mode/rule",
		"linker://mode:80/rule",
		"linker://mode/rule#x",
		"linker://select?group=Proxy",
		"linker://select?group=Proxy&member=",
		"linker://select?group=%20&member=x",
		"linker://select?group=A&member=B&extra=1",
		"linker://select?group=A&group=B&member=C",
		"linker://select?group=A%0Ab&member=C",
		"linker://select/x?group=A&member=B",
		long,
		"linker://open?page=../../etc",
		"linker://open?page=unknown",
		"linker://open/rules",
		"linker://shell?cmd=rm",
		"linker://update/install",
		"linker://" + strings.Repeat("x", MaxLen),
	} {
		if a, err := Parse(link, "linker"); err == nil {
			t.Errorf("%q accepted as %+v", link, a)
		}
	}
}

func TestParsePreviewScheme(t *testing.T) {
	if _, err := Parse("linker-preview://mode/rule", "linker-preview"); err != nil {
		t.Fatal(err)
	}
	if _, err := Parse("linker://mode/rule", "linker-preview"); err == nil {
		t.Fatal("the preview app accepted the release app's scheme")
	}
}

func TestRouteLinks(t *testing.T) {
	at := func(h, m int) func() time.Time {
		return func() time.Time { return time.Date(2026, 12, 1, h, m, 0, 0, time.Local) }
	}
	defer func() { Now = time.Now }()
	Now = at(20, 30)
	for _, c := range []struct {
		link  string
		until time.Time
	}{
		{"linker://route?site=chat.openai.com&via=US&for=1h", time.Date(2026, 12, 1, 21, 30, 0, 0, time.Local)},
		{"linker://route?site=Example.com&via=proxy&for=4h", time.Date(2026, 12, 2, 0, 30, 0, 0, time.Local)},
		{"linker://route?site=a.example.org&via=node%3AJapan%2001&for=tonight", time.Date(2026, 12, 1, 23, 59, 0, 0, time.Local)},
		{"linker://route?site=github.com&via=direct&for=1h", time.Date(2026, 12, 1, 21, 30, 0, 0, time.Local)},
		{"linker://route?site=github.com&via=auto&for=1h", time.Date(2026, 12, 1, 21, 30, 0, 0, time.Local)},
	} {
		a, err := Parse(c.link, "linker")
		if err != nil || a.Kind != KindRoute || !a.Until.Equal(c.until) {
			t.Errorf("%s: %+v, %v; want until %v", c.link, a, err, c.until)
		}
	}
	if a, _ := Parse("linker://route?site=Example.com&via=proxy&for=4h", "linker"); a.Site != "example.com" {
		t.Errorf("site not lowercased: %q", a.Site)
	}
	for _, link := range []string{
		"linker://route?site=chat.openai.com&via=US",      // for is required
		"linker://route?site=chat.openai.com&for=1h",      // via is required
		"linker://route?site=a.com&via=US&for=2h",         // only 1h, 4h, tonight
		"linker://route?site=a.com&via=US&for=10m",        //
		"linker://route?site=a.com&via=off&for=1h",        // a link cannot remove rules
		"linker://route?site=a.com&via=reject&for=1h",     // or block sites
		"linker://route?site=a.com&via=us&for=1h",         // country codes are upper case
		"linker://route?site=a.com&via=node%3A&for=1h",    // a line name
		"linker://route?site=-bad-.com&via=US&for=1h",     //
		"linker://route?site=localhost&via=US&for=1h",     // a domain
		"linker://route?site=a.com&via=US&for=1h&exact=1", // nothing else
		"linker://route/x?site=a.com&via=US&for=1h",       //
	} {
		if a, err := Parse(link, "linker"); err == nil {
			t.Errorf("%s accepted as %+v", link, a)
		}
	}
	// Temporary rules last at least a minute: with less left, tonight is over.
	Now = func() time.Time { return time.Date(2026, 12, 1, 23, 58, 30, 0, time.Local) }
	if _, err := Parse("linker://route?site=a.com&via=US&for=tonight", "linker"); err == nil {
		t.Error("tonight accepted with 30 seconds left")
	}
}

func TestNeedsConfirm(t *testing.T) {
	if (Action{Kind: KindOpen}).NeedsConfirm() || !(Action{Kind: KindMode}).NeedsConfirm() || !(Action{Kind: KindSelect}).NeedsConfirm() {
		t.Fatal("only open runs without asking")
	}
}

type fakeRunner struct{ calls []string }

func (f *fakeRunner) SetMode(r api.ModeRequest) (api.Change, error) {
	f.calls = append(f.calls, "mode "+r.Mode)
	return api.Change{Applied: true}, nil
}
func (f *fakeRunner) RouteSite(r api.SiteRouteRequest) (api.Change, error) {
	f.calls = append(f.calls, "route "+r.Domain+" via "+r.Via+" until "+r.Until)
	return api.Change{Applied: true}, nil
}
func (f *fakeRunner) InstallSubscription(r api.SubscriptionInstall) (api.Change, error) {
	f.calls = append(f.calls, "install "+r.Name+" "+r.URL)
	return api.Change{Applied: true}, nil
}
func (f *fakeRunner) Select(r api.SelectRequest) (api.Change, error) {
	f.calls = append(f.calls, "select "+r.Group+"="+r.Member)
	return api.Change{Applied: true}, nil
}

func TestRun(t *testing.T) {
	f := &fakeRunner{}
	if _, err := Run(f, Action{Kind: KindMode, Mode: "global"}); err != nil {
		t.Fatal(err)
	}
	if _, err := Run(f, Action{Kind: KindSelect, Group: "G", Member: "M"}); err != nil {
		t.Fatal(err)
	}
	until := time.Date(2026, 12, 1, 21, 30, 0, 0, time.UTC)
	if _, err := Run(f, Action{Kind: KindRoute, Site: "a.com", Via: "US", Until: until}); err != nil {
		t.Fatalf("route: %v", err)
	}
	if _, err := Run(f, Action{Kind: KindOpen}); err == nil {
		t.Fatal("open has nothing to run")
	}
	if strings.Join(f.calls, ";") != "mode global;select G=M;route a.com via US until 2026-12-01T21:30:00Z" {
		t.Fatalf("calls = %v", f.calls)
	}
}

func TestBroker(t *testing.T) {
	now := time.Unix(1000, 0)
	b := &Broker{TTL: time.Minute, Now: func() time.Time { return now }}
	if _, ok := b.Current(); ok {
		t.Fatal("pending before any link")
	}
	first := b.Offer(Action{Kind: KindMode, Mode: "rule"})
	second := b.Offer(Action{Kind: KindMode, Mode: "global"})
	if _, ok := b.Take(first.ID); ok {
		t.Fatal("a replaced action can still be answered")
	}
	if p, ok := b.Current(); !ok || p.ID != second.ID {
		t.Fatal("the newer link is not pending")
	}
	if a, ok := b.Take(second.ID); !ok || a.Mode != "global" {
		t.Fatalf("take: %+v %v", a, ok)
	}
	if _, ok := b.Take(second.ID); ok {
		t.Fatal("answered twice")
	}
	third := b.Offer(Action{Kind: KindSelect, Group: "G", Member: "M"})
	now = now.Add(2 * time.Minute)
	if _, ok := b.Take(third.ID); ok {
		t.Fatal("an expired action ran")
	}
}

func TestDecide(t *testing.T) {
	trusted := map[string]bool{}
	is := func(k string) bool { return trusted[k] }
	for _, c := range []struct {
		link string
		want Outcome
	}{
		{"linker://open?page=rules", ShowPage},
		{"linker://mode/global", AskFirst},
		{"linker://select?group=G&member=M", AskFirst},
		{"linker://mode/nope", ShowWindow},
		{"linker://route?site=a.com&via=US&for=1h", AskFirst},
		{"linker://route?site=a.com&via=off&for=1h", ShowWindow},
		{"linker://shell?cmd=x", ShowWindow},
	} {
		if _, got, _ := Decide(c.link, "linker", is); got != c.want {
			t.Errorf("%s: %v, want %v", c.link, got, c.want)
		}
	}
	trusted["select"] = true
	if _, got, _ := Decide("linker://select?group=G&member=M", "linker", is); got != RunNow {
		t.Fatal("a trusted kind still asks")
	}
	if _, got, _ := Decide("linker://mode/global", "linker", is); got != AskFirst {
		t.Fatal("trusting select trusted mode too")
	}
	if _, got, _ := Decide("linker://route?site=a.com&via=US&for=1h", "linker", is); got != AskFirst {
		t.Fatal("trusting select trusted temporary routes too")
	}
	trusted["route"] = true
	if _, got, _ := Decide("linker://route?site=a.com&via=US&for=1h", "linker", is); got != RunNow {
		t.Fatal("trusted temporary routes still ask")
	}
}

func TestAnswer(t *testing.T) {
	f := &fakeRunner{}
	var trustedKinds []string
	trust := func(k string) { trustedKinds = append(trustedKinds, k) }
	b := &Broker{}
	p := b.Offer(Action{Kind: KindSelect, Group: "G", Member: "M"})
	if _, done, err := Answer(b, p.ID, false, true, f, trust); done || err != nil || len(f.calls) != 0 || len(trustedKinds) != 0 {
		t.Fatalf("cancel ran or trusted: done %v err %v calls %v trusted %v", done, err, f.calls, trustedKinds)
	}
	if _, _, err := Answer(b, p.ID, true, false, f, trust); !errors.Is(err, ErrNotPending) {
		t.Fatalf("answered twice: %v", err)
	}
	p = b.Offer(Action{Kind: KindSelect, Group: "G", Member: "M"})
	if _, done, err := Answer(b, p.ID, true, true, f, trust); !done || err != nil {
		t.Fatalf("allow: %v %v", done, err)
	}
	if strings.Join(f.calls, ";") != "select G=M" || strings.Join(trustedKinds, ",") != "select" {
		t.Fatalf("calls %v trusted %v (trust is the kind, not the group and member)", f.calls, trustedKinds)
	}
}
