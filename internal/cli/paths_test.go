package cli

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestCheckOutputPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, d := range []string{".ssh", ".gnupg", filepath.Join(".config", "gcloud"), "Documents"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{
		filepath.Join(home, ".ssh", "nodes.yaml"),
		filepath.Join(home, ".ssh", "keys", "x.yaml"),
		filepath.Join(home, ".gnupg", "backup.yaml"),
		filepath.Join(home, ".config", "gcloud", "b.yaml"),
	} {
		if err := checkOutputPath(p); err == nil || !strings.Contains(err.Error(), "will not write") {
			t.Errorf("%s: %v", p, err)
		}
	}
	for _, p := range []string{
		filepath.Join(home, "Documents", "nodes.yaml"),
		filepath.Join(home, ".sshfoo", "x.yaml"),
		filepath.Join(home, "nodes.yaml"),
		"relative.yaml",
	} {
		if err := checkOutputPath(p); err != nil {
			t.Errorf("%s refused: %v", p, err)
		}
	}
	if runtime.GOOS != "windows" {
		// A link to the folder is the folder.
		link := filepath.Join(home, "Documents", "keys")
		if err := os.Symlink(filepath.Join(home, ".ssh"), link); err != nil {
			t.Fatal(err)
		}
		if err := checkOutputPath(filepath.Join(link, "x.yaml")); err == nil {
			t.Error("a symlink into ~/.ssh was allowed")
		}
	}
}

// node export and profile backup refuse such paths before asking the
// daemon (none runs here: a usage error, not unavailable).
func TestExportsRefuseCredentialFolders(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	target := filepath.Join(home, ".ssh", "out.yaml")
	for _, args := range [][]string{
		{"node", "export", "--format", "clash", "--output", target},
		{"profile", "backup", "--file", target},
		{"diag", "export", "--output", target},
	} {
		code, _, errs := mainOut(append([]string{"--home", t.TempDir()}, args...)...)
		if code != ExitUsage || !strings.Contains(errs, "will not write") {
			t.Errorf("%v: exit %d %s", args, code, errs)
		}
	}
}
