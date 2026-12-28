package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/migration"
	"github.com/chenhg5/linker/internal/profile"
)

// localService is a service whose profile has settings of this computer
// that differ from the defaults, so an import that resets them shows.
func localService(t *testing.T) *Service {
	t.Helper()
	s, _ := newBackupService(t)
	p := s.prof.Clone()
	p.Mode = profile.ModeDirect
	p.TestURL = "http://127.0.0.1:18080/local"
	p.AllowLAN = true
	p.BrowserListen = "127.0.0.1:17901"
	p.DNS.Direct = []string{"223.5.5.5"}
	p.DNS.Hosts = map[string]profile.HostValue{"router.test": {"192.168.1.1"}}
	p.Nicknames = map[string]string{"Old": "Old line"}
	if _, err := s.ChangeProfileWithBackup(sum(api.SumProfileReplaced, "test setup"), false, func(cur *profile.Profile) error {
		*cur = *p
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return s
}

func settingKeys(v []profile.LocalSetting) (keys, overridden []string) {
	for _, s := range v {
		keys = append(keys, s.Key)
		if s.Overridden {
			overridden = append(overridden, s.Key)
		}
	}
	return keys, overridden
}

// keptLocal fails unless every setting of this computer still has the
// value localService gave it, except those in except.
func keptLocal(t *testing.T, s *Service, except ...string) {
	t.Helper()
	p := s.prof
	check := func(key string, ok bool) {
		if !slices.Contains(except, key) && !ok {
			t.Errorf("import changed %s", key)
		}
	}
	check("mode", p.Mode == profile.ModeDirect)
	check("test_url", p.TestURL == "http://127.0.0.1:18080/local")
	check("allow_lan", p.AllowLAN)
	check("browser_listen", p.BrowserListen == "127.0.0.1:17901")
	check("dns.direct", slices.Equal(p.DNS.Direct, []string{"223.5.5.5"}))
	check("dns.hosts", len(p.DNS.Hosts) == 1 && p.DNS.Hosts["router.test"] != nil)
	check("dns.policy", len(p.DNS.Policy) == 0)
	check("nicknames", p.Nicknames["Old"] == "Old line")
}

const clashWithLocal = `mode: global
proxies: [{name: A, type: http, server: 192.0.2.1, port: 8080}]
proxy-groups: [{name: Main, type: select, proxies: [A]}]
rules: ["MATCH,Main"]
hosts: {nas.test: 10.0.0.2, printer.test: 10.0.0.3}
dns:
  nameserver-policy: {"+.corp.test": 10.0.0.53}
`

func TestImportClashKeepsLocalSettings(t *testing.T) {
	s := localService(t)
	pre, err := s.ImportClash(api.ClashImport{YAML: clashWithLocal, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	keys, over := settingKeys(pre.Settings)
	if strings.Join(keys, ",") != "mode,dns.hosts,dns.policy" || len(over) != 0 {
		t.Fatalf("settings = %v overridden %v", keys, over)
	}
	if pre.Settings[0].Current != "direct" || pre.Settings[0].Imported != "global" || pre.Settings[1].Current != "1" || pre.Settings[1].Imported != "2" {
		t.Fatalf("setting values = %+v", pre.Settings)
	}
	if _, err := s.ImportClash(api.ClashImport{YAML: clashWithLocal}); err != nil {
		t.Fatal(err)
	}
	keptLocal(t, s)
	if len(s.prof.Proxies) != 1 || s.prof.Groups[0].Name != "Main" {
		t.Fatal("nodes and groups were not replaced")
	}
	res, err := s.ImportClash(api.ClashImport{YAML: clashWithLocal, Override: []string{"mode", "dns.hosts"}})
	if err != nil {
		t.Fatal(err)
	}
	keptLocal(t, s, "mode", "dns.hosts")
	if s.prof.Mode != profile.ModeGlobal || len(s.prof.DNS.Hosts) != 2 || s.prof.DNS.Hosts["router.test"] != nil {
		t.Fatalf("overrides not applied: mode %s hosts %v", s.prof.Mode, s.prof.DNS.Hosts)
	}
	if _, over := settingKeys(res.Settings); strings.Join(over, ",") != "mode,dns.hosts" {
		t.Fatalf("overridden = %v", over)
	}
}

func TestImportClashWithoutLocalSettingsListsNone(t *testing.T) {
	s := localService(t)
	res, err := s.ImportClash(api.ClashImport{YAML: "proxies: [{name: A, type: http, server: 192.0.2.1, port: 8080}]\nproxy-groups: [{name: Main, type: select, proxies: [A]}]\nrules: [\"MATCH,Main\"]\n"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Settings) != 0 {
		t.Fatalf("settings = %+v", res.Settings)
	}
	keptLocal(t, s)
}

func TestImportSurgeKeepsLocalSettings(t *testing.T) {
	s := localService(t)
	conf := "[General]\ndns-server = 119.29.29.29, 223.5.5.5\nproxy-test-url = http://user:secret@probe.test/204?token=hidden\n" +
		"[Proxy]\nA = http, 192.0.2.1, 8080\n[Rule]\nFINAL,A\n[Host]\nnas.test = 10.0.0.2\n"
	pre, err := s.ImportSurge(api.SurgeImport{Conf: conf, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	keys, _ := settingKeys(pre.Settings)
	if strings.Join(keys, ",") != "test_url,dns.direct,dns.hosts" {
		t.Fatalf("settings = %v", keys)
	}
	data, _ := json.Marshal(pre)
	if strings.Contains(string(data), "secret") || strings.Contains(string(data), "hidden") {
		t.Fatal("result shows user info or query of an imported URL")
	}
	if pre.Settings[0].Imported != "http://probe.test/204" || pre.Settings[1].Imported != "119.29.29.29, 223.5.5.5" {
		t.Fatalf("shown values = %+v", pre.Settings)
	}
	if _, err := s.ImportSurge(api.SurgeImport{Conf: conf}); err != nil {
		t.Fatal(err)
	}
	keptLocal(t, s)
	if _, err := s.ImportSurge(api.SurgeImport{Conf: conf, Override: []string{"test_url", "dns.direct"}}); err != nil {
		t.Fatal(err)
	}
	keptLocal(t, s, "test_url", "dns.direct")
	if s.prof.TestURL != "http://user:secret@probe.test/204?token=hidden" || strings.Join(s.prof.DNS.Direct, ",") != "119.29.29.29,223.5.5.5" {
		t.Fatalf("overrides not applied: %s %v", s.prof.TestURL, s.prof.DNS.Direct)
	}
}

func TestImportRejectsUnknownOverride(t *testing.T) {
	s := localService(t)
	rev := s.rev
	if _, err := s.ImportClash(api.ClashImport{YAML: clashWithLocal, Override: []string{"listen"}}); err == nil || !strings.Contains(err.Error(), "listen") {
		t.Fatalf("err = %v", err)
	}
	if _, err := s.ImportSurge(api.SurgeImport{Conf: "[Proxy]\nA = http, 192.0.2.1, 8080\n", Override: []string{"allow_lan"}}); err == nil {
		t.Fatal("unknown Surge override accepted")
	}
	if s.rev != rev {
		t.Fatal("rejected import changed the profile")
	}
}

func TestMigrationKeepsLocalSettingsUnlessOverridden(t *testing.T) {
	s := localService(t)
	home := t.TempDir()
	path := filepath.Join(home, ".config", "clash", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(clashWithLocal), 0o600); err != nil {
		t.Fatal(err)
	}
	s.migration.sources = migration.New(migration.Options{Home: home, Platform: "darwin"})
	id := s.DetectProfiles().Profiles[0].ID
	pre, err := s.MigrateProfile(api.ProfileMigration{ID: id, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if keys, _ := settingKeys(pre.Settings); strings.Join(keys, ",") != "mode,dns.hosts,dns.policy" {
		t.Fatalf("preview settings = %v", keys)
	}
	if _, err := s.MigrateProfile(api.ProfileMigration{ID: id, PreviewID: pre.PreviewID, Override: []string{"dns.policy"}}); err != nil {
		t.Fatal(err)
	}
	keptLocal(t, s, "dns.policy")
	if len(s.prof.DNS.Policy) != 1 {
		t.Fatalf("dns.policy override not applied: %v", s.prof.DNS.Policy)
	}
	if _, err := s.MigrateProfile(api.ProfileMigration{ID: id, DryRun: true, Override: []string{"port"}}); err == nil {
		t.Fatal("unknown migration override accepted")
	}
}

// An import replaces lines, groups and rules, never this computer's place
// in its tailnet: no other app's configuration has one.
func TestImportKeepsTailnet(t *testing.T) {
	for name, load := range map[string]func(*Service) error{
		"clash": func(s *Service) error { _, err := s.ImportClash(api.ClashImport{YAML: clashWithLocal}); return err },
		"surge": func(s *Service) error {
			_, err := s.ImportSurge(api.SurgeImport{Conf: "[Proxy]\nExample = http, 192.0.2.1, 8080\n[Rule]\nFINAL,Example\n"})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			s := localService(t)
			s.prof.Tailscale = &profile.Tailscale{Name: "Tailnet", Hostname: "fixture", AcceptRoutes: true}
			if err := load(s); err != nil {
				t.Fatal(err)
			}
			if ts := s.prof.Tailscale; ts == nil || ts.Hostname != "fixture" || !ts.AcceptRoutes {
				t.Fatalf("tailscale after the import: %+v", ts)
			}
			if len(s.prof.Proxies) != 1 {
				t.Fatal("the lines were not replaced")
			}
		})
	}
}
