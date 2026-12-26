package daemon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/core/dual"
	"github.com/chenhg5/linker/internal/core/remote"
)

// The tailnet in enhanced mode, where the core runs in the Linker Helper
// as root. One node across modes (D5): the daemon's copy of the identity
// (<home>/tailscale/<name>/state) is the one that counts. Before the
// Helper's core starts the tailnet, the daemon hands it over; while it
// runs and before it stops, the daemon takes the Helper's copy back. Each
// hand-over has a generation (<home>/tailscale/<name>/generation): a copy
// the Helper holds from an older hand-over never overwrites the daemon's.
//
// Received files land in the Helper's private folder; the daemon moves
// each one into the Taildrop folder as the person (temporary file, then
// a new name, never over an existing file) and deletes the Helper's.

// tailnetSync is that hand-over. It has its own lock: the core calls its
// hooks while the daemon holds s.mu.
type tailnetSync struct {
	mu sync.Mutex
	// The tailnet in force: its folder name, its folder, its Taildrop
	// folder ("" without a tailnet).
	name, home, drop string
	// inHelper is the folder name of the tailnet the Helper's core runs,
	// as far as this daemon knows ("" for none).
	inHelper string
	// lastPull is when the Helper's copy was last taken back.
	lastPull time.Time
	// arrived are files moved since the daemon last announced them.
	arrived []core.TaildropFile
	// senders of the files moved, by their name in the Taildrop folder.
	senders map[string]string
	// dropErr is why files wait in the Helper, nil when none do.
	dropErr *api.Error
}

var _ dual.HelperHooks = (*tailnetSync)(nil)

// configure records the tailnet in force ("" name for none).
func (t *tailnetSync) configure(name, home, drop string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.name, t.home, t.drop = name, home, drop
}

func (t *tailnetSync) generationLocked() uint64 {
	b, err := os.ReadFile(filepath.Join(t.home, "generation"))
	if err != nil {
		return 0
	}
	n, _ := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 64)
	return n
}

func (t *tailnetSync) setGenerationLocked(n uint64) error {
	if err := os.MkdirAll(t.home, 0o700); err != nil {
		return err
	}
	p := filepath.Join(t.home, "generation")
	if err := os.WriteFile(p+".tmp", []byte(strconv.FormatUint(n, 10)), 0o600); err != nil {
		return err
	}
	return os.Rename(p+".tmp", p)
}

// helperState is what the Helper side of the hand-over offers. A remote
// core without it runs in this process (Windows, elevated): it uses the
// daemon's own folders, so there is no identity to hand over, and its
// received files are already where they belong. Moving them would copy each
// one next to itself.
type helperState interface {
	SetTailnetState(*core.TailnetState)
	TailnetState(ctx context.Context, name string) (core.TailnetState, error)
}

// lendLocked hands the daemon's copy to r with the next start.
func (t *tailnetSync) lendLocked(r dual.Remote) {
	h, ok := r.(helperState)
	if !ok {
		return
	}
	files, err := core.ReadTailnetState(filepath.Join(t.home, "state"))
	if err != nil {
		log.Printf("linker: tailnet identity not handed to the Linker Helper: %v", err)
		return
	}
	gen := t.generationLocked() + 1
	if err := t.setGenerationLocked(gen); err != nil {
		log.Printf("linker: tailnet identity not handed to the Linker Helper: %v", err)
		return
	}
	h.SetTailnetState(&core.TailnetState{Name: t.name, Generation: gen, Files: files})
}

// pullLocked takes the Helper's copy back when it descends from the
// daemon's latest hand-over. It reports whether the Helper's copy is that
// one (now also the daemon's).
func (t *tailnetSync) pullLocked(ctx context.Context, r dual.Remote) bool {
	h, ok := r.(helperState)
	if !ok || t.name == "" {
		return false
	}
	st, err := h.TailnetState(ctx, t.name)
	if err != nil {
		return false
	}
	t.lastPull = time.Now()
	if st.Generation == 0 || st.Generation != t.generationLocked() {
		return false // an older hand-over (or none): the daemon's copy stands
	}
	dir := filepath.Join(t.home, "state")
	local, err := core.ReadTailnetState(dir)
	if err == nil && core.SameTailnetState(local, st.Files) {
		return true
	}
	if err := core.WriteTailnetState(dir, st.Files); err != nil {
		log.Printf("linker: tailnet identity from the Linker Helper not saved: %v", err)
		return false
	}
	return true
}

