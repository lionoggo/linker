package daemon

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/chenhg5/linker/internal/api"
)

const uaToken = "tok-SECRET-4f9a2c"

// panel answers like a v2board-style panel: what it sends depends on the
// User-Agent, through answer. It records the User-Agents it saw.
type panel struct {
	mu     sync.Mutex
	seen   []string
	answer func(ua string, w http.ResponseWriter)
}

func (p *panel) start(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/"+uaToken) {
			http.NotFound(w, r)
			return
		}
		ua := r.Header.Get("User-Agent")
		p.mu.Lock()
		p.seen = append(p.seen, ua)
		p.mu.Unlock()
		p.answer(ua, w)
	}))
	t.Cleanup(srv.Close)
	return srv.URL + "/api/v1/client/" + uaToken
}

func (p *panel) uas() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]string(nil), p.seen...)
}

func htmlPage(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write([]byte("<!DOCTYPE html><html><body>Please use a supported client, " + uaToken + "</body></html>"))
}

func addSub(t *testing.T, s *Service, u string) error {
	t.Helper()
	var req api.SubscriptionAdd
	req.Name, req.URL, req.Update = "Panel", u, true
	_, err := s.AddSubscription(context.Background(), req)
	return err
}

func savedUA(s *Service) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, sub := range s.prof.Subscriptions {
		if sub.Name == "Panel" {
			return sub.UserAgent
		}
	}
	return "(no subscription)"
}

// HTML to Linker, Clash YAML to clash-verge: added on the second try,
// with clash-verge kept for its updates.
func TestSubFallbackUA(t *testing.T) {
	p := &panel{answer: func(ua string, w http.ResponseWriter) {
		if strings.HasPrefix(ua, "clash-verge/") {
			w.Write([]byte(providerYAML("HK-1", "JP-1")))
			return
		}
		htmlPage(w)
	}}
	u := p.start(t)
	s, _ := newHistService(t)
	if err := addSub(t, s, u); err != nil {
		t.Fatal(err)
	}
	if got := p.uas(); len(got) != 2 || !strings.HasPrefix(got[0], "Linker/") || got[1] != "clash-verge/v2.0.0" {
		t.Fatalf("asked as %q", got)
	}
	if ua := savedUA(s); ua != "clash-verge/v2.0.0" {
		t.Fatalf("saved user_agent %q", ua)
	}
	if n := len(s.loadSub("Panel").Nodes); n != 2 {
		t.Fatalf("%d nodes", n)
	}
	// Its updates ask as clash-verge only.
	res, err := s.UpdateSubscriptions(context.Background(), []string{"Panel"})
	if err != nil || res[0].Error != "" {
		t.Fatalf("update: %v %+v", err, res)
	}
	if got := p.uas(); len(got) != 3 || got[2] != "clash-verge/v2.0.0" {
		t.Fatalf("update asked as %q", got)
	}
	checkNoToken(t, s)
}

