package daemon

import (
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
)

// A one-click import adds the subscription like the Subscriptions page
// does; the same address again updates it; a taken name gets a number;
// the address never reaches events.
func TestInstallSubscription(t *testing.T) {
	const token = "Tok3nFromProvider42"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "socks5://127.0.0.1:1#sub-"+strings.TrimPrefix(r.URL.Path, "/")+"\n")
	}))
	defer srv.Close()
	s, _, _ := newTempService(t)

	ch, err := s.InstallSubscription(api.SubscriptionInstall{Name: "Air", URL: srv.URL + "/a?token=" + token})
	if err != nil || ch.SummaryCode != api.SumSubAddedNodes {
		t.Fatalf("install: %+v %v", ch, err)
	}
	if s.SubscriptionWithURL(srv.URL+"/a?token="+token) != "Air" {
		t.Fatal("not added")
	}
	s.mu.Lock()
	use := s.prof.Groups[0].Use
	s.mu.Unlock()
	if !slices.Contains(use, "Air") {
		t.Fatalf("not in the main group: %v", use)
	}
	if subs := s.Subscriptions(false); subs[0].Interval == "" {
		t.Fatal("no interval")
	} else if d, err := time.ParseDuration(subs[0].Interval); err != nil || d != 12*time.Hour {
		t.Fatalf("interval %q, want 12h", subs[0].Interval)
	}

	// The same address: updated, not added twice.
	ch, err = s.InstallSubscription(api.SubscriptionInstall{Name: "Air again", URL: srv.URL + "/a?token=" + token})
	if err != nil || ch.SummaryCode != api.SumSubsUpdated {
		t.Fatalf("again: %+v %v", ch, err)
	}
	// Another address, a name in use.
	if _, err := s.InstallSubscription(api.SubscriptionInstall{Name: "Air", URL: srv.URL + "/b?token=" + token}); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, sub := range s.Subscriptions(false) {
		names = append(names, sub.Name)
	}
	if !slices.Equal(names, []string{"Air", "Air 2"}) {
		t.Fatalf("subscriptions %v", names)
	}

	// A provider that fails: an error without the address.
	_, err = s.InstallSubscription(api.SubscriptionInstall{Name: "Down", URL: "http://127.0.0.1:1/c?token=" + token})
	if err == nil || strings.Contains(err.Error(), token) {
		t.Fatalf("failing install: %v", err)
	}
	for _, e := range s.Events(0).Events {
		if strings.Contains(e.Text, token) {
			t.Fatalf("event carries the token: %q", e.Text)
		}
	}
}
