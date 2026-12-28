package daemon

import (
	"encoding/json"
	"errors"
	"net/netip"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/backup"
	"github.com/chenhg5/linker/internal/profile"
)

const lanPass = "s3cret-lan:pw"

// lanService runs with LAN addresses of its own: two IPv4, one IPv6.
func lanService(t *testing.T) (*Service, *[]api.LANAddress) {
	t.Helper()
	s, _ := newHistService(t)
	addrs := []api.LANAddress{{IP: "192.0.2.5", Interface: "en0"}, {IP: "198.51.100.7", Interface: "en1"}, {IP: "2001:db8::5", Interface: "en0"}}
	s.listLAN = func() ([]api.LANAddress, error) { return addrs, nil }
	return s, &addrs
}

func setLANAuth(t *testing.T, s *Service, user, pass string) {
	t.Helper()
	on := true
	if _, err := s.PatchSettings(api.SettingsPatch{AllowLAN: &on, LANUser: &user, LANPassword: &pass}); err != nil {
		t.Fatal(err)
	}
}

type inbound struct {
	Type   string `json:"type"`
	Tag    string `json:"tag"`
	Listen string `json:"listen"`
	Port   int    `json:"listen_port"`
	Users  []struct {
		Username, Password string
	} `json:"users"`
}

func inbounds(t *testing.T, s *Service) map[string]inbound {
	t.Helper()
	s.mu.Lock()
	_, _, cfg, err := s.build(s.prof)
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	var c struct{ Inbounds []inbound }
	if err := json.Unmarshal(cfg, &c); err != nil {
		t.Fatal(err)
	}
	out := map[string]inbound{}
	for _, in := range c.Inbounds {
		out[in.Tag] = in
	}
	return out
}

// With a LAN password the proxy ports listen on loopback without one and
// on each LAN IPv4 address with it.
func TestLANPasswordInbounds(t *testing.T) {
	s, _ := lanService(t)
	socks := "127.0.0.1:17892"
	if _, err := s.PatchSettings(api.SettingsPatch{SOCKSListen: &socks}); err != nil {
		t.Fatal(err)
	}
	setLANAuth(t, s, "phone", lanPass)
	in := inbounds(t, s)
	for _, tag := range []string{"mixed-in", "socks-in"} {
		if l := in[tag]; l.Listen != "127.0.0.1" || len(l.Users) != 0 {
			t.Errorf("%s = %+v, want loopback without users", tag, l)
		}
		for i, ip := range []string{"192.0.2.5", "198.51.100.7"} {
			l := in[tag+"-lan-"+string(rune('0'+i))]
			if l.Listen != ip || len(l.Users) != 1 || l.Users[0].Username != "phone" || l.Users[0].Password != lanPass || l.Port != in[tag].Port {
				t.Errorf("%s on %s = %+v", tag, ip, l)
			}
		}
	}
	for tag, l := range in {
		if strings.Contains(l.Listen, ":") || l.Listen == "::" || l.Listen == "0.0.0.0" {
			t.Errorf("%s listens on %s: IPv6 and wildcards are left out with a LAN password", tag, l.Listen)
		}
	}
	// The Devices page lists the addresses that ask for it, IPv4 only.
	lan, err := s.LAN(false)
	if err != nil {
		t.Fatal(err)
	}
	if len(lan.Addresses) != 2 || lan.Auth == nil || lan.Auth.Username != "phone" || lan.Auth.Password != "***" || !lan.Auth.PasswordSet {
		t.Fatalf("LAN = %+v auth %+v", lan.Addresses, lan.Auth)
	}
	if lan, _ := s.LAN(true); lan.Auth.Password != lanPass {
		t.Fatalf("secrets=true: password %q", lan.Auth.Password)
	}
	// Without the password: the one wildcard socket, as before.
	none := ""
	if _, err := s.PatchSettings(api.SettingsPatch{LANUser: &none}); err != nil {
		t.Fatal(err)
	}
	in = inbounds(t, s)
	// Linker's own retry port stays on this computer (V2EX #327).
	if f := in["fetch-in"]; f.Listen != "127.0.0.1" || len(f.Users) != 1 {
		t.Fatalf("fetch port %+v", f)
	}
	delete(in, "fetch-in")
	if in["mixed-in"].Listen != "::" || len(in) != 2 {
		t.Fatalf("without a LAN password: %+v", in)
	}
	if lan, _ := s.LAN(false); lan.Auth != nil || len(lan.Addresses) != 3 {
		t.Fatalf("without a LAN password: %+v", lan)
	}
}

