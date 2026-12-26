package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/appblock"
	"github.com/chenhg5/linker/internal/elevation"
	"github.com/chenhg5/linker/internal/profile"
)

// Block when Linker is off (docs/app-block.md): apps in the profile's
// app_block get no network unless Linker carries their traffic. The
// operating system keeps the block (appblock.Firewall), also while Linker
// is not running; Linker keeps it matching the apps' folders and, in
// enhanced mode, lets the apps through its TUN.

// tunInterfaceName is the TUN interface's name on Windows, where the
// daemon finds it by name (LAN gateway forwarding, the app block's TUN
// permit).
const tunInterfaceName = lanGatewayTUNName

// appBlockRescan is how often the apps' folders are looked at again for
// programs an update added or removed.
const appBlockRescan = 2 * time.Minute

// ErrElevationCancelled is what a Firewall returns when the person
// dismissed the administrator prompt (UAC).
var ErrElevationCancelled = errors.New("administrator rights were not given")

type appBlockRun struct {
	// mu serializes changes to the filters. It is never held together
	// with s.mu while a change waits (an administrator prompt can take
	// minutes).
	mu sync.Mutex

	// Guarded by s.mu:
	applied  []string // the executables the filters cover, as last read or set
	known    bool     // applied was read (or set) at least once
	scanned  []appblock.Target
	problems map[string]error
	stale    []string // apps whose programs changed since the filters were set
	permit   io.Closer
	lastErr  string
}

// appBlockOn reports whether this daemon can block apps.
func (s *Service) appBlockOn() bool { return s.abFW != nil }

// appBlockSilent reports whether a change to the filters needs no prompt.
func (s *Service) appBlockSilent() bool {
	if s.abSilent != nil {
		return s.abSilent()
	}
	return elevation.IsElevated()
}

func toBlockApps(list []profile.AppBlock) []appblock.App {
	out := make([]appblock.App, len(list))
	for i, b := range list {
		out[i] = appblock.App{Name: b.Name, Path: b.Path}
	}
	return out
}

// appBlockScan lists the executables list's blocks cover (disk reads;
// without s.mu).
func (s *Service) appBlockScan(list []profile.AppBlock) ([]appblock.Target, map[string]error) {
	scan := s.abScan
	if scan == nil {
		scan = appblock.ScanDir
	}
	targets, problems := appblock.Targets(toBlockApps(list), s.appExe, scan)
	// The marked executable is listed even when it is gone (an update
	// removed its version folder); Windows can't filter a program that
	// isn't there, so it would look out of date for ever.
	exists := s.abExists
	if exists == nil {
		exists = func(p string) bool { _, err := os.Stat(p); return err == nil }
	}
	targets = slices.DeleteFunc(targets, func(t appblock.Target) bool { return !exists(t.Exe) })
	return targets, problems
}

// firewallError turns a Firewall error into an API error.
func firewallError(err error) error {
	switch {
	case errors.Is(err, ErrElevationCancelled):
		return actFirst(errorf(api.CodeInvalid, "allow the administrator prompt when Windows asks", "Windows did not get administrator rights, so nothing changed"))
	case errors.Is(err, appblock.ErrAccess):
		return actFirst(errorf(api.CodeInvalid, "use the Linker app, or run the daemon as administrator", "changing the app block needs administrator rights"))
	case errors.Is(err, appblock.ErrUnsupported):
		return errorf(api.CodeUnsupported, "", "%v", err)
	}
	return errorf(api.CodeInternal, "", "app block: %v", err)
}

// setFilters makes the filters cover targets (an administrator prompt
// when needed). Callers hold s.ab.mu, not s.mu.
func (s *Service) setFilters(targets []appblock.Target) ([]string, error) {
	exes := appblock.Exes(targets)
	missing, err := s.abFW.Apply(exes)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		s.ab.lastErr = err.Error()
		return nil, err
	}
	kept := slices.DeleteFunc(slices.Clone(exes), func(x string) bool {
		return slices.ContainsFunc(missing, func(m string) bool { return strings.EqualFold(m, x) })
	})
	s.ab.applied, s.ab.known, s.ab.lastErr, s.ab.stale = kept, true, "", nil
	s.ab.scanned = targets
	s.saveAppBlockApplied(kept)
	s.refreshAppBlockPermitLocked()
	return kept, nil
}

