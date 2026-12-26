package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/core/singbox"
	"github.com/chenhg5/linker/internal/secretstore"
)

// Glenn's lines (#413 follow-up): names with @ and /, served by three
// subscriptions, each with its own server.
const (
	gVLESS  = "glenn.chen@tamaredge.ai-VLESS_TCP/TLS_Vision"
	gTrojan = "glenn.chen@tamaredge.ai-trojan_tcp_Trojan"
	gVMess  = "glenn.chen@tamaredge.ai-VMess_WS"
)

// tapnowYAML is subscription i's config: the same three names, its own
// ports.
func tapnowYAML(i int) string {
	var b strings.Builder
	b.WriteString("proxies:\n")
	for j, n := range []string{gVLESS, gTrojan, gVMess} {
		fmt.Fprintf(&b, "  - {name: %q, type: trojan, server: 127.0.0.1, port: %d, password: fixture, sni: example.com}\n", n, 20000+100*i+j)
	}
	return b.String()
}

// tapnowLine is the profile's copy of subscription i's line j, by name.
func tapnowLine(name string, i, j int) string {
	return fmt.Sprintf("  - {name: %q, type: trojan, server: 127.0.0.1, port: %d, password: fixture, tls: {enabled: true, sni: example.com}}\n", name, 20000+100*i+j)
}

func tapnowService(t *testing.T, c core.Core) *Service {
	t.Helper()
	home := t.TempDir()
	s, err := New(Config{Home: home, Core: c, SystemProxy: nopProxy{}, Secrets: secretstore.NewFileStore(filepath.Join(home, "secrets")), NoUpdates: "test"})
	if err != nil {
		t.Fatal(err)
	}
	for i, name := range []string{"tapnow", "tapnow2", "tapnow3"} {
		body := tapnowYAML(i)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(body)) }))
		t.Cleanup(srv.Close)
		var req api.SubscriptionAdd
		req.Name, req.URL, req.Update = name, srv.URL, true
		if _, err := s.AddSubscription(context.Background(), req); err != nil {
			t.Fatal(err)
		}
	}
	cur := s.GetProfile(true)
	var b strings.Builder
	b.WriteString("proxies:\n")
	// As a merged Clash Verge profile writes them: a second line of the
	// same name gets " 2".
	b.WriteString(tapnowLine(gVLESS, 0, 0))
	b.WriteString(tapnowLine(gTrojan, 0, 1))
	b.WriteString(tapnowLine(gTrojan+" 2", 1, 1))
	b.WriteString(tapnowLine(gVMess, 0, 2))
	b.WriteString(tapnowLine(gVMess+" 2", 1, 2))
	b.WriteString(tapnowLine(gVLESS+" 2", 1, 0))
	b.WriteString(tapnowLine(gVLESS+" 3", 2, 0))
	b.WriteString(tapnowLine(gTrojan+" 3", 2, 1))
	b.WriteString(subscriptionsBlock(t, cur.YAML))
	fmt.Fprintf(&b, `groups:
  - name: Proxy
    type: select
    proxies: [%q, %q, %q, %q, %q]
    use: [tapnow, tapnow2, tapnow3]
  - name: Mine
    type: select
    proxies: [%q, %q]
rules:
  - DOMAIN-SUFFIX,example.org,%s
  - DOMAIN-SUFFIX,example.net,Mine
  - MATCH,Proxy
`, gVLESS, gTrojan+" 2", gVMess, gVLESS+" 3", gTrojan+" 3", gVLESS+" 2", gTrojan, gVMess+" 2")
	if _, err := s.PutProfile(api.Profile{YAML: b.String(), Revision: cur.Revision}); err != nil {
		t.Fatalf("%v\n%s", err, b.String())
	}
	return s
}

