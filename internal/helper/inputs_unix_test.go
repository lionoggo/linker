//go:build darwin || linux

package helper

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

func privateDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func inputConfig(t *testing.T, path any) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]any{"certificate": map[string]any{"certificate_path": path}})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func inputPath(t *testing.T, config []byte) string {
	t.Helper()
	var c struct {
		Certificate struct {
			Path []string `json:"certificate_path"`
		} `json:"certificate"`
	}
	if err := json.Unmarshal(config, &c); err != nil {
		t.Fatal(err)
	}
	return c.Certificate.Path[0]
}

func writeInput(t *testing.T, home, name, content string) string {
	t.Helper()
	p := filepath.Join(home, name)
	if err := os.WriteFile(p, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSanitizeChecksEveryPathArrayElement(t *testing.T) {
	home, dir := t.TempDir(), privateDir(t)
	inside := writeInput(t, home, "ca.pem", "inside")
	outside := writeInput(t, t.TempDir(), "ca.pem", "outside")
	for _, v := range []any{[]any{inside, outside}, []any{inside, 1}, []any{inside, []any{}}, map[string]any{}, true} {
		if _, err := Sanitize(inputConfig(t, v), home, dir); err == nil {
			t.Fatalf("accepted malformed/outside path array: %T", v)
		}
	}
	if _, err := Sanitize(inputConfig(t, []string{inside, inside}), home, dir); err != nil {
		t.Fatal(err)
	}
}

func TestInputsRejectSymlinksHardLinksSpecialAndMissingFiles(t *testing.T) {
	home := t.TempDir()
	file := writeInput(t, home, "file", "inside")
	outside := writeInput(t, t.TempDir(), "outside", "outside")
	if err := os.Symlink(outside, filepath.Join(home, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(outside), filepath.Join(home, "directory")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(file, filepath.Join(home, "hardlink")); err != nil {
		t.Fatal(err)
	}
	if err := unix.Mkfifo(filepath.Join(home, "fifo"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{file, filepath.Join(home, "hardlink"), filepath.Join(home, "link"), filepath.Join(home, "directory", "outside"), filepath.Join(home, "fifo"), filepath.Join(home, "missing"), home, outside} {
		if _, err := Sanitize(inputConfig(t, []string{p}), home, t.TempDir()); err == nil {
			t.Errorf("unsafe input accepted: %s", filepath.Base(p))
		}
	}
}

func TestInputOwnershipAndReadPermission(t *testing.T) {
	home := t.TempDir()
	file := writeInput(t, home, "file", "inside")
	if _, err := openInputHome(home, os.Getuid()+1); err == nil {
		t.Fatal("accepted a home belonging to a different installed user")
	}
	h, err := openInputHome(home, os.Getuid())
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(h.fd)
	h.uid++
	if f, err := h.open(file); err == nil {
		f.Close()
		t.Fatal("accepted a different owner's file")
	}
	h.uid--
	if err := os.Chmod(file, 0000); err != nil {
		t.Fatal(err)
	}
	if f, err := h.open(file); err == nil {
		f.Close()
		t.Fatal("helper used its privilege to read an owner-unreadable file")
	}
}

func TestOpenedInputDoesNotFollowReplacement(t *testing.T) {
	home := t.TempDir()
	path := writeInput(t, home, "file", "authorized")
	outside := writeInput(t, t.TempDir(), "outside", "outside sentinel")
	h, err := openInputHome(home, os.Getuid())
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(h.fd)
	f, err := h.open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, path); err != nil {
		t.Fatal(err)
	}
	b, err := io.ReadAll(f)
	if err != nil || string(b) != "authorized" {
		t.Fatal("opened handle followed a replacement", err)
	}
	if f, err := h.open(path); err == nil {
		f.Close()
		t.Fatal("subsequent open followed the replacement symlink")
	}
}

func TestHomeHandleDoesNotFollowHomeReplacement(t *testing.T) {
	parent := t.TempDir()
	home := filepath.Join(parent, "home")
	if err := os.Mkdir(home, 0700); err != nil {
		t.Fatal(err)
	}
	path := writeInput(t, home, "file", "authorized")
	outside := t.TempDir()
	writeInput(t, outside, "file", "outside sentinel")
	h, err := openInputHome(home, os.Getuid())
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(h.fd)
	if err := os.Rename(home, home+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, home); err != nil {
		t.Fatal(err)
	}
	f, err := h.open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	b, err := io.ReadAll(f)
	if err != nil || string(b) != "authorized" {
		t.Fatal("home handle followed a replacement", err)
	}
}

func TestPreparedInputsArePrivateCopies(t *testing.T) {
	home, dir := t.TempDir(), privateDir(t)
	source := writeInput(t, home, "ca.pem", "authorized")
	p, err := prepareConfig(inputConfig(t, []string{source}), home, dir, os.Getuid())
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	copy := inputPath(t, p.data)
	if copy == source || filepath.Ext(copy) != ".pem" {
		t.Fatal("source path was passed to the privileged core")
	}
	for _, tc := range []struct {
		path string
		mode os.FileMode
	}{{copy, 0600}, {filepath.Dir(copy), 0700}} {
		st, err := os.Stat(tc.path)
		if err != nil || st.Mode().Perm() != tc.mode {
			t.Fatal("input copy is not private", err)
		}
	}
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	outside := writeInput(t, t.TempDir(), "outside", "outside sentinel")
	if err := os.Symlink(outside, source); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(copy)
	if err != nil || string(b) != "authorized" {
		t.Fatal("core input changed with its source", err)
	}
	p.close()
	if _, err := os.Stat(copy); !os.IsNotExist(err) {
		t.Fatal("copy leaked after release", err)
	}
}

type inputCore struct {
	fakeCore
	checkErr   bool
	holdOnStop bool
	checked    []byte
}

func (c *inputCore) Check(b []byte) error {
	c.checked = append([]byte(nil), b...)
	if c.checkErr {
		return errors.New("rejected")
	}
	return nil
}
func (c *inputCore) Stop() error {
	if c.holdOnStop {
		return errors.New("still running")
	}
	return c.fakeCore.Stop()
}

func TestFilteredInputLifetimeAndFailedReload(t *testing.T) {
	home, dir := t.TempDir(), privateDir(t)
	source := writeInput(t, home, "ca.pem", "authorized")
	config := inputConfig(t, []string{source})
	c := &inputCore{}
	f := &filtered{Core: c, home: home, dir: dir, ownerUID: os.Getuid(), flush: func() {}}
	t.Cleanup(func() { c.holdOnStop = false; _ = f.Stop() })
	if err := f.Check(config); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(inputPath(t, c.checked)); !os.IsNotExist(err) {
		t.Fatal("Check retained its private copy")
	}
	if err := f.Start(config); err != nil {
		t.Fatal(err)
	}
	first := inputPath(t, c.started)
	if _, err := os.Stat(first); err != nil {
		t.Fatal("Start released its inputs too early", err)
	}
	c.checkErr = true
	if err := f.Start(config); err == nil {
		t.Fatal("failed reload accepted")
	}
	if _, err := os.Stat(first); err != nil {
		t.Fatal("failed reload deleted the running inputs", err)
	}
	if _, err := os.Stat(inputPath(t, c.checked)); !os.IsNotExist(err) {
		t.Fatal("failed reload leaked staged inputs")
	}
	c.checkErr = false
	if err := f.Start(config); err != nil {
		t.Fatal(err)
	}
	second := inputPath(t, c.started)
	if _, err := os.Stat(first); !os.IsNotExist(err) {
		t.Fatal("successful reload retained old inputs")
	}
	c.holdOnStop = true
	if err := f.Stop(); err == nil {
		t.Fatal("expected Stop error")
	}
	if _, err := os.Stat(second); err != nil {
		t.Fatal("failed Stop deleted inputs still in use", err)
	}
	c.holdOnStop = false
	if err := f.Stop(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(second); !os.IsNotExist(err) {
		t.Fatal("stopped core retained its private inputs")
	}
}

func TestPrepareInputsRejectsWritableStorageAndCleansPartialCopies(t *testing.T) {
	if _, err := privateInputDirectory("."); err == nil {
		t.Fatal("accepted relative helper input storage")
	}
	home, dir := t.TempDir(), privateDir(t)
	source := writeInput(t, home, "ca.pem", "authorized")
	if err := os.Chmod(dir, 0777); err != nil {
		t.Fatal(err)
	}
	if p, err := prepareConfig(inputConfig(t, []string{source}), home, dir, os.Getuid()); err == nil {
		p.close()
		t.Fatal("accepted storage writable by other users")
	}
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := prepareConfig(inputConfig(t, []string{source, filepath.Join(home, "missing")}), home, dir, os.Getuid()); err == nil {
		t.Fatal("accepted missing input")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatal("partial snapshot leaked", err)
	}
}

func TestInputCopiesSupportInstalledReadOnlyStorage(t *testing.T) {
	home, dir := t.TempDir(), t.TempDir()
	// Both Unix installers historically created their state directory as 0755.
	if err := os.Chmod(dir, 0755); err != nil {
		t.Fatal(err)
	}
	source := writeInput(t, home, "ca.pem", "authorized")
	p, err := prepareConfig(inputConfig(t, []string{source}), home, dir, os.Getuid())
	if err != nil {
		t.Fatal(err)
	}
	defer p.close()
	st, err := os.Stat(filepath.Dir(inputPath(t, p.data)))
	if err != nil || st.Mode().Perm() != 0700 {
		t.Fatal("input generation was not private", err)
	}
}

// sing-box replaces "{tag}" in the path of a local rule set with its tag, and
// then cleans the path: no name in the home may bring that into the copy's.
func TestRuleSetCopyNameTakesNoPlaceholder(t *testing.T) {
	const tag = "/../../../../../etc/foo"
	home, dir := t.TempDir(), privateDir(t)
	for name, ext := range map[string]string{
		"x.{tag}": "", "x.srs{tag}": "", "x.{tag": "", "x.tag}": "", "{tag}": "", "{tag}.srs": ".srs", "x.json": ".json",
	} {
		// A tag that is no plain string takes the other way to a copy.
		for _, tags := range []any{tag, []string{tag, "other"}} {
			b, err := json.Marshal(map[string]any{"route": map[string]any{"rule_set": []any{
				map[string]any{"type": "local", "tag": tags, "format": "binary", "path": writeInput(t, home, name, "content")},
			}}})
			if err != nil {
				t.Fatal(err)
			}
			p, err := prepareConfig(b, home, dir, os.Getuid())
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			var c struct {
				Route struct {
					RuleSet []struct{ Path string } `json:"rule_set"`
				}
			}
			if err := json.Unmarshal(p.data, &c); err != nil {
				t.Fatal(err)
			}
			copy := c.Route.RuleSet[0].Path
			opened := filepath.Clean(strings.ReplaceAll(copy, "{tag}", tag))
			if got, err := os.ReadFile(opened); opened != copy || filepath.Ext(copy) != ext || err != nil || string(got) != "content" {
				t.Errorf("%s: the copy is %s, the core opens %s: %q %v", name, copy, opened, got, err)
			}
			p.close()
		}
	}
}

func TestInputPreparationLimitsAndDeduplication(t *testing.T) {
	home, dir := t.TempDir(), privateDir(t)
	source := writeInput(t, home, "large.pem", "")
	f, err := os.OpenFile(source, os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	err = f.Truncate(maxInputBytes + 1)
	f.Close()
	if err != nil {
		t.Fatal(err)
	}
	if p, err := prepareConfig(inputConfig(t, []string{source}), home, dir, os.Getuid()); err == nil {
		p.close()
		t.Fatal("accepted an oversized input")
	}
	paths := make([]string, maxInputFiles+1)
	for i := range paths {
		paths[i] = writeInput(t, home, fmt.Sprintf("%d.pem", i), "")
	}
	if p, err := prepareConfig(inputConfig(t, paths), home, dir, os.Getuid()); err == nil {
		p.close()
		t.Fatal("accepted too many inputs")
	}
	for i := range paths {
		paths[i] = paths[0]
	}
	p, err := prepareConfig(inputConfig(t, paths), home, dir, os.Getuid())
	if err != nil {
		t.Fatal("repeated paths should share an immutable copy", err)
	}
	p.close()
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatal("bounded preparation leaked files", err)
	}
}
