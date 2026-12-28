package daemon

import (
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/backup"
	"github.com/chenhg5/linker/internal/profile"
)

type backupCore struct {
	fakeCore
	failReload bool
}

func (c *backupCore) Select(string, string) error { return nil }
func (c *backupCore) Start(b []byte) error {
	if c.failReload {
		return errors.New("fixture reload failure")
	}
	return c.fakeCore.Start(b)
}
func newBackupService(t *testing.T) (*Service, *backupCore) {
	t.Helper()
	on := true
	c := &backupCore{fakeCore: fakeCore{on: &on}}
	s, err := New(Config{Home: t.TempDir(), Core: c, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	return s, c
}
func backupData(t *testing.T, s *Service) string {
	t.Helper()
	r, err := s.ExportBackup(api.BackupExportRequest{IncludeSecrets: true})
	if err != nil {
		t.Fatal(err)
	}
	return r.Data
}
func restorePreviewOf(t *testing.T, s *Service, data string) api.RestorePreview {
	t.Helper()
	v, err := s.PreviewRestore(api.RestorePreviewRequest{Data: data})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// A backup made by an older Linker may hold a DNS policy server with
// mihomo's ignored "#outbound" suffix. It restores as on start: the suffix
// is removed, the policy still resolves directly, and the preview says so
// without showing the address, its path or the suffix.
func TestRestoreLegacyDNSFragmentBackup(t *testing.T) {
	const legacy, direct = "https://1.1.1.1/fixture-legacy-doh-path#Proxy", "https://1.1.1.1/fixture-legacy-doh-path"
	s, _ := newBackupService(t)
	p := s.prof.Clone()
	p.DNS.Policy = []profile.DNSPolicy{{Match: "openai.com", Server: legacy}}
	d, err := backup.Export(p, nil, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	data, err := backup.Encode(d)
	if err != nil {
		t.Fatal(err)
	}
	prev := restorePreviewOf(t, s, string(data))
	if !prev.CanApply || len(prev.Issues) != 0 {
		t.Fatalf("legacy backup refused: %v", prev.Issues)
	}
	warned := false
	for _, w := range prev.Warnings {
		warned = warned || w == legacyDNSFragmentWarning
	}
	if !warned {
		t.Fatalf("no warning about the removed suffix: %q", prev.Warnings)
	}
	shown, _ := json.Marshal(prev)
	for _, secret := range []string{"fixture-legacy-doh-path", "#Proxy"} {
		if strings.Contains(string(shown), secret) {
			t.Fatalf("preview shows %q", secret)
		}
	}
	if _, err := s.RestoreBackup(api.RestoreRequest{PreviewID: prev.PreviewID}); err != nil {
		t.Fatal(err)
	}
	if len(s.prof.DNS.Policy) != 1 || s.prof.DNS.Policy[0].Server != direct || s.prof.DNS.Policy[0].Resolver != "" {
		t.Fatalf("restored policy %+v", s.prof.DNS.Policy)
	}
	if saved, _ := os.ReadFile(s.profilePath()); strings.Contains(string(saved), "#Proxy") || !strings.Contains(string(saved), direct) {
		t.Fatal("the restored profile still has the suffix, or lost the server")
	}
}

func points(t *testing.T, s *Service) api.BackupList {
	t.Helper()
	v, err := s.ListBackups()
	if err != nil {
		t.Fatal(err)
	}
	return v
}
func TestRestorePreviewApplyAndRollback(t *testing.T) {
	s, h := newBackupService(t)
	s.st.Selected = map[string]string{"Proxy": "DIRECT"}
	s.st.HelperCore = true
	s.st.Running = true
	s.st.ResumeSystemProxy = true
	original := s.prof.Mode
	data := backupData(t, s)
	// Change config, then preview the old file. A preview writes nothing.
	if _, err := s.SetMode(api.ModeRequest{Mode: "direct"}); err != nil {
		t.Fatal(err)
	}
	beforeProfile, _ := os.ReadFile(s.profilePath())
	beforeState, _ := os.ReadFile(s.statePath())
	beforePoints := len(points(t, s).Backups)
	v := restorePreviewOf(t, s, data)
	response, _ := json.Marshal(v)
	if strings.Contains(string(response), `"issues":null`) {
		t.Fatal("preview issues must be an array for clients")
	}
	if !v.CanApply || len(v.Changes) == 0 {
		t.Fatalf("preview unusable: %+v", v.Issues)
	}
	afterProfile, _ := os.ReadFile(s.profilePath())
	afterState, _ := os.ReadFile(s.statePath())
	if string(beforeProfile) != string(afterProfile) || string(beforeState) != string(afterState) || len(points(t, s).Backups) != beforePoints {
		t.Fatal("preview wrote configuration")
	}
	if _, err := s.RestoreBackup(api.RestoreRequest{PreviewID: v.PreviewID, DryRun: true}); err != nil {
		t.Fatal(err)
	}
	if s.prof.Mode != "direct" || len(points(t, s).Backups) != beforePoints {
		t.Fatal("dry run changed state")
	}
	result, err := s.RestoreBackup(api.RestoreRequest{PreviewID: v.PreviewID})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Applied || !result.Reloaded || result.BackupID == "" || s.prof.Mode != original || !h.Running() {
		t.Fatal("restore did not apply/reload")
	}
	if !s.st.HelperCore || !s.st.Running || !s.st.ResumeSystemProxy {
		t.Fatal("runtime/update state changed")
	}
	rollback, err := s.PreviewRestore(api.RestorePreviewRequest{BackupID: result.BackupID})
	if err != nil || !rollback.CanApply {
		t.Fatal("cannot preview rollback", err)
	}
	result, err = s.RestoreBackup(api.RestoreRequest{PreviewID: rollback.PreviewID})
	if err != nil || !result.Applied || s.prof.Mode != "direct" {
		t.Fatal("rollback failed", err)
	}
	if len(points(t, s).Backups) != beforePoints+2 {
		t.Fatal("rollback did not save its own recovery point")
	}
}
func TestRestoreRetainsActivationAndRejectsStalePreview(t *testing.T) {
	s, _ := newBackupService(t)
	data := backupData(t, s)
	d, _ := backup.Decode([]byte(data))
	d.Profile.TUN = true
	d.Profile.Mode = "direct"
	b, _ := backup.Encode(d)
	v := restorePreviewOf(t, s, string(b))
	if !v.CanApply {
		t.Fatal(v.Issues)
	}
	if s.restorePreviews[v.PreviewID].Profile.TUN != s.prof.TUN {
		t.Fatal("preview would enable enhanced mode")
	}
	s.st.Selected = map[string]string{"Proxy": "DIRECT"}
	if _, err := s.RestoreBackup(api.RestoreRequest{PreviewID: v.PreviewID}); err == nil {
		t.Fatal("changed selections did not invalidate preview")
	}
	v = restorePreviewOf(t, s, string(b))
	x := s.restorePreviews[v.PreviewID]
	x.Until = time.Now().Add(-time.Second)
	s.restorePreviews[v.PreviewID] = x
	if _, err := s.RestoreBackup(api.RestoreRequest{PreviewID: v.PreviewID}); err == nil {
		t.Fatal("expired preview accepted")
	}
	if _, err := s.RestoreBackup(api.RestoreRequest{PreviewID: "unknown"}); err == nil {
		t.Fatal("unreviewed restore accepted")
	}
}

const clashBackupFixture = `mode: direct
proxy-groups:
  - name: Proxy
    type: select
    proxies: [DIRECT]
rules:
  - MATCH,DIRECT
`

func TestAutomaticBackupTriggersAndFailedWrites(t *testing.T) {
	s, _ := newBackupService(t)
	if err := os.WriteFile(filepath.Join(s.home, "cache.db"), []byte("cache-fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ImportClash(api.ClashImport{YAML: clashBackupFixture, DryRun: true}); err != nil {
		t.Fatal(err)
	}
	if len(points(t, s).Backups) != 0 {
		t.Fatal("dry import backed up")
	}
	if _, err := s.ImportClash(api.ClashImport{YAML: clashBackupFixture}); err != nil {
		t.Fatal(err)
	}
	if len(points(t, s).Backups) != 1 {
		t.Fatal("Clash import lacked backup")
	}
	old := s.prof.Mode
	if _, err := s.ChangeProfileWithBackup(sum("test", "before rule batch"), false, func(p *profile.Profile) error {
		p.Rules = []string{"DOMAIN,one.test,DIRECT", "DOMAIN,two.test,REJECT", "MATCH,DIRECT"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(points(t, s).Backups) != 2 {
		t.Fatal("public batch entry lacked backup")
	}
	stored, err := s.backupStore().Read(points(t, s).Backups[0].ID)
	if err != nil || stored.Profile.Mode != old {
		t.Fatal("recovery did not precede mutation")
	}
	encoded, _ := backup.Encode(stored)
	if strings.Contains(string(encoded), "cache-fixture") {
		t.Fatal("cache included in backup")
	}
	// Invalid callback and identical update must not create points.
	n := len(points(t, s).Backups)
	s.ChangeProfileWithBackup(sum("test", "invalid"), false, func(*profile.Profile) error { return errors.New("invalid batch") })
	s.ChangeProfileWithBackup(sum("test", "unchanged"), false, func(*profile.Profile) error { return nil })
	if len(points(t, s).Backups) != n {
		t.Fatal("invalid/no-op operation backed up")
	}
	// A regular file at backups/ blocks a safe snapshot and therefore the change.
	other, _ := newBackupService(t)
	os.WriteFile(filepath.Join(other.home, "backups"), []byte("blocked"), 0600)
	before := other.rev
	if _, err := other.ImportClash(api.ClashImport{YAML: clashBackupFixture}); err == nil || other.rev != before {
		t.Fatal("configuration changed after backup write failed")
	}
}
func TestMissingCredentialsAndNoRuntimeStateInExport(t *testing.T) {
	s, _ := newBackupService(t)
	s.prof.Subscriptions = []profile.Subscription{{Name: "fixture-sub", URL: "https://fixture.invalid/private"}}
	out, err := s.ExportBackup(api.BackupExportRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.Data, "fixture.invalid") || strings.Contains(out.Data, "helper_core") {
		t.Fatal("public export exposed private/runtime state")
	}
	other, _ := newBackupService(t)
	v := restorePreviewOf(t, other, out.Data)
	if v.CanApply || len(v.Issues) == 0 || !strings.Contains(strings.Join(v.Issues, ","), "fixture-sub") {
		t.Fatal("missing subscription was not named")
	}
	if !strings.Contains(strings.Join(v.Warnings, " "), "Include credentials") {
		t.Fatal("no re-export guidance")
	}
}
func TestSelectionsPersistAndBackupReason(t *testing.T) {
	s, _ := newBackupService(t)
	s.prof.Groups[0].Proxies = []string{"DIRECT", "REJECT"}
	s.st.Selected = map[string]string{"Proxy": "REJECT"}
	data := backupData(t, s)
	s.st.Selected["Proxy"] = "DIRECT"
	v := restorePreviewOf(t, s, data)
	if !v.CanApply {
		t.Fatal(v.Issues)
	}
	r, err := s.RestoreBackup(api.RestoreRequest{PreviewID: v.PreviewID})
	if err != nil || !r.Applied {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(s.statePath())
	var st state
	json.Unmarshal(b, &st)
	if !maps.Equal(st.Selected, map[string]string{"Proxy": "REJECT"}) {
		t.Fatal("restored choices were not persisted")
	}
}

func TestRestoreReportsSavedButReloadFailed(t *testing.T) {
	s, c := newBackupService(t)
	data := backupData(t, s)
	d, _ := backup.Decode([]byte(data))
	d.Profile.Mode = "direct"
	b, _ := backup.Encode(d)
	v := restorePreviewOf(t, s, string(b))
	if !v.CanApply {
		t.Fatal(v.Issues)
	}
	c.failReload = true
	r, err := s.RestoreBackup(api.RestoreRequest{PreviewID: v.PreviewID})
	if err != nil || !r.Applied || r.Reloaded || r.ReloadError == "" || r.BackupID == "" || s.prof.Mode != "direct" {
		t.Fatal("partial application was not reported accurately")
	}
}

func TestRestoreValidatesSubscriptionsWithoutBackingUpCaches(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Write([]byte("socks5://127.0.0.1:12345#sub-node"))
	}))
	defer server.Close()
	s, _ := newBackupService(t)
	p := s.prof.Clone()
	p.Subscriptions = []profile.Subscription{{Name: "Fixture", URL: server.URL}}
	p.Groups = []profile.Group{{Name: "Proxy", Type: "select", Use: []string{"Fixture"}}}
	p.Rules = []string{"MATCH,Proxy"}
	doc, _ := backup.Export(p, map[string]string{"Proxy": "sub-node"}, nil, true)
	b, _ := backup.Encode(doc)
	v := restorePreviewOf(t, s, string(b))
	if !v.CanApply || requests.Load() != 1 {
		t.Fatal("could not validate a fresh-machine subscription restore", v.Issues)
	}
	if _, err := os.Stat(s.subPath("Fixture")); !os.IsNotExist(err) {
		t.Fatal("preview wrote subscription cache")
	}
	if len(points(t, s).Backups) != 0 || len(s.prof.Subscriptions) != 0 {
		t.Fatal("preview changed configuration")
	}
	result, err := s.RestoreBackup(api.RestoreRequest{PreviewID: v.PreviewID})
	if err != nil || !result.Applied {
		t.Fatal("subscription restore failed", err)
	}
	if _, err := os.Stat(s.subPath("Fixture")); err != nil {
		t.Fatal("confirmed restore did not save rebuilt subscription cache")
	}
	old, err := s.backupStore().Read(result.BackupID)
	if err != nil || len(old.Profile.Subscriptions) != 0 {
		t.Fatal("recovery point was not the previous config")
	}
}

// This proxy records calls only; it never touches the operating system.
type restoreProxy struct {
	nopProxy
	enabled  []int
	disabled int
}

func (p *restoreProxy) Enable(_ string, port int) error {
	p.enabled = append(p.enabled, port)
	return nil
}
func (p *restoreProxy) Disable() error { p.disabled++; return nil }
func TestRestorePreservesCoreAndProxySwitches(t *testing.T) {
	for _, running := range []bool{false, true} {
		for _, enabled := range []bool{false, true} {
			s, c := newBackupService(t)
			*c.on = running
			sys := &restoreProxy{}
			s.sys = sys
			s.st.SystemProxy = enabled
			d, err := backup.Decode([]byte(backupData(t, s)))
			if err != nil {
				t.Fatal(err)
			}
			d.Profile.Listen = "127.0.0.1:27895"
			d.Profile.Mode = "direct"
			b, _ := backup.Encode(d)
			preview := restorePreviewOf(t, s, string(b))
			if !preview.CanApply {
				t.Fatal(preview.Issues)
			}
			result, err := s.RestoreBackup(api.RestoreRequest{PreviewID: preview.PreviewID})
			if err != nil || !result.Applied || result.Reloaded != running || c.Running() != running || s.st.SystemProxy != enabled {
				t.Fatal("restore changed activation switches", err)
			}
			if sys.disabled != 0 || (!enabled && len(sys.enabled) != 0) || (enabled && (len(sys.enabled) != 1 || sys.enabled[0] != 27895)) {
				t.Fatal("restore did not preserve/update the existing proxy switch")
			}
		}
	}
}
func TestRestoreStateWriteFailureKeepsConfigurationAndRecoveryPoint(t *testing.T) {
	s, _ := newBackupService(t)
	d, _ := backup.Decode([]byte(backupData(t, s)))
	d.Profile.Mode = "direct"
	b, _ := backup.Encode(d)
	preview := restorePreviewOf(t, s, string(b))
	if !preview.CanApply {
		t.Fatal(preview.Issues)
	}
	before := s.rev
	beforePoints := len(points(t, s).Backups)
	os.Remove(s.statePath())
	if err := os.Mkdir(s.statePath(), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RestoreBackup(api.RestoreRequest{PreviewID: preview.PreviewID}); err == nil {
		t.Fatal("state write failure was ignored")
	}
	if s.rev != before || len(points(t, s).Backups) != beforePoints+1 {
		t.Fatal("state failure replaced profile or lost the recovery point")
	}
}

func TestSingleRuleEditsDoNotConsumeRecoveryHistory(t *testing.T) {
	s, _ := newBackupService(t)
	for _, line := range []string{"DOMAIN,a.test,DIRECT", "DOMAIN,b.test,DIRECT", "DOMAIN,c.test,DIRECT"} {
		if _, err := s.AddRule(api.RuleAdd{Rule: line, Position: 0}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.MoveRule(api.RuleMove{From: 0, To: 2}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateRule(api.RuleUpdate{Index: 0, Rule: "DOMAIN,b.test,REJECT"}); err != nil {
		t.Fatal(err)
	}
	index := 0
	if _, err := s.RemoveRule(api.RuleRemove{Index: &index}); err != nil {
		t.Fatal(err)
	}
	if len(points(t, s).Backups) != 0 {
		t.Fatal("single rule edits consumed recovery history")
	}
	// The fallback still detects an actual batch at the shared apply boundary.
	p := s.prof.Clone()
	p.Rules = append([]string{"DOMAIN,d.test,DIRECT", "DOMAIN,e.test,DIRECT"}, p.Rules...)
	s.mu.Lock()
	_, err := s.apply(p, false, sum("test", "batch fixture"))
	s.mu.Unlock()
	if err != nil || len(points(t, s).Backups) != 1 {
		t.Fatal("batch lacked recovery point", err)
	}
	// Explicit batch intent can request a snapshot even for one resulting edit.
	_, err = s.ChangeProfileWithBackup(sum("test", "before rule batch"), false, func(p *profile.Profile) error {
		p.Rules = append([]string{"DOMAIN,f.test,DIRECT"}, p.Rules...)
		return nil
	})
	if err != nil || len(points(t, s).Backups) != 2 {
		t.Fatal("explicit batch lacked recovery point", err)
	}
}

// A backup whose saved choices name the Auto group (from when it was a
// speed-picked select group, or written next to the smart one) previews
// and restores: the choice is dropped, not refused. An older backup's
// Auto group comes back as a smart group, as on start.
func TestRestorePreviewWithAutoGroup(t *testing.T) {
	for _, shape := range []string{
		"{name: Auto, type: select, include_all: true, pick: speed}", // an older Linker's
		"{name: Auto, type: url-test, include_all: true}",            // older still
		"{name: Auto, type: smart, include_all: true}",               // this Linker's
	} {
		t.Run(shape, func(t *testing.T) {
			s, _ := newBackupService(t)
			p, err := profile.Parse([]byte(`mode: rule
proxies:
  - {name: Tokyo, type: socks, server: 10.0.0.1, port: 1080}
  - {name: Osaka, type: socks, server: 10.0.0.2, port: 1080}
groups:
  - {name: Proxy, type: select, proxies: [Auto, Tokyo, Osaka]}
  - ` + shape + `
rules:
  - MATCH,Proxy
`))
			if err != nil {
				t.Fatal(err)
			}
			d, err := backup.Export(p, map[string]string{"Proxy": "Auto", "Auto": "Osaka"}, nil, true)
			if err != nil {
				t.Fatal(err)
			}
			b, err := backup.Encode(d)
			if err != nil {
				t.Fatal(err)
			}
			v := restorePreviewOf(t, s, string(b))
			if !v.CanApply {
				t.Fatalf("preview: issues %v, warnings %v", v.Issues, v.Warnings)
			}
			if _, err := s.RestoreBackup(api.RestoreRequest{PreviewID: v.PreviewID}); err != nil {
				t.Fatal(err)
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			for _, g := range s.prof.Groups {
				if g.Name == "Auto" && g.Type != profile.GroupSmart {
					t.Fatalf("Auto restored as %+v", g)
				}
			}
			if _, ok := s.st.Selected["Auto"]; ok || s.st.Selected["Proxy"] != "Auto" {
				t.Fatalf("selections: %v", s.st.Selected)
			}
			// Exporting again leaves the choice out.
			if sel := s.personalSelectionsLocked(); sel["Auto"] != "" {
				t.Fatalf("exported %v", sel)
			}
		})
	}
}

// A choice saved for Auto before it became a smart group is dropped when
// Linker starts.
func TestStartDropsChoicesForAutoGroups(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(home+"/profile.yaml", []byte("mode: rule\nproxies:\n  - {name: Tokyo, type: socks, server: 10.0.0.1, port: 1080}\ngroups:\n  - {name: Proxy, type: select, proxies: [Auto, Tokyo]}\n  - {name: Auto, type: select, include_all: true, pick: speed}\nrules:\n  - MATCH,Proxy\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(home+"/state.json", []byte(`{"selected": {"Proxy": "Auto", "Auto": "Tokyo"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	on := false
	s, err := New(Config{Home: home, Core: fakeCore{on: &on}, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.st.Selected["Auto"]; ok || s.st.Selected["Proxy"] != "Auto" {
		t.Fatalf("selections: %v", s.st.Selected)
	}
}

// A checkpoint keeps the change that comes next, as a code the apps know
// with that code's values, and never cuts a character in half.
func TestCheckpointKeepsTheNextChange(t *testing.T) {
	s, _ := newBackupService(t)
	saved, err := s.Checkpoint(api.Checkpoint{
		Reason:     "x" + strings.Repeat("线", 100),
		ChangeCode: api.SumRuleAdded,
		ChangeArgs: map[string]string{"rule": "MATCH,DIRECT", "pos": "0", api.SumArgUntil: "2026-12-24T00:00:00Z", "other": "x"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := "x" + strings.Repeat("线", 66); saved.Reason != want {
		t.Errorf("reason %q", saved.Reason)
	}
	unknown, err := s.Checkpoint(api.Checkpoint{Reason: "mine", ChangeCode: "no.such", ChangeArgs: map[string]string{"a": "b"}})
	if err != nil {
		t.Fatal(err)
	}
	list, err := s.backupStore().List()
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range list {
		switch b.ID {
		case saved.ID:
			if b.ChangeCode != api.SumRuleAdded || !maps.Equal(b.ChangeArgs, map[string]string{"rule": "MATCH,DIRECT", "pos": "0", api.SumArgUntil: "2026-12-24T00:00:00Z"}) {
				t.Errorf("next change: %q %v", b.ChangeCode, b.ChangeArgs)
			}
		case unknown.ID:
			if b.Reason != "mine" || b.ChangeCode != "" || b.ChangeArgs != nil {
				t.Errorf("unknown code kept: %+v", b)
			}
		}
	}
	if len(list) != 2 {
		t.Errorf("%d points", len(list))
	}
}

// A point Linker saves itself before a change keeps that change's code, so
// apps can name it in their language.
func TestRecoveryPointsNameTheirChange(t *testing.T) {
	s, _ := newBackupService(t)
	ch, err := s.ChangeProfileWithBackup(sum(api.SumListenerSet, "listener %s set on %s", "name", "work", "listen", "127.0.0.1:7920"), false, func(p *profile.Profile) error {
		p.Mode = "direct"
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	list, err := s.backupStore().List()
	if err != nil || len(list) != 1 || list[0].ID != ch.BackupID {
		t.Fatalf("points: %+v, %v", list, err)
	}
	b := list[0]
	if b.Reason != "listener work set on 127.0.0.1:7920" || b.ChangeCode != api.SumListenerSet || !maps.Equal(b.ChangeArgs, map[string]string{"name": "work", "listen": "127.0.0.1:7920"}) {
		t.Errorf("point: %+v", b)
	}
}