// tailnetInConfig is the folder name of config's tailnet ("" for none).
func tailnetInConfig(config []byte) string {
	var cfg struct {
		Endpoints []struct {
			Type string `json:"type"`
			Tag  string `json:"tag"`
		} `json:"endpoints"`
	}
	if json.Unmarshal(config, &cfg) != nil {
		return ""
	}
	for _, e := range cfg.Endpoints {
		if e.Type == "tailscale" {
			return core.TailnetSlug(e.Tag)
		}
	}
	return ""
}

// BeforeHelperStart hands the identity over when the Helper's core does
// not run this tailnet yet.
func (t *tailnetSync) BeforeHelperStart(r dual.Remote, config []byte) {
	want := tailnetInConfig(config)
	t.mu.Lock()
	defer t.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if t.inHelper != "" && t.inHelper == t.name {
		t.pullLocked(ctx, r) // whatever comes next, keep what it ran
	}
	if want == "" || want != t.name {
		return
	}
	if t.inHelper == want {
		return // a reload: the Helper keeps the node it runs
	}
	if t.inHelper == "" && r.Running() && t.pullLocked(ctx, r) {
		// A core left in the Helper (an update), running the latest
		// hand-over: it goes on with it.
		t.inHelper = want
		return
	}
	t.lendLocked(r)
}

// AfterHelperStart records what the Helper's core runs now.
func (t *tailnetSync) AfterHelperStart(r dual.Remote, config []byte, err error) {
	h, ok := r.(helperState)
	if !ok {
		return // this process's own: inHelper stays ""
	}
	h.SetTailnetState(nil) // used by that start, or not at all
	t.mu.Lock()
	defer t.mu.Unlock()
	switch {
	case err == nil:
		t.inHelper = tailnetInConfig(config)
	case !r.Running():
		t.inHelper = ""
	}
}

// BeforeHelperStop moves received files and takes the identity back.
func (t *tailnetSync) BeforeHelperStop(r dual.Remote) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.inHelper == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if t.inHelper == t.name {
		t.moveTaildropLocked(ctx, r)
		t.pullLocked(ctx, r)
	}
	t.inHelper = ""
}

// sync is the reconcile loop's round in enhanced mode: move received
// files, and take the identity back when it may have changed (force) or
// now and then.
func (t *tailnetSync) sync(ctx context.Context, r dual.Remote, force bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.inHelper == "" || t.inHelper != t.name {
		return
	}
	t.moveTaildropLocked(ctx, r)
	if force || time.Since(t.lastPull) > 30*time.Second {
		t.pullLocked(ctx, r)
	}
}

// drain returns the files moved since the last call.
func (t *tailnetSync) drain() []core.TaildropFile {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := t.arrived
	t.arrived = nil
	return out
}

// dropError is why received files wait in the Helper (nil: none do).
func (t *tailnetSync) dropError() *api.Error {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.dropErr
}

// sender is who sent the file name, when it was moved by this daemon.
func (t *tailnetSync) sender(name string) string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.senders[name]
}

// helperRuns reports whether the Helper's core runs the tailnet in force.
func (t *tailnetSync) helperRuns() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.inHelper != "" && t.inHelper == t.name
}

// moveTaildropLocked moves every file the Helper received.
func (t *tailnetSync) moveTaildropLocked(ctx context.Context, r dual.Remote) {
	td, ok := r.(core.Taildrop)
	if !ok || t.drop == "" {
		return
	}
	in, err := td.TaildropInbox(ctx)
	if err != nil {
		return
	}
	t.dropErr = nil
	for _, f := range in.Files {
		final, err := moveTaildropFile(td, f.Name, t.drop)
		if err != nil {
			var e *api.Error
			if !errors.As(err, &e) {
				e = errorf(api.CodeInternal, "", "move %s to %s: %v", f.Name, t.drop, err)
			}
			if t.dropErr == nil || t.dropErr.Message != e.Message {
				log.Printf("linker: Taildrop: %s", e.Message)
			}
			t.dropErr = e
			continue
		}
		if t.senders == nil {
			t.senders = map[string]string{}
		}
		t.senders[final] = f.Sender
		f.Name = final
		t.arrived = append(t.arrived, f)
	}
}

// freeSpace is the room left in a folder's file system (false: unknown).
// A variable for tests.
var freeSpace = diskFree

// taildropOpenTimeout bounds opening a file in the Helper (and, with a
// second per MiB, copying it). A variable for tests.
var taildropOpenTimeout = 30 * time.Second

