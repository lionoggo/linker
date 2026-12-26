package daemon

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/appblock"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/profile"
)

// fakeFirewall is the operating system's side, in memory.
type fakeFirewall struct {
	mu        sync.Mutex
	exes      []string
	applies   int
	err       error // the next Apply's
	readErr   error // Applied's
	permitted []string
	iface     string
}

func (f *fakeFirewall) Apply(exes []string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.err; err != nil {
		f.err = nil
		return nil, err
	}
	f.applies++
	f.exes = slices.Clone(exes)
	return nil, nil
}

func (f *fakeFirewall) Applied() ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.readErr != nil {
		return nil, f.readErr
	}
	return slices.Clone(f.exes), nil
}

func (f *fakeFirewall) Clear() error { _, err := f.Apply(nil); return err }

type fakePermit struct{ f *fakeFirewall }

func (p fakePermit) Close() error {
	p.f.mu.Lock()
	defer p.f.mu.Unlock()
	p.f.permitted, p.f.iface = nil, ""
	return nil
}

func (f *fakeFirewall) PermitTUN(exes []string, iface string) (io.Closer, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.permitted, f.iface = slices.Clone(exes), iface
	return fakePermit{f}, nil
}

func (f *fakeFirewall) blocked() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.exes)
}

const (
	discordExe = `C:\Users\a\AppData\Local\Discord\app-1.0.9\Discord.exe`
	discordDir = `C:\Users\a\AppData\Local\Discord`
	linkerExe  = `C:\Users\a\AppData\Local\Programs\Linker\Linker.exe`
)

func newAppBlockService(t *testing.T) (*Service, *fakeFirewall, *map[string][]string, *bool) {
	t.Helper()
	fw := &fakeFirewall{}
	on := false
	s, err := New(Config{Home: t.TempDir(), Core: fakeCore{on: &on}, SystemProxy: nopProxy{}, AppBlock: fw, AppExe: linkerExe})
	if err != nil {
		t.Fatal(err)
	}
	folders := map[string][]string{discordDir: {`C:\Users\a\AppData\Local\Discord\Update.exe`, discordExe}}
	s.abScan = func(folder string) ([]string, error) {
		if x, ok := folders[folder]; ok {
			return slices.Clone(x), nil
		}
		return nil, os.ErrNotExist
	}
	// The paths are Windows paths that exist nowhere: what the scan lists exists.
	s.abExists = func(p string) bool {
		for _, x := range folders[discordDir] {
			if x == p {
				return true
			}
		}
		return p == discordExe
	}
	silent := false
	s.abSilent = func() bool { return silent }
	now := time.Now()
	s.apps.observe([]core.Connection{
		{Process: discordExe, Host: "discord.com", Chain: []string{"Proxy", "hk"}},
		{Process: `C:\Program Files\Tool\tool.exe`, Host: "example.com", Chain: []string{"DIRECT"}},
		{Process: linkerExe, Host: "github.com", Chain: []string{"DIRECT"}},
	}, now)
	return s, fw, &folders, &silent
}

