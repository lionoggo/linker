//go:build darwin || linux

package helper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"

	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/core/remote"
)

// swapCore is a core that takes every new rule-set file. stop, when set,
// makes it wait for the core to stop before it answers.
type swapCore struct {
	inputCore
	stop    chan struct{}
	waiting chan struct{}
}

func (c *swapCore) SwapRuleSet(_, _, _, _ string, commit func() error) (func() error, error) {
	if err := commit(); err != nil {
		return nil, err
	}
	return func() error {
		if c.stop == nil {
			return nil
		}
		c.waiting <- struct{}{}
		<-c.stop
		return core.ErrNotRunning
	}, nil
}

func (c *swapCore) Stop() error {
	if c.stop != nil && c.Running() {
		close(c.stop)
	}
	return c.inputCore.Stop()
}

// runSets starts c with the rule sets in files (tag to path) and returns
// the wrapper the Helper serves.
func runSets(t *testing.T, c core.Core, home string, files map[string]string, more map[string]any) *filtered {
	t.Helper()
	f := &filtered{Core: c, home: home, dir: privateDir(t), ownerUID: os.Getuid(), flush: func() {}, dnsRestore: func() error { return nil }}
	var sets []any
	for tag, path := range files {
		sets = append(sets, map[string]any{"type": "local", "tag": tag, "format": "binary", "path": path})
	}
	cfg := map[string]any{"route": map[string]any{"rule_set": sets}}
	for k, v := range more {
		cfg[k] = v
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Start(b); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Stop() })
	return f
}

func update(f *filtered, tag, content string) error {
	return f.UpdateRuleSet(context.Background(), tag, "binary", int64(len(content)), strings.NewReader(content))
}

func wantCode(t *testing.T, what string, err error, code string) {
	t.Helper()
	var re *core.RuleSetError
	if !errors.As(err, &re) || re.Code != code {
		t.Errorf("%s: got %v, want %s", what, err, code)
	}
}

