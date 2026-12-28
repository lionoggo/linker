package daemon

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/profile"
)

const groupProfile = `mode: rule
listen: 127.0.0.1:27995
proxies:
  - {name: hk, type: socks, server: 10.0.0.1, port: 1080}
  - {name: jp, type: socks, server: 10.0.0.2, port: 1080}
groups:
  - {name: Proxy, type: select, proxies: [hk, jp]}
rules:
  - MATCH,Proxy
`

func newGroupService(t *testing.T) *Service {
	t.Helper()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(groupProfile), 0o600); err != nil {
		t.Fatal(err)
	}
	off := false
	s, err := New(Config{Home: home, Core: fakeCore{on: &off}, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestSetGroup(t *testing.T) {
	s := newGroupService(t)
	backups := func() int { l, _ := s.ListBackups(); return len(l.Backups) }
	before := backups()
	lb := profile.Group{Name: "Balance", Type: profile.GroupLoadBalance, Proxies: []string{"hk", "jp"}, Strategy: "consistent-hashing"}
	if _, err := s.SetGroup(api.GroupSet{Group: lb, DryRun: true}); err != nil {
		t.Fatal(err)
	}
	if slices.ContainsFunc(s.prof.Groups, func(g profile.Group) bool { return g.Name == "Balance" }) {
		t.Fatal("dry run added the group")
	}
	if _, err := s.SetGroup(api.GroupSet{Group: lb}); err != nil {
		t.Fatal(err)
	}
	g := s.prof.Groups[len(s.prof.Groups)-1]
	if g.Name != "Balance" || g.Strategy != "consistent-hashing" || backups() != before+1 {
		t.Fatalf("group %+v backups %d -> %d", g, before, backups())
	}
	// Setting it again replaces it.
	lb.Proxies, lb.Strategy = []string{"jp"}, ""
	if _, err := s.SetGroup(api.GroupSet{Group: lb}); err != nil {
		t.Fatal(err)
	}
	if n := len(s.prof.Groups); n != 2 || strings.Join(s.prof.Groups[1].Proxies, ",") != "jp" {
		t.Fatalf("groups %+v", s.prof.Groups)
	}
	for _, bad := range []profile.Group{
		{Name: "", Type: "select", Proxies: []string{"hk"}},
		{Name: "X", Type: "random", Proxies: []string{"hk"}},
		{Name: "X", Type: "select"},
		{Name: "X", Type: "select", Proxies: []string{"hk"}, Strategy: "round-robin"},
		{Name: "X", Type: "select", Proxies: []string{"X"}},
		{Name: "App: X", Type: "select", Proxies: []string{"hk"}},
		{Name: "hk", Type: "select", Proxies: []string{"jp"}},     // a node's name
		{Name: "X", Type: "select", Proxies: []string{"nowhere"}}, // unknown member: the profile check
	} {
		if _, err := s.SetGroup(api.GroupSet{Group: bad}); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
}

func TestRemoveGroupInUse(t *testing.T) {
	s := newGroupService(t)
	if _, err := s.SetGroup(api.GroupSet{Group: profile.Group{Name: "Relay", Type: "select", Proxies: []string{"jp"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetGroup(api.GroupSet{Group: profile.Group{Name: "Proxy", Type: "select", Proxies: []string{"hk", "Relay"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetVia(api.Via{Name: "hk", Via: "Relay"}); err != nil {
		t.Fatal(err)
	}
	s.prof.Rules = append([]string{"DOMAIN,x.com,Relay"}, s.prof.Rules...)

	_, err := s.RemoveGroup(api.GroupRemove{Name: "Relay"})
	var ae *api.Error
	if !errors.As(err, &ae) || ae.Code != api.CodeInvalid || len(ae.Details) != 3 {
		t.Fatalf("err = %#v", err)
	}
	got := strings.Join(ae.Details, "; ")
	for _, want := range []string{"group Proxy", "via: hk goes via it", "rule DOMAIN,x.com,Relay"} {
		if !strings.Contains(got, want) {
			t.Errorf("details %q lack %q", got, want)
		}
	}
	if !slices.ContainsFunc(s.prof.Groups, func(g profile.Group) bool { return g.Name == "Relay" }) {
		t.Fatal("removed although in use")
	}
	if _, err := s.RemoveGroup(api.GroupRemove{Name: "nope"}); err == nil {
		t.Fatal("removed a missing group")
	}
	// Unused: removed.
	if _, err := s.SetGroup(api.GroupSet{Group: profile.Group{Name: "Spare", Type: "url-test", Proxies: []string{"hk", "jp"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RemoveGroup(api.GroupRemove{Name: "Spare"}); err != nil {
		t.Fatal(err)
	}
}

func TestPatchSettings(t *testing.T) {
	s := newGroupService(t)
	before := s.Settings()
	url := "https://cp.cloudflare.com/generate_204"
	if _, err := s.PatchSettings(api.SettingsPatch{TestURL: &url}); err != nil {
		t.Fatal(err)
	}
	after := s.Settings()
	if after.TestURL != url || after.Listen != before.Listen || after.AllowLAN != before.AllowLAN || strings.Join(after.DNSDirect, ",") != strings.Join(before.DNSDirect, ",") {
		t.Fatalf("patch changed more than test_url: %+v -> %+v", before, after)
	}
	// Concurrent patches of different settings both stick.
	done := make(chan error, 20)
	for i := range 10 {
		go func() {
			u := fmt.Sprintf("https://example.com/%d", i)
			_, err := s.PatchSettings(api.SettingsPatch{TestURL: &u})
			done <- err
		}()
		go func() {
			lan := true
			_, err := s.PatchSettings(api.SettingsPatch{AllowLAN: &lan})
			done <- err
		}()
	}
	for range 20 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if got := s.Settings(); !got.AllowLAN || !strings.HasPrefix(got.TestURL, "https://example.com/") {
		t.Fatalf("after concurrent patches: %+v", got)
	}
	on := true
	if _, err := s.PatchSettings(api.SettingsPatch{MenuBarSpeed: &on}); err == nil {
		t.Fatal("menu_bar_speed outside the app")
	}
}

func TestDNSHostEntries(t *testing.T) {
	s := newGroupService(t)
	done := make(chan error, 10)
	for i := range 10 {
		go func() {
			_, err := s.SetDNSHost(api.DNSHostSet{Name: fmt.Sprintf("host%d.lan", i), Addresses: profile.HostValue{fmt.Sprintf("192.168.1.%d", i+1)}})
			done <- err
		}()
	}
	for range 10 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	if n := len(s.Settings().DNSHosts); n != 10 {
		t.Fatalf("%d entries after 10 concurrent sets", n)
	}
	if _, err := s.SetDNSHost(api.DNSHostSet{Name: "dry.lan", Addresses: profile.HostValue{"10.0.0.1"}, DryRun: true}); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Settings().DNSHosts["dry.lan"]; ok {
		t.Fatal("dry run saved")
	}
	if _, err := s.RemoveDNSHost(api.DNSHostRemove{Name: "HOST3.lan"}); err != nil {
		t.Fatal(err)
	}
	h := s.Settings().DNSHosts
	if _, ok := h["host3.lan"]; ok || len(h) != 9 {
		t.Fatalf("after remove: %v", h)
	}
	var ae *api.Error
	if _, err := s.RemoveDNSHost(api.DNSHostRemove{Name: "nope.lan"}); !errors.As(err, &ae) || ae.Code != api.CodeNotFound {
		t.Fatalf("remove missing: %v", err)
	}
	if _, err := s.SetDNSHost(api.DNSHostSet{Name: "x.lan"}); err == nil {
		t.Fatal("no addresses accepted")
	}
}

// dns_remote_detour: direct is saved and shown; proxy, the default, is
// written as nothing; a PUT from an older client without it keeps it; an
// unknown value is refused.
func TestSettingsDNSRemoteDetour(t *testing.T) {
	s := newGroupService(t)
	if got := s.Settings().DNSRemoteDetour; got != "proxy" {
		t.Fatalf("default %q", got)
	}
	direct := "direct"
	if _, err := s.PatchSettings(api.SettingsPatch{DNSRemoteDetour: &direct}); err != nil {
		t.Fatal(err)
	}
	if s.prof.DNS.RemoteDetour != "direct" || s.Settings().DNSRemoteDetour != "direct" {
		t.Fatalf("saved %q", s.prof.DNS.RemoteDetour)
	}
	old := s.Settings()
	old.DNSRemoteDetour = "" // an older client's PUT
	old.TestURL = "https://example.com/204"
	if _, err := s.SetSettings(old); err != nil {
		t.Fatal(err)
	}
	if s.prof.DNS.RemoteDetour != "direct" {
		t.Fatal("an older client's PUT reset it")
	}
	proxy := "Proxy"
	if _, err := s.PatchSettings(api.SettingsPatch{DNSRemoteDetour: &proxy}); err != nil {
		t.Fatal(err)
	}
	if s.prof.DNS.RemoteDetour != "" || s.Settings().DNSRemoteDetour != "proxy" {
		t.Fatalf("back to proxy: %q", s.prof.DNS.RemoteDetour)
	}
	bad := "tunnel"
	var ae *api.Error
	if _, err := s.PatchSettings(api.SettingsPatch{DNSRemoteDetour: &bad}); !errors.As(err, &ae) || ae.Code != api.CodeBadRequest {
		t.Fatalf("unknown value: %v", err)
	}
}