// BlockApp blocks one app when Linker is off, or (Off) stops doing so.
func (s *Service) BlockApp(req api.AppBlockRequest) (api.AppBlockChange, error) {
	if !s.appBlockOn() {
		return api.AppBlockChange{}, errorf(api.CodeUnsupported, "", "%v", appblock.ErrUnsupported)
	}
	name := strings.TrimSpace(req.Name)
	if name == "" {
		return api.AppBlockChange{}, errorf(api.CodeBadRequest, "pass the app name from `linker app list`", "no app given")
	}
	path, route := strings.TrimSpace(req.Path), ""
	for _, a := range s.Apps().Apps {
		if strings.EqualFold(a.Name, name) {
			name, route = a.Name, a.Route
			if path == "" {
				path = a.Path
			}
		}
	}

	s.ab.mu.Lock()
	defer s.ab.mu.Unlock()
	s.mu.Lock()
	p := s.prof.Clone()
	at := slices.IndexFunc(p.AppBlock, func(b profile.AppBlock) bool {
		return strings.EqualFold(b.Name, name) || (path != "" && strings.EqualFold(b.Path, path))
	})
	s.mu.Unlock()
	var sm summary
	if req.Off {
		if at < 0 {
			return s.appBlockNoChange(req.DryRun, sum(api.SumAppUnblock, "%s is not blocked when Linker is off", "app", name)), nil
		}
		name = p.AppBlock[at].Name
		p.AppBlock = slices.Delete(p.AppBlock, at, at+1)
		sm = sum(api.SumAppUnblock, "%s is no longer blocked when Linker is off", "app", name)
	} else {
		if at >= 0 {
			return s.appBlockNoChange(req.DryRun, sum(api.SumAppBlock, "%s is already blocked when Linker is off", "app", name)), nil
		}
		switch {
		case path == "":
			return api.AppBlockChange{}, actFirst(errorf(api.CodeNotFound, "use the app for a moment so Linker sees it, or pass --path", "Linker has not seen where %s runs from", name))
		case s.appExe != "" && strings.EqualFold(appblock.Folder(path), appblock.Folder(s.appExe)):
			return api.AppBlockChange{}, errorf(api.CodeInvalid, "", "Linker itself cannot be blocked")
		case route == "direct":
			return api.AppBlockChange{}, actFirst(errorf(api.CodeInvalid, "choose a line for the app first (linker app route)", "an app set to Direct can't be blocked when Linker is off"))
		}
		p.AppBlock = append(p.AppBlock, profile.AppBlock{Name: name, Path: path})
		sm = sum(api.SumAppBlock, "%s gets no network unless Linker carries it", "app", name)
	}
	targets, problems := s.appBlockScan(p.AppBlock)
	if req.DryRun {
		ch := sm.change(api.Change{DryRun: true, Changed: true, Revision: s.revision()})
		return api.AppBlockChange{Change: ch, Programs: appblock.Exes(targets), Status: s.AppBlockStatus()}, nil
	}
	if _, err := s.setFilters(targets); err != nil {
		return api.AppBlockChange{}, firewallError(err)
	}
	s.mu.Lock()
	// The profile as it is now, with this one change (another may have
	// been made while the prompt was open).
	q := s.prof.Clone()
	if req.Off {
		q.AppBlock = slices.DeleteFunc(q.AppBlock, func(b profile.AppBlock) bool { return strings.EqualFold(b.Name, name) })
	} else if !slices.ContainsFunc(q.AppBlock, func(b profile.AppBlock) bool { return strings.EqualFold(b.Name, name) }) {
		q.AppBlock = append(q.AppBlock, profile.AppBlock{Name: name, Path: path})
	}
	s.ab.problems = problems
	ch, err := s.apply(q, false, sm)
	s.mu.Unlock()
	if err != nil {
		return api.AppBlockChange{}, err
	}
	s.event("app block", "%s", sm.text)
	return api.AppBlockChange{Change: ch, Programs: appblock.Exes(targets), Status: s.AppBlockStatus()}, nil
}

func (s *Service) appBlockNoChange(dry bool, sm summary) api.AppBlockChange {
	ch := sm.change(api.Change{DryRun: dry, Revision: s.revision()})
	ch.Changed = false
	return api.AppBlockChange{Change: ch, Status: s.AppBlockStatus()}
}