// Base64 only to v2rayN: every client asked in turn, v2rayN kept.
func TestSubFallbackUALast(t *testing.T) {
	links := base64.StdEncoding.EncodeToString([]byte("trojan://pw@127.0.0.1:443?sni=example.com#HK\ntrojan://pw@127.0.0.1:444?sni=example.com#JP\n"))
	p := &panel{answer: func(ua string, w http.ResponseWriter) {
		if strings.HasPrefix(ua, "v2rayN/") {
			w.Write([]byte(links))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"message":"client not supported"}`))
	}}
	u := p.start(t)
	s, _ := newHistService(t)
	if err := addSub(t, s, u); err != nil {
		t.Fatal(err)
	}
	want := append([]string{"Linker"}, subscriptionFallbackUAs...)
	got := p.uas()
	if len(got) != len(want) || got[len(got)-1] != "v2rayN/7.0" {
		t.Fatalf("asked as %q", got)
	}
	if ua := savedUA(s); ua != "v2rayN/7.0" {
		t.Fatalf("saved user_agent %q", ua)
	}
	// A subscription added before this (no user_agent), updated: the same
	// fallback, and the User-Agent saved then.
	s.mu.Lock()
	p2 := s.prof.Clone()
	p2.Subscriptions[0].UserAgent = ""
	s.apply(p2, false, sum(api.SumSubsUpdated, "test"))
	s.mu.Unlock()
	if res, err := s.UpdateSubscriptions(context.Background(), nil); err != nil || res[0].Error != "" {
		t.Fatalf("update: %v %+v", err, res)
	}
	if ua := savedUA(s); ua != "v2rayN/7.0" {
		t.Fatalf("saved on update: %q", ua)
	}
	checkNoToken(t, s)
}

// Nothing works: one try per client, then an error that says what came
// back and nothing of it, the token least of all.
func TestSubFallbackUANone(t *testing.T) {
	for _, tc := range []struct {
		name   string
		answer func(w http.ResponseWriter)
		code   string
		says   string
	}{
		{"html", func(w http.ResponseWriter) { htmlPage(w) }, api.ReasonSubFormatHTML, "an HTML page (HTTP 200, text/html)"},
		{"json", func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/json")
			w.Write([]byte(`{"error":"expired ` + uaToken + `"}`))
		}, api.ReasonSubFormatJSON, "JSON (HTTP 200, application/json)"},
		{"empty", func(w http.ResponseWriter) {}, api.ReasonSubFormatEmpty, "empty"},
		{"other", func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Write([]byte("\x00\x01" + uaToken))
		}, api.ReasonSubFormat, "application/octet-stream"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &panel{answer: func(ua string, w http.ResponseWriter) { tc.answer(w) }}
			u := p.start(t)
			s, _ := newHistService(t)
			err := addSub(t, s, u)
			var ae *api.Error
			if !errors.As(err, &ae) || ae.ReasonCode != tc.code {
				t.Fatalf("error %v", err)
			}
			if !strings.Contains(ae.Message, tc.says) || !strings.Contains(ae.Message, "v2rayN/7.0: ") {
				t.Fatalf("message %q", ae.Message)
			}
			if strings.Contains(err.Error(), uaToken) || strings.Contains(ae.Message, "client not") {
				t.Fatalf("the error shows the answer: %q", err)
			}
			if n := len(p.uas()); n != 1+len(subscriptionFallbackUAs) {
				t.Fatalf("%d tries", n)
			}
			if savedUA(s) != "(no subscription)" {
				t.Fatal("added anyway")
			}
			checkNoToken(t, s)
		})
	}
}

// No retry with other clients on an HTTP error, on a subscription that
// has its own User-Agent, or when Linker's got a subscription.
func TestSubFallbackUANotTried(t *testing.T) {
	p := &panel{answer: func(ua string, w http.ResponseWriter) { http.Error(w, "gone", http.StatusForbidden) }}
	u := p.start(t)
	s, _ := newHistService(t)
	if err := addSub(t, s, u); err == nil {
		t.Fatal("added")
	}
	for _, ua := range p.uas() {
		if !strings.HasPrefix(ua, "Linker/") {
			t.Fatalf("HTTP 403 retried as %q", ua)
		}
	}
	p2 := &panel{answer: func(ua string, w http.ResponseWriter) { htmlPage(w) }}
	u2 := p2.start(t)
	var req api.SubscriptionAdd
	req.Name, req.URL, req.Update, req.UserAgent = "Own", u2, true, "MyClient/1"
	if _, err := s.AddSubscription(context.Background(), req); err == nil {
		t.Fatal("added")
	}
	if got := p2.uas(); len(got) != 1 || got[0] != "MyClient/1" {
		t.Fatalf("its own User-Agent was not the only one: %q", got)
	}
	p3 := &panel{answer: func(ua string, w http.ResponseWriter) { w.Write([]byte(providerYAML("HK-1"))) }}
	u3 := p3.start(t)
	if err := addSub(t, s, u3); err != nil {
		t.Fatal(err)
	}
	if got := p3.uas(); len(got) != 1 || savedUA(s) != "" {
		t.Fatalf("asked as %q, saved %q", got, savedUA(s))
	}
}

// checkNoToken: the event log and the subscription caches never hold
// the token.
func checkNoToken(t *testing.T, s *Service) {
	t.Helper()
	for _, e := range s.Events(0).Events {
		if strings.Contains(e.Text, uaToken) {
			t.Fatalf("event log: %s", e.Text)
		}
	}
	for _, sub := range s.Subscriptions(false) {
		if strings.Contains(sub.LastError, uaToken) || strings.Contains(sub.URL, uaToken) {
			t.Fatalf("subscription list: %+v", sub)
		}
	}
}
