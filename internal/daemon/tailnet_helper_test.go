package daemon

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/core/dual"
	"github.com/chenhg5/linker/internal/version"
)

// tailnetHelper is a Linker Helper with the tailnet: it keeps the identity
// it was handed (unless its core runs that tailnet) and received files.
type tailnetHelper struct {
	namedTestCore
	tailnet  bool // advertises the tailnet
	pending  *core.TailnetState
	held     core.TailnetState
	runsNet  bool
	files    map[string]string
	senders  map[string]string
	deleted  []string
	imported int
}

func (*tailnetHelper) LinkerVersion() string                                  { return version.Version }
func (h *tailnetHelper) SupportsTailnetContext(context.Context) (bool, error) { return h.tailnet, nil }
func (h *tailnetHelper) SetTailnetState(st *core.TailnetState)                { h.pending = st }
func (h *tailnetHelper) TailnetState(_ context.Context, name string) (core.TailnetState, error) {
	st := h.held
	st.Name = name
	return st, nil
}

func (h *tailnetHelper) Start(cfg []byte) error {
	if h.pending != nil && !(h.running && h.runsNet) {
		h.held = *h.pending
		h.imported++
	}
	h.pending = nil
	if err := h.namedTestCore.Start(cfg); err != nil {
		return err
	}
	h.runsNet = tailnetInConfig(cfg) != ""
	return nil
}

func (h *tailnetHelper) TaildropInbox(context.Context) (core.TaildropInbox, error) {
	var in core.TaildropInbox
	for n, b := range h.files {
		in.Files = append(in.Files, core.TaildropFile{Name: n, Size: int64(len(b)), Sender: h.senders[n]})
	}
	return in, nil
}

func (h *tailnetHelper) TaildropOpen(_ context.Context, n string) (io.ReadCloser, int64, error) {
	b, ok := h.files[n]
	if !ok {
		return nil, 0, os.ErrNotExist
	}
	return io.NopCloser(strings.NewReader(b)), int64(len(b)), nil
}

func (h *tailnetHelper) TaildropDelete(n string) error {
	delete(h.files, n)
	h.deleted = append(h.deleted, n)
	return nil
}
func (h *tailnetHelper) TaildropCancel(string, string) error { return nil }
func (h *tailnetHelper) TaildropSend(context.Context, string, string, int64, io.Reader, func(int64)) error {
	return nil
}

const tailnetTUNProfile = "mode: rule\ntun: true\ntailscale: {hostname: mac}\nrules: [\"MATCH,DIRECT\"]\n"

