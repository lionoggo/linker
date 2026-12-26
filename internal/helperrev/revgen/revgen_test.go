package revgen

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/chenhg5/linker/internal/helperrev"
)

// revision.txt is the revision of this source tree: when Helper code or a
// module it uses changes, `make helper-revision` must be run, so apps
// reinstall the Helper (and only then).
func TestRevisionCurrent(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go list")
	}
	wd, _ := os.Getwd()
	root, err := FindRoot(wd)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Compute(root)
	if err != nil {
		t.Fatal(err)
	}
	if got != helperrev.Revision {
		t.Fatalf("internal/helperrev/revision.txt is %q, the source tree is %q: Helper code changed; run `make helper-revision` and commit it", helperrev.Revision, got)
	}
	again, err := Compute(root)
	if err != nil || again != got {
		t.Fatalf("not stable: %q then %q (%v)", got, again, err)
	}
}

// Hash: the same files give the same revision; a change to a package file
// or a module version changes it; tests and line endings do not.
func TestHash(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	hash := func(mods ...string) string {
		h, err := Hash(dir, []string{"a", "b/c"}, mods)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	write("a/a.go", "package a\n")
	write("b/c/c.go", "package c\n")
	write("other/o.go", "package other\n")
	base := hash("x@v1.0.0")
	if hash("x@v1.0.0") != base {
		t.Fatal("not stable")
	}
	write("a/a_test.go", "package a // a test\n")
	write("other/o.go", "package other // not the Helper's\n")
	if hash("x@v1.0.0") != base {
		t.Fatal("a test file or another package changed the revision")
	}
	write("a/a.go", "package a\r\n")
	if hash("x@v1.0.0") != base {
		t.Fatal("line endings changed the revision")
	}
	if hash("x@v1.0.1") == base {
		t.Fatal("a module version did not change the revision")
	}
	write("b/c/c.go", "package c // changed\n")
	if hash("x@v1.0.0") == base {
		t.Fatal("a Helper file did not change the revision")
	}
	write("b/c/new.go", "package c\n")
	if h := hash("x@v1.0.0"); h == base {
		t.Fatal("a new Helper file did not change the revision")
	}
}

// The Go release counts: changing go.mod's go (or toolchain) line changes
// the revision.
func TestGoLines(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a", "a.go"), []byte("package a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	rev := func(gomod string) string {
		t.Helper()
		p := filepath.Join(dir, "go.mod")
		if err := os.WriteFile(p, []byte(gomod), 0o644); err != nil {
			t.Fatal(err)
		}
		lines, err := GoLines(p)
		if err != nil {
			t.Fatal(err)
		}
		h, err := Hash(dir, []string{"a"}, lines)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	base := rev("module m\n\ngo 1.26.0\n\nrequire x v1.0.0\n")
	if rev("module m\r\n\r\ngo 1.26.0\r\n\r\nrequire x v1.0.0\r\n") != base {
		t.Fatal("line endings changed the revision")
	}
	if rev("module m\n\ngo 1.26.12\n\nrequire x v1.0.0\n") == base {
		t.Fatal("a new go line did not change the revision")
	}
	if rev("module m\n\ngo 1.26.0\n\ntoolchain go1.26.12\n\nrequire x v1.0.0\n") == base {
		t.Fatal("a toolchain line did not change the revision")
	}
	if _, err := GoLines(filepath.Join(dir, "missing.mod")); err == nil {
		t.Fatal("no error for a missing go.mod")
	}
}

// The revision is of the build releases ship: the Makefile's TAGS.
func TestTagsAreTheMakefiles(t *testing.T) {
	wd, _ := os.Getwd()
	root, err := FindRoot(wd)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(root, "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^TAGS \?= (\S+)`).FindSubmatch(b)
	if m == nil || string(m[1]) != Tags {
		t.Fatalf("Makefile TAGS %q, revgen %q", m, Tags)
	}
}