// appNamed finds an app by name or by its executable's file name (the
// names Linker gives Windows paths differ on other systems).
func appNamed(s *Service, name string) api.AppInfo {
	for _, a := range s.Apps().Apps {
		base := strings.TrimSuffix(a.Path[strings.LastIndexAny(a.Path, `/\`)+1:], ".exe")
		if strings.EqualFold(a.Name, name) || strings.EqualFold(base, name) {
			return a
		}
	}
	return api.AppInfo{}
}

func TestAppBlock(t *testing.T) {
	s, fw, folders, silent := newAppBlockService(t)
	discord := appNamed(s, "Discord").Name
	if discord == "" {
		t.Fatalf("apps: %+v", s.Apps().Apps)
	}

	// A dry run lists what would be blocked and changes nothing.
	ch, err := s.BlockApp(api.AppBlockRequest{Name: discord, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(ch.Programs) != 2 || len(fw.blocked()) != 0 || len(s.prof.AppBlock) != 0 {
		t.Fatalf("dry run: %+v, firewall %q, profile %+v", ch, fw.blocked(), s.prof.AppBlock)
	}

	// On: the firewall covers the app's folder, the profile lists it, the
	// Apps page marks it.
	if ch, err = s.BlockApp(api.AppBlockRequest{Name: discord}); err != nil {
		t.Fatal(err)
	}
	if !ch.Applied || ch.SummaryCode != api.SumAppBlock || len(fw.blocked()) != 2 {
		t.Fatalf("block: %+v, firewall %q", ch, fw.blocked())
	}
	if len(s.prof.AppBlock) != 1 || s.prof.AppBlock[0].Path != discordExe || !appNamed(s, discord).Blocked {
		t.Fatalf("profile %+v, app %+v", s.prof.AppBlock, appNamed(s, discord))
	}
	st := s.AppBlockStatus()
	if !st.Supported || !st.InSync || st.Programs != 2 || !st.NeedsAdmin || len(st.Apps) != 1 || st.Apps[0].Folder != discordDir || st.Apps[0].Programs != 2 {
		t.Fatalf("status %+v", st)
	}
	// Twice is no change, and no second prompt.
	if ch, _ := s.BlockApp(api.AppBlockRequest{Name: discord}); ch.Changed || fw.applies != 1 {
		t.Fatalf("again: %+v, applies %d", ch, fw.applies)
	}

	// (b) A blocked app can't go direct.
	if _, err := s.RouteApp(api.AppRoute{Name: discord, Via: "direct"}); err == nil || !strings.Contains(err.Error(), "can't go direct") {
		t.Fatalf("route direct: %v", err)
	}
	if _, err := s.RouteApp(api.AppRoute{Name: discord, Via: "follow"}); err != nil {
		t.Fatalf("route follow: %v", err)
	}
	// ... nor can a Direct app be blocked, nor Linker itself.
	tool := appNamed(s, "tool").Name
	if _, err := s.RouteApp(api.AppRoute{Name: tool, Via: "direct"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.BlockApp(api.AppBlockRequest{Name: tool}); err == nil || !strings.Contains(err.Error(), "Direct") {
		t.Fatalf("block a Direct app: %v", err)
	}
	if !appNamed(s, "Linker").Self || appNamed(s, discord).Self || s.Status().AppsBlocked != 1 {
		t.Fatalf("self %+v, status apps_blocked %d", appNamed(s, "Linker"), s.Status().AppsBlocked)
	}
	if _, err := s.BlockApp(api.AppBlockRequest{Name: appNamed(s, "Linker").Name}); err == nil || !strings.Contains(err.Error(), "Linker itself") {
		t.Fatalf("block Linker: %v", err)
	}

	// An update adds a version folder: not elevated, the app is stale
	// until the person confirms (sync).
	(*folders)[discordDir] = append((*folders)[discordDir], `C:\Users\a\AppData\Local\Discord\app-1.0.10\Discord.exe`)
	s.rescanAppBlock()
	if st := s.AppBlockStatus(); st.InSync || len(st.Stale) != 1 || st.Stale[0] != discord {
		t.Fatalf("after update: %+v", st)
	}
	if _, err := s.SyncAppBlock(api.AppBlockSync{}); err != nil {
		t.Fatal(err)
	}
	if st := s.AppBlockStatus(); !st.InSync || st.Programs != 3 || len(fw.blocked()) != 3 {
		t.Fatalf("after sync: %+v, firewall %q", st, fw.blocked())
	}
	// Elevated, Linker follows the folder by itself.
	*silent = true
	(*folders)[discordDir] = (*folders)[discordDir][1:]
	s.rescanAppBlock()
	if st := s.AppBlockStatus(); !st.InSync || len(fw.blocked()) != 2 || st.NeedsAdmin {
		t.Fatalf("silent rescan: %+v, firewall %q", st, fw.blocked())
	}

	// A dismissed prompt changes nothing.
	fw.err = ErrElevationCancelled
	if _, err := s.BlockApp(api.AppBlockRequest{Name: discord, Off: true}); err == nil || !strings.Contains(err.Error(), "administrator") {
		t.Fatalf("cancelled: %v", err)
	}
	if len(s.prof.AppBlock) != 1 || len(fw.blocked()) != 2 {
		t.Fatalf("cancelled changed something: %+v %q", s.prof.AppBlock, fw.blocked())
	}

	// Off: the filters go, and the app may go direct again.
	if ch, err = s.BlockApp(api.AppBlockRequest{Name: discord, Off: true}); err != nil || ch.SummaryCode != api.SumAppUnblock {
		t.Fatalf("unblock: %+v %v", ch, err)
	}
	if len(s.prof.AppBlock) != 0 || len(fw.blocked()) != 0 || appNamed(s, discord).Blocked {
		t.Fatalf("after unblock: %+v %q", s.prof.AppBlock, fw.blocked())
	}
	if _, err := s.RouteApp(api.AppRoute{Name: discord, Via: "direct"}); err != nil {
		t.Fatal(err)
	}
}

// Filters no listed app asks for (a profile reset) are leftovers that
// clear removes; a blocked app that never reached Linker is still listed.
func TestAppBlockLeftoversAndClear(t *testing.T) {
	s, fw, _, _ := newAppBlockService(t)
	fw.exes = []string{`C:\Old\old.exe`}
	s.rescanAppBlock()
	if st := s.AppBlockStatus(); st.Leftover != 1 || st.InSync {
		t.Fatalf("leftovers: %+v", st)
	}
	if _, err := s.ClearAppBlock(api.AppBlockSync{}); err != nil {
		t.Fatal(err)
	}
	if st := s.AppBlockStatus(); st.Leftover != 0 || !st.InSync || len(fw.blocked()) != 0 {
		t.Fatalf("after clear: %+v", st)
	}

	// Blocked by hand in the profile, never seen: still on the Apps page.
	p := s.prof.Clone()
	p.AppBlock = append(p.AppBlock, appBlockEntry("Telegram", `C:\Program Files\Telegram Desktop\Telegram.exe`))
	if _, err := s.apply(p, false, sum(api.SumAppBlock, "x", "app", "Telegram")); err != nil {
		t.Fatal(err)
	}
	if a := appNamed(s, "Telegram"); !a.Blocked || a.Path == "" {
		t.Fatalf("unseen blocked app: %+v", a)
	}
}

// Without administrator rights to read the filters, Linker goes by what
// it last set.
func TestAppBlockReadsItsRecord(t *testing.T) {
	s, fw, _, _ := newAppBlockService(t)
	if _, err := s.BlockApp(api.AppBlockRequest{Name: appNamed(s, "Discord").Name}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.home, appBlockFile)); err != nil {
		t.Fatal(err)
	}
	s.ab.known = false
	fw.readErr = appblock.ErrAccess
	s.rescanAppBlock()
	if st := s.AppBlockStatus(); !st.InSync || st.Programs != 2 {
		t.Fatalf("status from the record: %+v", st)
	}
}

// In enhanced mode the blocked programs are let through the TUN; when the
// core stops, the permit goes.
func TestAppBlockTUNPermit(t *testing.T) {
	s, fw, _, _ := newAppBlockService(t)
	s.abPermitIface = "test0"
	if _, err := s.BlockApp(api.AppBlockRequest{Name: appNamed(s, "Discord").Name}); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.prof.TUN = true
	if err := s.core.Start(nil); err != nil {
		t.Fatal(err)
	}
	s.refreshAppBlockPermitLocked()
	s.mu.Unlock()
	if len(fw.permitted) != 2 || fw.iface != "test0" || !s.AppBlockStatus().TUNPermit {
		t.Fatalf("permit: %q on %q", fw.permitted, fw.iface)
	}
	s.mu.Lock()
	if _, _, err := s.stopCoreLocked(); err != nil {
		t.Fatal(err)
	}
	s.mu.Unlock()
	if len(fw.permitted) != 0 || s.AppBlockStatus().TUNPermit {
		t.Fatalf("permit kept after stop: %q", fw.permitted)
	}
}

func TestAppBlockUnsupported(t *testing.T) {
	on := false
	s, err := New(Config{Home: t.TempDir(), Core: fakeCore{on: &on}, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	if appblock.Supported() {
		t.Skip("this system can block apps")
	}
	var e *api.Error
	if _, err := s.BlockApp(api.AppBlockRequest{Name: "x"}); !errors.As(err, &e) || e.Code != api.CodeUnsupported {
		t.Fatalf("err = %v", err)
	}
	if st := s.AppBlockStatus(); st.Supported {
		t.Fatalf("status %+v", st)
	}
}

func appBlockEntry(name, path string) profile.AppBlock {
	return profile.AppBlock{Name: name, Path: path}
}