func enhancedTailnetService(t *testing.T, h *tailnetHelper) (*Service, *dual.Core) {
	t.Helper()
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(tailnetTUNProfile), 0o600); err != nil {
		t.Fatal(err)
	}
	both := dual.New(&namedTestCore{}, h)
	s, err := New(Config{Home: home, Core: both, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	old := externalTailnet
	externalTailnet = func() string { return "" }
	t.Cleanup(func() { externalTailnet = old })
	return s, both
}

func stateFile(t *testing.T, s *Service) string {
	t.Helper()
	b, _ := os.ReadFile(filepath.Join(s.tailnetStateDir("TAILNET"), core.TailnetStateFile))
	return string(b)
}

func TestTailnetOneIdentityAcrossModes(t *testing.T) {
	h := &tailnetHelper{tailnet: true}
	s, both := enhancedTailnetService(t, h)
	state := s.tailnetStateDir("TAILNET")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, core.TailnetStateFile), []byte("local-id"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Normal -> enhanced: the daemon's identity goes to the Helper.
	if _, err := s.Start(api.StartRequest{}); err != nil || !both.Remoted() {
		t.Fatalf("start in enhanced mode: %v", err)
	}
	s.bg.wg.Wait() // the background work after a start reads the fixture
	if h.imported != 1 || h.held.Generation != 1 || string(h.held.Files[core.TailnetStateFile]) != "local-id" {
		t.Fatalf("handed over %+v (imports %d)", h.held, h.imported)
	}
	if !s.tsync.helperRuns() {
		t.Fatal("the daemon does not know the Helper runs the tailnet")
	}
	// A reload keeps the node the Helper runs.
	if err := func() error { s.mu.Lock(); defer s.mu.Unlock(); return s.reloadLocked("test", false) }(); err != nil {
		t.Fatal(err)
	}
	if h.imported != 1 {
		t.Fatal("a reload handed the identity over again")
	}

	// The Helper's node changes (a login there): taken back.
	h.held.Files = map[string][]byte{core.TailnetStateFile: []byte("helper-id")}
	s.tsync.sync(context.Background(), h, true)
	if got := stateFile(t, s); got != "helper-id" {
		t.Fatalf("not taken back: %q", got)
	}

	// Enhanced -> normal: the core stays in the Helper until Linker
	// stops; taken back before the Helper stops.
	h.held.Files = map[string][]byte{core.TailnetStateFile: []byte("helper-id-2")}
	if _, err := s.SetTUN(api.TUNRequest{Enabled: false}); err != nil {
		t.Fatalf("enhanced mode off: %v", err)
	}
	s.bg.wg.Wait()
	if _, err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(api.StartRequest{}); err != nil || both.Remoted() {
		t.Fatalf("start in normal mode: %v", err)
	}
	s.bg.wg.Wait()
	if got := stateFile(t, s); got != "helper-id-2" || s.tsync.helperRuns() {
		t.Fatalf("after leaving enhanced mode: %q", got)
	}

	// The Helper still holds generation 1. The daemon's copy changes in
	// normal mode; the next hand-over replaces the Helper's.
	if err := os.WriteFile(filepath.Join(state, core.TailnetStateFile), []byte("normal-id"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetTUN(api.TUNRequest{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if h.held.Generation != 2 || string(h.held.Files[core.TailnetStateFile]) != "normal-id" {
		t.Fatalf("second hand-over %+v", h.held)
	}
}

func TestTailnetOlderHelperCopyNeverWins(t *testing.T) {
	home := t.TempDir()
	var ts tailnetSync
	ts.configure("tailnet", home, filepath.Join(home, "drop"))
	state := filepath.Join(home, "state")
	if err := core.WriteTailnetState(state, map[string][]byte{core.TailnetStateFile: []byte("mine")}); err != nil {
		t.Fatal(err)
	}
	ts.mu.Lock()
	_ = ts.setGenerationLocked(5)
	ts.mu.Unlock()
	h := &tailnetHelper{}
	ts.inHelper = "tailnet"
	for _, gen := range []uint64{0, 4, 6} {
		h.held = core.TailnetState{Generation: gen, Files: map[string][]byte{core.TailnetStateFile: []byte("theirs")}}
		ts.sync(context.Background(), h, true)
		if b, _ := os.ReadFile(filepath.Join(state, core.TailnetStateFile)); string(b) != "mine" {
			t.Fatalf("generation %d overwrote the daemon's copy", gen)
		}
	}
	// A core left in the Helper (an update) running the latest hand-over
	// goes on with it: nothing handed over.
	ts.inHelper = ""
	h.running = true
	h.held = core.TailnetState{Generation: 5, Files: map[string][]byte{core.TailnetStateFile: []byte("mine")}}
	cfg := []byte(`{"endpoints":[{"type":"tailscale","tag":"TAILNET"}]}`)
	ts.BeforeHelperStart(h, cfg)
	if h.pending != nil {
		t.Fatal("handed over to a Helper already running the latest")
	}
	// Running an older one: handed over.
	ts.inHelper = ""
	h.held.Generation = 3
	ts.BeforeHelperStart(h, cfg)
	if h.pending == nil || h.pending.Generation != 6 {
		t.Fatalf("pending %+v", h.pending)
	}
}

func TestTailnetEnhancedTaildropMovesFiles(t *testing.T) {
	home := t.TempDir()
	drop := filepath.Join(home, "Taildrop")
	if err := os.MkdirAll(drop, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(drop, "a.txt"), []byte("already here"), 0o600); err != nil {
		t.Fatal(err)
	}
	var ts tailnetSync
	ts.configure("tailnet", home, drop)
	ts.inHelper = "tailnet"
	h := &tailnetHelper{files: map[string]string{"a.txt": "new", "b.bin": "bee"}, senders: map[string]string{"a.txt": "phone"}}
	ts.sync(context.Background(), h, false)
	if len(h.files) != 0 || len(h.deleted) != 2 {
		t.Fatalf("left in the Helper: %v", h.files)
	}
	if b, _ := os.ReadFile(filepath.Join(drop, "a.txt")); string(b) != "already here" {
		t.Fatal("an existing file was overwritten")
	}
	if b, _ := os.ReadFile(filepath.Join(drop, "a (1).txt")); string(b) != "new" {
		t.Fatalf("renamed copy: %q", b)
	}
	got := ts.drain()
	names := map[string]string{}
	for _, f := range got {
		names[f.Name] = f.Sender
	}
	if len(got) != 2 || names["a (1).txt"] != "phone" || names["b.bin"] != "" {
		t.Fatalf("arrived %v", got)
	}
	list := listTaildropDir(drop, ts.sender)
	if len(list) != 3 {
		t.Fatalf("listed %v", list)
	}
	ents, _ := os.ReadDir(drop)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".") {
			t.Fatalf("temporary file left: %s", e.Name())
		}
		// Windows has no Unix permission bits (the folder's ACL applies).
		if fi, _ := e.Info(); runtime.GOOS != "windows" && fi.Mode().Perm()&0o077 != 0 {
			t.Fatalf("%s readable by others: %v", e.Name(), fi.Mode())
		}
	}

	// No room: the file waits in the Helper, and the status says why.
	old := freeSpace
	freeSpace = func(string) (uint64, bool) { return 10, true }
	t.Cleanup(func() { freeSpace = old })
	h.files = map[string]string{"big.iso": "data"}
	ts.sync(context.Background(), h, false)
	e := ts.dropError()
	if len(h.files) != 1 || e == nil || e.ReasonCode != api.ReasonTaildropNoSpace || e.ReasonArgs["dir"] != drop {
		t.Fatalf("no space: files %v, error %+v", h.files, e)
	}
	freeSpace = old
	ts.sync(context.Background(), h, false)
	if len(h.files) != 0 || ts.dropError() != nil {
		t.Fatalf("not moved once there is room: %v %v", h.files, ts.dropError())
	}
}

func TestTailnetEnhancedNeedsANewerHelper(t *testing.T) {
	h := &tailnetHelper{tailnet: false}
	s, both := enhancedTailnetService(t, h)
	_, err := s.Start(api.StartRequest{})
	var e *api.Error
	if !errors.As(err, &e) || e.ReasonCode != api.ReasonTailscaleUnsupported || both.Remoted() {
		t.Fatalf("an older Helper ran the tailnet: %v", err)
	}
}

func TestTailnetEnhancedLogoutClearsTheHelperCopy(t *testing.T) {
	h := &tailnetHelper{tailnet: true}
	s, _ := enhancedTailnetService(t, h)
	if err := core.WriteTailnetState(s.tailnetStateDir("TAILNET"), map[string][]byte{core.TailnetStateFile: []byte("id")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(api.StartRequest{}); err != nil || h.held.Generation != 1 {
		t.Fatalf("start: %v %+v", err, h.held)
	}
	s.bg.wg.Wait()
	ch, err := s.TailscaleLogout(context.Background(), api.TailscaleLogout{})
	if err != nil || !ch.Reloaded {
		t.Fatalf("logout: %v %+v", err, ch)
	}
	if h.held.Generation != 2 || len(h.held.Files) != 0 || stateFile(t, s) != "" {
		t.Fatalf("after logout the Helper holds %+v, the daemon %q", h.held, stateFile(t, s))
	}
}

// stuckDrop is a Helper whose Taildrop open never answers.
type stuckDrop struct{ core.Taildrop }

func (stuckDrop) TaildropOpen(ctx context.Context, _ string) (io.ReadCloser, int64, error) {
	<-ctx.Done()
	return nil, 0, ctx.Err()
}

func TestMoveTaildropFileGivesUpOnAStuckHelper(t *testing.T) {
	old := taildropOpenTimeout
	taildropOpenTimeout = 50 * time.Millisecond
	t.Cleanup(func() { taildropOpenTimeout = old })
	done := make(chan error, 1)
	go func() {
		_, err := moveTaildropFile(stuckDrop{}, "a.txt", t.TempDir())
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a stuck Helper holds up the move")
	}
}

// elevatedCore is enhanced mode's core on Windows: in this process, with
// the daemon's own tailnet folders and nothing to hand over.
type elevatedCore struct {
	namedTestCore
	core.Taildrop
}

func (*elevatedCore) LinkerVersion() string                                { return version.Version }
func (*elevatedCore) SupportsTailnetContext(context.Context) (bool, error) { return true, nil }

// With the enhanced-mode core in this process, received files stay where
// the core put them: they are not moved onto themselves, and the list is
// the core's.
func TestTailnetInProcessCoreKeepsItsFiles(t *testing.T) {
	box := &tailnetHelper{files: map[string]string{"note.txt": "hello"}, senders: map[string]string{"note.txt": "phone"}}
	c := &elevatedCore{Taildrop: box}
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "profile.yaml"), []byte(tailnetTUNProfile), 0o600); err != nil {
		t.Fatal(err)
	}
	old := externalTailnet
	externalTailnet = func() string { return "" }
	t.Cleanup(func() { externalTailnet = old })
	both := dual.New(&namedTestCore{}, c)
	s, err := New(Config{Home: home, Core: both, SystemProxy: nopProxy{}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Start(api.StartRequest{}); err != nil || !both.Remoted() || !c.running {
		t.Fatalf("start: %v", err)
	}
	s.bg.wg.Wait()
	s.tsync.sync(t.Context(), c, true)
	in, err := s.Taildrop(t.Context())
	if err != nil || len(in.Files) != 1 || in.Files[0].Sender != "phone" {
		t.Fatalf("inbox: %+v %v", in, err)
	}
	if _, err := s.Stop(); err != nil {
		t.Fatal(err)
	}
	if len(box.deleted) != 0 || len(box.files) != 1 {
		t.Fatalf("received files were moved: left %v, deleted %v", box.files, box.deleted)
	}
}