// repeatedTags lists what sing-box would refuse as a duplicate tag: two
// outbounds with one tag, or a group listing a member twice.
func repeatedTags(t *testing.T, s *Service) []string {
	t.Helper()
	_, _, raw, err := s.build(s.prof)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	var cfg struct {
		Outbounds []struct {
			Tag       string
			Outbounds []string
		} `json:"outbounds"`
		Endpoints []struct{ Tag string } `json:"endpoints"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	var rep []string
	for _, o := range cfg.Outbounds {
		if seen[o.Tag]++; seen[o.Tag] == 2 {
			rep = append(rep, o.Tag)
		}
		// A group that lists a member twice: sing-box says "duplicate tag".
		in := map[string]bool{}
		for _, m := range o.Outbounds {
			if in[m] {
				rep = append(rep, o.Tag+" lists "+m+" twice")
			}
			in[m] = true
		}
	}
	for _, o := range cfg.Endpoints {
		if seen[o.Tag]++; seen[o.Tag] == 2 {
			rep = append(rep, o.Tag)
		}
	}
	return rep
}

// TestRemoveDuplicateLinesAcrossSubscriptions: the same names from three
// subscriptions, the profile's copies of them (" 2", " 3"), a group that
// lists copies and uses the subscriptions. Once the copies go, the group
// must not list a line twice: the core refused that ("initialize
// outbound[71]: duplicate tag"), so the cleanup was not applied.
func TestRemoveDuplicateLinesAcrossSubscriptions(t *testing.T) {
	s := tapnowService(t, singbox.New())
	if rep := repeatedTags(t, s); len(rep) > 0 {
		t.Fatalf("before: repeated tags %v", rep)
	}
	d, err := s.DuplicateLines()
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Lines) != 8 {
		t.Fatalf("found %d duplicate lines, want 8: %+v", len(d.Lines), d.Lines)
	}
	if _, err := s.RemoveDuplicateLines(api.DuplicateRemove{}); err != nil {
		t.Fatalf("remove: %v", err)
	}
	if rep := repeatedTags(t, s); len(rep) > 0 {
		t.Fatalf("after: repeated tags %v\n%s", rep, s.GetProfile(false).YAML)
	}
	p := s.prof
	if len(p.Proxies) != 0 {
		t.Errorf("profile lines left: %d", len(p.Proxies))
	}
	for _, g := range p.Groups {
		switch g.Name {
		case "Proxy":
			// Every line it listed is one its subscriptions give.
			if len(g.Proxies) != 0 {
				t.Errorf("Proxy still lists %q", g.Proxies)
			}
		case "Mine":
			want := []string{"tapnow2/" + gVLESS, gTrojan}
			if !slices.Equal(g.Proxies, want) {
				t.Errorf("Mine = %q, want %q", g.Proxies, want)
			}
		}
	}
	if want := "DOMAIN-SUFFIX,example.org,tapnow2/" + gVMess; p.Rules[0] != want {
		t.Errorf("rule = %q, want %q", p.Rules[0], want)
	}
}

// refusingCore refuses every config once refuse is set.
type refusingCore struct {
	fakeCore
	refuse *bool
}

func (c refusingCore) Check([]byte) error {
	if *c.refuse {
		return errors.New("initialize outbound[71]: duplicate tag: x")
	}
	return nil
}

// A cleanup the core refuses changes nothing: the profile is not saved,
// no restore point is made, the running config stays.
func TestRemoveDuplicateLinesRefusedKeepsProfile(t *testing.T) {
	on, refuse := true, false
	s := tapnowService(t, refusingCore{fakeCore{on: &on}, &refuse})
	before := s.GetProfile(true)
	saved, err := os.ReadFile(s.profilePath())
	if err != nil {
		t.Fatal(err)
	}
	backups, err := s.ListBackups()
	if err != nil {
		t.Fatal(err)
	}
	refuse = true
	if _, err := s.RemoveDuplicateLines(api.DuplicateRemove{}); err == nil {
		t.Fatal("removed although the core refused the result")
	}
	if after := s.GetProfile(true); after.Revision != before.Revision {
		t.Error("the profile in use changed")
	}
	if now, _ := os.ReadFile(s.profilePath()); string(now) != string(saved) {
		t.Error("the saved profile changed")
	}
	if now, _ := s.ListBackups(); len(now.Backups) != len(backups.Backups) {
		t.Errorf("restore points: %d, were %d", len(now.Backups), len(backups.Backups))
	}
	if !on {
		t.Error("the core was stopped")
	}
}