// SyncAppBlock sets the filters again from the apps' folders as they are
// now: after an update added or removed programs, or when the filters were
// lost (a profile restored on another computer).
func (s *Service) SyncAppBlock(req api.AppBlockSync) (api.AppBlockChange, error) {
	if !s.appBlockOn() {
		return api.AppBlockChange{}, errorf(api.CodeUnsupported, "", "%v", appblock.ErrUnsupported)
	}
	s.ab.mu.Lock()
	defer s.ab.mu.Unlock()
	s.mu.Lock()
	list := slices.Clone(s.prof.AppBlock)
	s.mu.Unlock()
	targets, problems := s.appBlockScan(list)
	sm := sum(api.SumAppBlockSync, "%d programs are blocked when Linker is off", "programs", fmt.Sprint(len(targets)))
	if req.DryRun {
		ch := sm.change(api.Change{DryRun: true, Changed: true, Revision: s.revision()})
		return api.AppBlockChange{Change: ch, Programs: appblock.Exes(targets), Status: s.AppBlockStatus()}, nil
	}
	kept, err := s.setFilters(targets)
	if err != nil {
		return api.AppBlockChange{}, firewallError(err)
	}
	s.mu.Lock()
	s.ab.problems = problems
	rev := s.rev
	s.mu.Unlock()
	sm = sum(api.SumAppBlockSync, "%d programs are blocked when Linker is off", "programs", fmt.Sprint(len(kept)))
	s.event("app block", "%s", sm.text)
	ch := sm.change(api.Change{Applied: true, Changed: true, Revision: rev})
	return api.AppBlockChange{Change: ch, Programs: kept, Status: s.AppBlockStatus()}, nil
}

// ClearAppBlock turns the block off for every app and removes Linker's
// filters, also ones no listed app asks for.
func (s *Service) ClearAppBlock(req api.AppBlockSync) (api.AppBlockChange, error) {
	if !s.appBlockOn() {
		return api.AppBlockChange{}, errorf(api.CodeUnsupported, "", "%v", appblock.ErrUnsupported)
	}
	sm := sum(api.SumAppBlockClear, "No app is blocked when Linker is off")
	if req.DryRun {
		ch := sm.change(api.Change{DryRun: true, Changed: true, Revision: s.revision()})
		return api.AppBlockChange{Change: ch, Status: s.AppBlockStatus()}, nil
	}
	s.ab.mu.Lock()
	defer s.ab.mu.Unlock()
	if _, err := s.setFilters(nil); err != nil {
		return api.AppBlockChange{}, firewallError(err)
	}
	s.mu.Lock()
	q := s.prof.Clone()
	q.AppBlock = nil
	s.ab.problems = nil
	ch, err := s.apply(q, false, sm)
	s.mu.Unlock()
	if err != nil {
		return api.AppBlockChange{}, err
	}
	s.event("app block", "%s", sm.text)
	return api.AppBlockChange{Change: ch, Status: s.AppBlockStatus()}, nil
}

