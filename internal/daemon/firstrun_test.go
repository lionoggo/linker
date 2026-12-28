package daemon

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/profile"
)

func ssLink(name string) string {
	user := base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:fixture-only"))
	return fmt.Sprintf("ss://%s@127.0.0.1:1#%s", user, name)
}

func lastEvent(s *Service) string {
	ev := s.Events(1).Events
	if len(ev) == 0 {
		return ""
	}
	return ev[len(ev)-1].Text
}

func TestAutoPickAfterFirstImport(t *testing.T) {
	s, _ := newHistService(t)
	// Dry run: nothing is chosen.
	ch, err := s.ImportNodes(api.ImportRequest{Text: ssLink("A"), DryRun: true})
	if err != nil || ch.Selected != nil || s.st.Selected["Proxy"] != "" {
		t.Fatalf("dry run picked: %+v %v", ch.Change, err)
	}
	ch, err = s.ImportNodes(api.ImportRequest{Text: ssLink("A") + "\n" + ssLink("B")})
	if err != nil {
		t.Fatal(err)
	}
	if ch.Selected == nil || *ch.Selected != (api.Selection{Group: "Proxy", Member: "A"}) || s.st.Selected["Proxy"] != "A" {
		t.Fatalf("first import: %+v, state %v", ch.Selected, s.st.Selected)
	}
	if !strings.Contains(ch.Summary, "Proxy now uses A") || !strings.Contains(lastEvent(s), "picked automatically") {
		t.Fatalf("summary %q, event %q", ch.Summary, lastEvent(s))
	}
	// The group has lines now: later imports leave the choice alone, even
	// when the person went back to DIRECT.
	if _, err := s.Select(api.SelectRequest{Group: "Proxy", Member: "DIRECT"}); err != nil {
		t.Fatal(err)
	}
	ch, err = s.ImportNodes(api.ImportRequest{Text: ssLink("C")})
	if err != nil || ch.Selected != nil || s.st.Selected["Proxy"] != "DIRECT" {
		t.Fatalf("second import changed the choice: %+v %v %v", ch.Selected, s.st.Selected, err)
	}
}

func TestAutoPickPrefersFastestAndClashPreview(t *testing.T) {
	s, _ := newHistService(t)
	yaml := `proxies:
  - {name: A, type: ss, server: 127.0.0.1, port: 1, cipher: aes-128-gcm, password: fixture-only}
  - {name: B, type: ss, server: 127.0.0.1, port: 1, cipher: aes-128-gcm, password: fixture-only}
proxy-groups:
  - {name: Main, type: select, proxies: [DIRECT, A, Auto]}
  - {name: Auto, type: url-test, proxies: [A, B], url: "http://127.0.0.1/", interval: 300}
rules:
  - MATCH,Main
`
	before := len(s.prof.Rules)
	pre, err := s.ImportClash(api.ClashImport{YAML: yaml, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if pre.Selected != nil || strings.Join(pre.ProxyNames, ",") != "A,B" || strings.Join(pre.GroupNames, ",") != "Main,Auto" ||
		pre.Replaces.Rules != before || pre.Replaces.Groups != 1 || pre.Replaces.Proxies != 0 {
		t.Fatalf("preview: %+v", pre)
	}
	// A subscription kept across the import joins the new main group.
	s.prof.Subscriptions = append(s.prof.Subscriptions, profile.Subscription{Name: "sub", URL: "https://example.invalid/sub"})
	if pre, err := s.ImportClash(api.ClashImport{YAML: yaml, DryRun: true}); err != nil || strings.Join(pre.SubscriptionsJoin, ",") != "sub" || pre.MainGroup != "Main" {
		t.Fatalf("kept subscription: %+v %v", pre, err)
	}
	s.prof.Subscriptions = nil
	res, err := s.ImportClash(api.ClashImport{YAML: yaml})
	if err != nil {
		t.Fatal(err)
	}
	if res.Selected == nil || *res.Selected != (api.Selection{Group: "Main", Member: "Auto"}) {
		t.Fatalf("import picked %+v", res.Selected)
	}
}

type busyCore struct {
	fakeCore
	addr string
}

func (c busyCore) Start([]byte) error {
	return errors.New("start inbound/mixed[mixed-in]: listen tcp " + c.addr + ": bind: address already in use")
}

func TestStartReportsBusyPortWithAFreeOne(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	addr := busy.Addr().String()
	on := false
	s, err := New(Config{Home: t.TempDir(), Core: busyCore{fakeCore: fakeCore{on: &on}, addr: addr}, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	s.prof.Listen = addr
	_, err = s.Start(api.StartRequest{})
	var ae *api.Error
	if !errors.As(err, &ae) || ae.StartIssue == nil || ae.StartIssue.Reason != "port_in_use" || ae.StartIssue.Setting != "listen" || ae.StartIssue.Listen != addr {
		t.Fatalf("start error: %#v", err)
	}
	if ae.ReasonCode != api.ReasonPortBusy || ae.ReasonArgs["addr"] != addr {
		t.Fatalf("reason %q %v", ae.ReasonCode, ae.ReasonArgs)
	}
	if st := s.Status(); st.LastErrorCode != api.ReasonPortBusy || st.LastErrorArgs["addr"] != addr {
		t.Fatalf("status last error code %q %v", st.LastErrorCode, st.LastErrorArgs)
	}
	// The program that holds the port is named, where the system tells
	// (here: this test process).
	if i := ae.StartIssue; i.HolderPID != 0 && (i.HolderPID != os.Getpid() || i.HolderName == "" || i.HolderLinker) {
		t.Fatalf("holder: pid %d (want %d), name %q, linker %v", i.HolderPID, os.Getpid(), i.HolderName, i.HolderLinker)
	}
	free := ae.StartIssue.FreeListen
	if !strings.Contains(strings.Join(ae.Details, "; "), "free: "+free) {
		t.Fatalf("details: %v", ae.Details)
	}
	if free == "" || free == addr || !strings.Contains(ae.Suggestion, "linker settings set --listen "+free) {
		t.Fatalf("free %q, suggestion %q", free, ae.Suggestion)
	}
	if ln, err := net.Listen("tcp", free); err != nil {
		t.Fatalf("suggested %s is not free: %v", free, err)
	} else {
		ln.Close()
	}
	if st := s.Status(); st.StartIssue == nil || st.StartIssue.FreeListen != free {
		t.Fatalf("status start_issue: %+v", st.StartIssue)
	}
	// Once listen changes, the advice is gone.
	s.prof.Listen = free
	if st := s.Status(); st.StartIssue != nil {
		t.Fatalf("stale start_issue: %+v", st.StartIssue)
	}
	// A failure that is not a busy port carries no details.
	if portIssue("rule set download failed", s.prof) != nil {
		t.Fatal("non-port error recognized as busy port")
	}
}

// The real cores switch a select group's member; the fake just accepts it.
func (fakeCore) Select(string, string) error { return nil }