// folders are the private folders in the Helper's own.
func folders(t *testing.T, dir string) []string {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(dir, inputsPrefix+"*"))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func content(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Each rule set has a copy and a folder of its own: a certificate read from
// the same file keeps its contents, and so does another rule set.
func TestUpdateRuleSetReplacesOnlyItsCopy(t *testing.T) {
	home := t.TempDir()
	shared := writeInput(t, home, "shared.srs", "v1")
	c := &swapCore{}
	f := runSets(t, c, home, map[string]string{"a": shared, "b": shared}, map[string]any{"certificate": map[string]any{"certificate_path": []string{shared}}})
	cert := inputPath(t, c.started)
	a, b := f.sets["a"].path, f.sets["b"].path
	if filepath.Dir(a) == filepath.Dir(b) || filepath.Dir(a) == filepath.Dir(cert) {
		t.Fatalf("copies share a folder: %s %s %s", a, b, cert)
	}
	if err := update(f, "a", "version 2"); err != nil {
		t.Fatal(err)
	}
	if content(t, a) != "version 2" || content(t, b) != "v1" || content(t, cert) != "v1" || content(t, shared) != "v1" {
		t.Fatalf("a %q, b %q, certificate %q, the owner's %q", content(t, a), content(t, b), content(t, cert), content(t, shared))
	}
	for path, mode := range map[string]os.FileMode{a: 0600, filepath.Dir(a): 0700} {
		if st, err := os.Stat(path); err != nil || st.Mode().Perm() != mode {
			t.Errorf("%s: %v %v, want %v", path, st.Mode(), err, mode)
		}
	}
	if f.inputBytes != int64(len("version 2")+len("v1")+len("v1")) {
		t.Errorf("%d bytes counted", f.inputBytes)
	}
	if n := folders(t, f.dir); len(n) != 1 {
		t.Errorf("left in the Helper's folder: %v", n)
	}
}

// What is refused leaves the copy alone and nothing behind.
func TestUpdateRuleSetRefusals(t *testing.T) {
	home := t.TempDir()
	list := writeInput(t, home, "list.srs", "v1")
	f := runSets(t, &swapCore{}, home, map[string]string{"a": list}, nil)
	ctx := context.Background()
	never := iotest.ErrReader(errors.New("read"))
	unread := func(what string, err error) {
		t.Helper()
		wantCode(t, what, err, core.RuleSetUnknown)
	}
	// Before anything is received.
	unread("unknown tag", f.UpdateRuleSet(ctx, "b", "binary", 2, never))
	unread("a path as the tag", f.UpdateRuleSet(ctx, "../../etc", "binary", 2, never))
	unread("no tag", f.UpdateRuleSet(ctx, "", "binary", 2, never))
	unread("another format", f.UpdateRuleSet(ctx, "a", "source", 2, never))
	wantCode(t, "one file too large", f.UpdateRuleSet(ctx, "a", "binary", maxInputBytes+1, never), core.RuleSetTooLarge)

	f.mu.Lock()
	f.inputBytes = maxTotalInputBytes
	f.mu.Unlock()
	wantCode(t, "all too large together", update(f, "a", "longer than v1"), core.RuleSetTooLarge)
	if err := update(f, "a", "v2"); err != nil {
		t.Errorf("same size as the copy it replaces: %v", err)
	}
	for what, body := range map[string]io.Reader{
		"shorter than announced": strings.NewReader("ab"),
		"longer than announced":  strings.NewReader("abcdef"),
		"the client went away":   io.MultiReader(strings.NewReader("ab"), iotest.ErrReader(io.ErrUnexpectedEOF)),
	} {
		if err := f.UpdateRuleSet(ctx, "a", "binary", 4, body); err == nil {
			t.Errorf("%s: accepted", what)
		}
	}
	if got := content(t, f.sets["a"].path); got != "v2" {
		t.Errorf("the copy is %q", got)
	}
	if n := folders(t, f.dir); len(n) != 1 {
		t.Errorf("left in the Helper's folder: %v", n)
	}
	if err := f.Stop(); err != nil {
		t.Fatal(err)
	}
	if err := update(f, "a", "v3"); !errors.Is(err, core.ErrNotRunning) {
		t.Errorf("stopped core: %v", err)
	}
	if n := folders(t, f.dir); len(n) != 0 {
		t.Errorf("left after the stop: %v", n)
	}
}

// A core that cannot swap, or refuses to, does not stay locked.
func TestUpdateRuleSetWithoutASwappingCore(t *testing.T) {
	home := t.TempDir()
	list := writeInput(t, home, "list.srs", "v1")
	f := runSets(t, &inputCore{}, home, map[string]string{"a": list}, nil)
	for range 2 {
		if err := update(f, "a", "v2"); !errors.Is(err, core.ErrRuleSetUpdateUnsupported) {
			t.Fatal(err)
		}
	}
}

// Stop gives the system its DNS back at once, whatever updates are doing:
// one still sending, one waiting for the core, one waiting for its turn.
func TestStopDoesNotWaitForUpdates(t *testing.T) {
	home := t.TempDir()
	c := &swapCore{stop: make(chan struct{}), waiting: make(chan struct{}, 10)}
	f := runSets(t, c, home, map[string]string{"a": writeInput(t, home, "a.srs", "v1"), "b": writeInput(t, home, "b.srs", "v1")}, nil)
	var restored atomic.Bool
	f.dnsRestore = func() error { restored.Store(true); return nil }

	slow, sender := io.Pipe()
	var wg sync.WaitGroup
	errs := make([]error, 3)
	wg.Go(func() { errs[0] = update(f, "a", "v2") })
	<-c.waiting
	wg.Go(func() { errs[1] = update(f, "a", "v3") })
	wg.Go(func() { errs[2] = f.UpdateRuleSet(context.Background(), "b", "binary", 4, slow) })
	if _, err := sender.Write([]byte("v")); err != nil { // it receives by now
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	start := time.Now()
	if err := f.Stop(); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > time.Second || !restored.Load() {
		t.Errorf("Stop took %v, DNS restored %v", took, restored.Load())
	}
	_, _ = sender.Write([]byte("2ab"))
	_ = sender.Close()
	wg.Wait()
	for i, err := range errs {
		if !errors.Is(err, core.ErrNotRunning) {
			t.Errorf("update %d: %v, want ErrNotRunning", i, err)
		}
	}
	if n := folders(t, f.dir); len(n) != 0 {
		t.Errorf("left after the stop: %v", n)
	}
}

// An update that waited out a restart does not touch the new core's copy.
func TestUpdateRuleSetOfAReplacedCore(t *testing.T) {
	home := t.TempDir()
	list := writeInput(t, home, "a.srs", "v1")
	f := runSets(t, &swapCore{}, home, map[string]string{"a": list}, nil)
	slow, sender := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- f.UpdateRuleSet(context.Background(), "a", "binary", 2, slow) }()
	if _, err := sender.Write([]byte("v")); err != nil {
		t.Fatal(err)
	}
	if err := f.Start(fmt.Appendf(nil, `{"route":{"rule_set":[{"type":"local","tag":["a"],"format":"binary","path":%q}]}}`, list)); err != nil {
		t.Fatal(err)
	}
	_, _ = sender.Write([]byte("2"))
	_ = sender.Close()
	if err := <-done; !errors.Is(err, core.ErrNotRunning) {
		t.Errorf("got %v, want ErrNotRunning", err)
	}
	if got := content(t, f.sets["a"].path); got != "v1" {
		t.Errorf("the new core's copy is %q", got)
	}
}

// The system's DNS cache is flushed once after a batch, only while the
// system asks this core, and not after the core stopped.
func TestUpdatesFlushDNSOnce(t *testing.T) {
	home := t.TempDir()
	files := map[string]string{}
	for i := range 10 {
		files[fmt.Sprint(i)] = writeInput(t, home, fmt.Sprintf("%d.srs", i), "v1")
	}
	f := runSets(t, &swapCore{}, home, files, nil)
	var flushes atomic.Int32
	f.mu.Lock()
	f.flush = func() { flushes.Add(1) }
	f.mu.Unlock()
	batch := func() {
		t.Helper()
		for tag := range files {
			if err := update(f, tag, "v2"); err != nil {
				t.Fatal(err)
			}
		}
	}
	batch()
	time.Sleep(2 * flushDelay)
	if n := flushes.Load(); n != 0 {
		t.Errorf("%d flushes though the system does not ask this core", n)
	}
	f.mu.Lock()
	f.tunDNSActive = true
	f.mu.Unlock()
	batch()
	time.Sleep(2 * flushDelay)
	if n := flushes.Load(); n != 1 {
		t.Errorf("%d flushes for one batch", n)
	}
	batch()
	if err := f.Stop(); err != nil { // flushes itself
		t.Fatal(err)
	}
	stopped := flushes.Load()
	time.Sleep(2 * flushDelay)
	if n := flushes.Load(); n != stopped {
		t.Errorf("%d flushes after the core stopped", n-stopped)
	}
}

// serveSets runs a Helper on dir and waits for its socket.
func serveSets(t *testing.T, home, dir string, c core.Core) *remote.Client {
	t.Helper()
	tmp, err := os.MkdirTemp("", "lh") // short: a socket path has a limit
	if err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(tmp, "s")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- Serve(ctx, Options{Socket: sock, Dir: dir, OwnerUID: os.Getuid(), OwnerHome: home, Core: c, flush: func() {}})
	}()
	t.Cleanup(func() { cancel(); <-done; os.RemoveAll(tmp) })
	client := remote.Dial(sock)
	for i := 0; client.Ping(ctx) != nil; i++ {
		if i > 200 {
			t.Fatal("the helper does not answer")
		}
		time.Sleep(10 * time.Millisecond)
	}
	return client
}