// AppBlockStatus is GET /v1/appblock.
func (s *Service) AppBlockStatus() api.AppBlockStatus {
	st := api.AppBlockStatus{Supported: s.appBlockOn(), Apps: []api.AppBlockApp{}}
	if !st.Supported {
		return st
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st.NeedsAdmin = !s.appBlockSilent()
	st.Programs = len(s.ab.applied)
	st.TUNPermit = s.ab.permit != nil
	st.Error = s.ab.lastErr
	st.Stale = slices.Clone(s.ab.stale)
	want := map[string]bool{}
	for _, b := range s.prof.AppBlock {
		a := api.AppBlockApp{Name: b.Name, Path: b.Path, Folder: appblock.Folder(b.Path)}
		for _, t := range s.ab.scanned {
			if t.App == b.Name {
				a.Programs++
				want[strings.ToLower(t.Exe)] = true
			}
		}
		if err := s.ab.problems[b.Name]; err != nil {
			a.Problem = err.Error()
		}
		st.Apps = append(st.Apps, a)
	}
	for _, x := range s.ab.applied {
		if !want[strings.ToLower(x)] {
			st.Leftover++
		}
	}
	st.InSync = s.ab.known && len(st.Stale) == 0 && appblock.SameExes(s.ab.applied, appblock.Exes(s.ab.scanned))
	return st
}

// blockedApp reports whether the app (by name, or one of its process
// names) is blocked when Linker is off. Callers hold s.mu.
func (s *Service) blockedApp(name string, matches []string) bool {
	for _, b := range s.prof.AppBlock {
		if strings.EqualFold(b.Name, name) {
			return true
		}
		base := b.Path[strings.LastIndexAny(b.Path, `/\`)+1:]
		for _, m := range matches {
			if strings.EqualFold(m, base) {
				return true
			}
		}
	}
	return false
}

// WatchAppBlock looks at the blocked apps' folders at start and every
// appBlockRescan: an update that adds programs (a new version folder)
// would otherwise leave them unblocked. Running elevated, Linker sets the
// filters again by itself; otherwise the status names the apps (stale)
// and the Apps page asks to confirm, which asks Windows for administrator
// rights.
func (s *Service) WatchAppBlock(ctx context.Context) {
	if !s.appBlockOn() {
		return
	}
	s.rescanAppBlock()
	t := time.NewTicker(appBlockRescan)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.rescanAppBlock()
		}
	}
}

func (s *Service) rescanAppBlock() {
	s.ab.mu.Lock()
	defer s.ab.mu.Unlock()
	s.mu.Lock()
	list := slices.Clone(s.prof.AppBlock)
	known := s.ab.known
	s.mu.Unlock()
	if !known {
		// What the filters cover: read from Windows, or (when reading
		// needs administrator rights) as Linker last set them.
		applied, err := s.abFW.Applied()
		if errors.Is(err, appblock.ErrAccess) {
			applied, err = s.loadAppBlockApplied()
		}
		s.mu.Lock()
		if err == nil {
			s.ab.applied, s.ab.known = applied, true
		} else {
			s.ab.lastErr = err.Error()
		}
		s.mu.Unlock()
	}
	targets, problems := s.appBlockScan(list)
	s.mu.Lock()
	s.ab.scanned, s.ab.problems = targets, problems
	same := s.ab.known && appblock.SameExes(s.ab.applied, appblock.Exes(targets))
	if same || (!s.ab.known && len(list) == 0) {
		s.ab.stale = nil
		s.mu.Unlock()
		return
	}
	silent := s.appBlockSilent()
	if !silent {
		s.ab.stale = staleApps(list, targets, s.ab.applied)
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	if kept, err := s.setFilters(targets); err != nil {
		s.event("app block", "could not update the blocked programs: %v", err)
	} else {
		s.event("app block", "the blocked apps' folders changed: %d programs are blocked now", len(kept))
	}
}

// staleApps names the apps whose programs differ from what is blocked.
func staleApps(list []profile.AppBlock, targets []appblock.Target, applied []string) []string {
	have := map[string]bool{}
	for _, x := range applied {
		have[strings.ToLower(x)] = true
	}
	var out []string
	for _, b := range list {
		var mine []string
		for _, t := range targets {
			if t.App == b.Name {
				mine = append(mine, t.Exe)
			}
		}
		stale := false
		for _, x := range mine {
			if !have[strings.ToLower(x)] {
				stale = true
			}
		}
		if stale {
			out = append(out, b.Name)
		}
	}
	return out
}

// refreshAppBlockPermitLocked lets the blocked programs through the TUN
// while this process runs it (enhanced mode on Windows), and takes the
// permit back otherwise. The permit lives in a dynamic WFP session:
// Windows removes it when this process ends, crash included. Callers hold
// s.mu.
func (s *Service) refreshAppBlockPermitLocked() {
	if !s.appBlockOn() {
		return
	}
	if s.ab.permit != nil {
		s.ab.permit.Close()
		s.ab.permit = nil
	}
	if !s.core.Running() || !s.prof.TUN || len(s.ab.applied) == 0 || (s.abPermitIface == "" && runtime.GOOS != "windows") {
		return
	}
	iface := s.abPermitIface
	if iface == "" {
		iface = tunInterfaceName
	}
	p, err := s.abFW.PermitTUN(s.ab.applied, iface)
	if err != nil {
		s.ab.lastErr = "enhanced mode: " + err.Error()
		s.event("app block", "blocked apps cannot use enhanced mode: %v", err)
		return
	}
	s.ab.permit = p
}

// appBlockFile keeps the executables Linker last set the filters for.
const appBlockFile = "appblock.json"

func (s *Service) saveAppBlockApplied(exes []string) {
	b, _ := json.Marshal(struct {
		Exes []string `json:"exes"`
	}{exes})
	if err := os.WriteFile(filepath.Join(s.home, appBlockFile), b, 0o600); err != nil {
		s.event("app block", "could not save %s: %v", appBlockFile, err)
	}
}

func (s *Service) loadAppBlockApplied() ([]string, error) {
	b, err := os.ReadFile(filepath.Join(s.home, appBlockFile))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r struct {
		Exes []string `json:"exes"`
	}
	return r.Exes, json.Unmarshal(b, &r)
}

// revision is the profile's revision now.
func (s *Service) revision() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.rev
}

// appBlockTUNName is the compile option naming the TUN interface, so the
// permit can find it (Windows, apps blocked).
func (s *Service) appBlockTUNName(p *profile.Profile) string {
	if s.appBlockOn() && len(p.AppBlock) > 0 && runtime.GOOS == "windows" {
		return tunInterfaceName
	}
	return ""
}