func TestLANPasswordSettings(t *testing.T) {
	s, _ := lanService(t)
	setLANAuth(t, s, "phone", lanPass)
	got := s.Settings()
	if *got.LANUser != "phone" || !got.LANPasswordSet || got.LANPassword != nil {
		t.Fatalf("settings: user %v set %v password %v", *got.LANUser, got.LANPasswordSet, got.LANPassword)
	}
	if b, _ := json.Marshal(got); strings.Contains(string(b), lanPass) {
		t.Fatal("GET /v1/settings gives the password")
	}
	// An older client's PUT, without the fields, keeps them.
	got.LANUser = nil
	if _, err := s.SetSettings(got); err != nil {
		t.Fatal(err)
	}
	if a := s.prof.LANAuth; a == nil || a.Password != lanPass {
		t.Fatalf("an older client's PUT lost the LAN password: %+v", a)
	}
	// A new username keeps the password; a new password keeps the username.
	user, mask, pass := "tablet", "***", "another-one"
	if _, err := s.PatchSettings(api.SettingsPatch{LANUser: &user, LANPassword: &mask}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.PatchSettings(api.SettingsPatch{LANPassword: &pass}); err != nil {
		t.Fatal(err)
	}
	if a := s.prof.LANAuth; a.Username != "tablet" || a.Password != pass {
		t.Fatalf("lan_auth = %+v", a)
	}
	// Refused: a colon in the username, no password at all, control
	// characters. The profile stays as it was.
	for _, tc := range []struct{ user, pass string }{{"a:b", "x"}, {"ok", "bad\npass"}, {strings.Repeat("u", 65), "x"}} {
		_, err := s.PatchSettings(api.SettingsPatch{LANUser: &tc.user, LANPassword: &tc.pass})
		var ae *api.Error
		if !errors.As(err, &ae) || ae.Code != api.CodeBadRequest || ae.ReasonCode != api.ReasonLANAuth {
			t.Errorf("%q/%q: %v", tc.user, tc.pass, err)
		}
	}
	none := ""
	s.PatchSettings(api.SettingsPatch{LANUser: &none})
	if _, err := s.PatchSettings(api.SettingsPatch{LANUser: &user}); err == nil {
		t.Error("a username without a password was saved")
	}
	if _, err := s.PatchSettings(api.SettingsPatch{LANPassword: &pass}); err == nil {
		t.Error("a password without a username was saved")
	}
}

// The profile API masks the password and keeps it when the masked
// profile is saved back; a new username needs it again.
func TestLANPasswordProfileMasked(t *testing.T) {
	s, _ := lanService(t)
	setLANAuth(t, s, "phone", lanPass)
	cur := s.GetProfile(false)
	if strings.Contains(cur.YAML, lanPass) || !strings.Contains(cur.YAML, "***") {
		t.Fatalf("masked profile:\n%s", cur.YAML)
	}
	if _, err := s.PutProfile(api.Profile{YAML: cur.YAML, Revision: cur.Revision}); err != nil {
		t.Fatal(err)
	}
	if s.prof.LANAuth.Password != lanPass {
		t.Fatal("saving the masked profile lost the LAN password")
	}
	cur = s.GetProfile(false)
	y := strings.Replace(cur.YAML, "username: phone", "username: other", 1)
	if _, err := s.PutProfile(api.Profile{YAML: y, Revision: cur.Revision}); err == nil {
		t.Fatal("the saved password went to a new username")
	}
}

// A change of LAN address (another Wi-Fi) calls for a reload.
func TestLANPasswordAddressChange(t *testing.T) {
	s, addrs := lanService(t)
	setLANAuth(t, s, "phone", lanPass)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lanAuthChanged() {
		t.Fatal("changed without a change")
	}
	(*addrs)[1].IP = "198.51.100.8"
	if !s.lanAuthChanged() {
		t.Fatal("a new LAN address did not call for a reload")
	}
	s.build(s.prof)
	(*addrs)[2].IP = "2001:db8::6" // IPv6 is not bound: no reload
	if s.lanAuthChanged() {
		t.Fatal("an IPv6 change called for a reload")
	}
}

func TestLANPasswordNotLogged(t *testing.T) {
	s, _ := lanService(t)
	setLANAuth(t, s, "phone", lanPass)
	s.mu.Lock()
	s.updateLogSecrets()
	s.mu.Unlock()
	s.logState.mu.Lock()
	rep := s.logState.secret
	s.logState.mu.Unlock()
	for _, line := range []string{
		"inbound/mixed[mixed-in-lan-0]: process connection from 192.0.2.9:5000: http: authentication failed, username=phone, password=" + lanPass[:6] + "x",
		"something quoted " + lanPass,
	} {
		if got := redactLog(line, rep); strings.Contains(got, lanPass[:6]) {
			t.Errorf("logged: %s", got)
		}
	}
}

// A public backup leaves the LAN password out; restored on this computer
// for the same username it comes back, else it stays missing and the LAN
// ports are not opened (never opened without it).
func TestLANPasswordPublicBackup(t *testing.T) {
	s, _ := lanService(t)
	setLANAuth(t, s, "phone", lanPass)
	d, err := backup.Export(s.prof, nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(d); strings.Contains(string(b), lanPass) {
		t.Fatal("the public backup has the LAN password")
	}
	prep, err := backup.Prepare(d, s.prof, nil)
	if err != nil {
		t.Fatal(err)
	}
	if a := prep.Profile.LANAuth; a == nil || a.Password != lanPass {
		t.Fatalf("restored here: %+v", a)
	}
	other := s.prof.Clone()
	other.LANAuth = &profile.ListenerUser{Username: "someone", Password: "x"}
	prep, err = backup.Prepare(d, other, nil)
	if err != nil {
		t.Fatal(err)
	}
	if a := prep.Profile.LANAuth; a == nil || a.Password != "" || !strings.Contains(strings.Join(prep.Issues, ","), "lan_auth") {
		t.Fatalf("restored elsewhere: %+v %v", a, prep.Issues)
	}
	// Such a profile builds, with loopback only and a warning.
	s.mu.Lock()
	_, res, cfg, err := s.build(prep.Profile)
	s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(cfg), "-lan-") || !strings.Contains(strings.Join(res.Warnings, "\n"), "password for devices on your network is missing") {
		t.Fatalf("missing password: LAN inbounds or no warning: %v", res.Warnings)
	}
	// A public file that carries a password anyway is refused.
	d.Profile.LANAuth.Password = "smuggled"
	if _, err := backup.Prepare(d, s.prof, nil); err == nil {
		t.Fatal("a public backup with a LAN password was accepted")
	}
}

// lanAuthAddrs leaves IPv6 out and gives nothing without allow_lan.
func TestLANAuthAddrs(t *testing.T) {
	s, _ := lanService(t)
	p := &profile.Profile{AllowLAN: true, LANAuth: &profile.ListenerUser{Username: "u", Password: "p"}}
	s.mu.Lock()
	defer s.mu.Unlock()
	if got := s.lanAuthAddrs(p); len(got) != 2 || got[0] != netip.MustParseAddr("192.0.2.5") {
		t.Fatalf("addrs %v", got)
	}
	p.AllowLAN = false
	if got := s.lanAuthAddrs(p); got != nil {
		t.Fatalf("without allow_lan: %v", got)
	}
}