// A Helper that was killed leaves its private copies: the next one removes
// them, and nothing else, not even through a link.
func TestServeRemovesLeftInputs(t *testing.T) {
	dir, outside := privateDir(t), t.TempDir()
	kept := writeInput(t, outside, "kept", "outside")
	for _, d := range []string{inputsPrefix + "1/rs/0", inputsPrefix + "2", "tailnet", "other/" + inputsPrefix + "3"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeInput(t, dir, inputsPrefix+"1/rs/0/0.srs", "left")
	writeInput(t, dir, inputsPrefix+"file", "a file")
	if err := os.Symlink(outside, filepath.Join(dir, inputsPrefix+"link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, inputsPrefix+"2", "link")); err != nil {
		t.Fatal(err)
	}
	serveSets(t, t.TempDir(), dir, &fakeCore{})
	for name, want := range map[string]bool{inputsPrefix + "1": false, inputsPrefix + "2": false, inputsPrefix + "file": true,
		inputsPrefix + "link": true, "tailnet": true, "other/" + inputsPrefix + "3": true} {
		if _, err := os.Lstat(filepath.Join(dir, name)); (err == nil) != want {
			t.Errorf("%s: there %v, want %v", name, err == nil, want)
		}
	}
	if content(t, kept) != "outside" {
		t.Error("removed through a link")
	}
}

// Over the socket: an update, and a client that goes away while it sends.
func TestUpdateRuleSetOverTheHelperSocket(t *testing.T) {
	home, dir := t.TempDir(), privateDir(t)
	list := writeInput(t, home, "a.srs", "v1")
	c := serveSets(t, home, dir, &swapCore{})
	if err := c.Start(fmt.Appendf(nil, `{"route":{"rule_set":[{"type":"local","tag":"a","format":"binary","path":%q}]}}`, list)); err != nil {
		t.Fatal(err)
	}
	copies := func() []string {
		m, _ := filepath.Glob(filepath.Join(dir, inputsPrefix+"*", "rs", "*", "*"))
		return m
	}
	if m := copies(); len(m) != 1 || content(t, m[0]) != "v1" {
		t.Fatalf("copies %v", m)
	}
	if err := c.UpdateRuleSet(t.Context(), "a", "binary", 2, strings.NewReader("v2")); err != nil {
		t.Fatal(err)
	}
	conn, err := net.Dial("unix", c.Socket())
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprint(conn, "POST /ruleset/update?tag=a&format=binary HTTP/1.1\r\nHost: h\r\nContent-Length: 1000\r\n\r\nabc")
	for i := 0; len(folders(t, dir)) != 2; i++ { // it receives
		if i > 200 {
			t.Fatal("the Helper does not receive the contents")
		}
		time.Sleep(10 * time.Millisecond)
	}
	conn.Close()
	for i := 0; len(folders(t, dir)) != 1; i++ {
		if i > 200 {
			t.Fatalf("left behind: %v", folders(t, dir))
		}
		time.Sleep(10 * time.Millisecond)
	}
	if m := copies(); len(m) != 1 || content(t, m[0]) != "v2" {
		t.Fatalf("copies %v", m)
	}
}