// moveTaildropFile copies the Helper's received file name into dir (as
// this user: a new file, under a name no file has yet), then deletes the
// Helper's. It returns the file's name in dir.
func moveTaildropFile(td core.Taildrop, name, dir string) (string, error) {
	if name == "" || filepath.Base(name) != name || name == "." || name == ".." {
		return "", fmt.Errorf("bad file name %q", name)
	}
	// A stuck Helper must not hold up the stop or switch this runs in:
	// the open is bounded, the copy too (at no less than 1 MiB/s).
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	timer := time.AfterFunc(taildropOpenTimeout, cancel)
	defer timer.Stop()
	rc, size, err := td.TaildropOpen(ctx, name)
	if err != nil {
		return "", err
	}
	defer rc.Close()
	timer.Reset(taildropOpenTimeout + time.Duration(size>>20)*time.Second)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if free, ok := freeSpace(dir); ok && free < uint64(size)+1<<20 {
		return "", reason(errorf(api.CodeUnavailable, "free some space there, or choose another tailscale.taildrop_dir",
			"not enough free space in %s for %s (%d bytes); it waits in the Linker Helper", dir, name, size), api.ReasonTaildropNoSpace, "dir", dir)
	}
	tmp, err := os.CreateTemp(dir, ".linker-taildrop-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name()) // gone once linked under its name
	n, err := io.Copy(tmp, io.LimitReader(rc, size+1))
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", err
	}
	if n != size {
		return "", fmt.Errorf("%s: got %d of %d bytes", name, n, size)
	}
	final, err := placeUnique(tmp.Name(), dir, name)
	if err != nil {
		return "", err
	}
	if err := td.TaildropDelete(name); err != nil {
		log.Printf("linker: Taildrop: %s moved, but not deleted in the Linker Helper: %v", name, err)
	}
	return final, nil
}

// placeUnique gives the file tmp the name name in dir, or "name (1).ext",
// "name (2).ext", ... when that is taken: never over another file, never
// through a link.
func placeUnique(tmp, dir, name string) (string, error) {
	ext := filepath.Ext(name)
	base := strings.TrimSuffix(name, ext)
	for i := 0; i < 1000; i++ {
		cand := name
		if i > 0 {
			cand = fmt.Sprintf("%s (%d)%s", base, i, ext)
		}
		err := os.Link(tmp, filepath.Join(dir, cand))
		if err == nil {
			return cand, nil
		}
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		// A file system without hard links: rename, after checking the
		// name is free (Lstat: a link there counts as taken).
		if _, lerr := os.Lstat(filepath.Join(dir, cand)); lerr == nil {
			continue
		} else if !errors.Is(lerr, fs.ErrNotExist) {
			return "", lerr
		}
		if err := os.Rename(tmp, filepath.Join(dir, cand)); err != nil {
			return "", err
		}
		return cand, nil
	}
	return "", fmt.Errorf("no free name for %s in %s", name, dir)
}

// listTaildropDir lists the received files in dir (enhanced mode, where
// the daemon put them): not hidden, not partial, regular files only.
func listTaildropDir(dir string, sender func(string) string) []core.TaildropFile {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []core.TaildropFile
	for _, e := range ents {
		n := e.Name()
		if strings.HasPrefix(n, ".") || strings.HasSuffix(n, ".partial") || !e.Type().IsRegular() {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, core.TaildropFile{Name: n, Size: fi.Size(), Modified: fi.ModTime(), Sender: sender(n)})
	}
	slices.SortFunc(out, func(a, b core.TaildropFile) int { return b.Modified.Compare(a.Modified) })
	return out
}

// checkTailnetHelper refuses enhanced mode with a tailnet when the Linker
// Helper is too old to run one. Callers hold s.mu.
func (s *Service) checkTailnetHelper() error {
	h, ok := s.core.(interface {
		HelperSupportsTailnetContext(context.Context) (bool, error)
	})
	if !ok {
		return nil // only the daemon's dual core talks to the installed Helper
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	supported, err := h.HelperSupportsTailnetContext(ctx)
	if err != nil && remote.Unreachable(err) {
		return &helperStateUnknown{errorf(api.CodeUnavailable, "check that the Linker Helper is running, then try again", "the Linker Helper did not answer whether it runs the tailnet")}
	}
	if err != nil || !supported {
		e := errorf(api.CodeUnavailable, "update the Linker Helper (the app offers to), or use normal mode", "the Linker Helper is too old to run the tailnet in enhanced mode")
		return actFirst(reason(e, api.ReasonTailscaleUnsupported))
	}
	return nil
}

// helperRemote is the Linker Helper's core when it is the one in use.
func (s *Service) helperRemote() dual.Remote {
	d, ok := s.core.(interface {
		Remoted() bool
		Helper() dual.Remote
	})
	if !ok || !d.Remoted() {
		return nil
	}
	return d.Helper()
}
