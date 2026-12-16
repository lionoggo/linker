package cli

import (
	stdbytes "bytes"
	"os"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/daemon"
)

func TestWebPasswordCommand(t *testing.T) {
	home := t.TempDir()
	run := func(stdin string, args ...string) (int, string) {
		var out, errOut stdbytes.Buffer
		code := Main(append([]string{"--home", home, "--json"}, args...), strings.NewReader(stdin), &out, &errOut)
		return code, out.String() + errOut.String()
	}
	path := daemon.WebPasswordPath(home)

	if code, out := run("correct horse\n", "web", "password", "--dry-run"); code != ExitDryRun || !strings.Contains(out, `"dry_run": true`) {
		t.Fatalf("dry run: %d %s", code, out)
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("--dry-run wrote the password file")
	}
	if code, out := run("", "web", "password"); code == 0 || !strings.Contains(out, "no password given") {
		t.Fatalf("empty stdin: %d %s", code, out)
	}
	if code, out := run("short\n", "web", "password"); code == 0 {
		t.Fatalf("short password taken: %s", out)
	}
	code, out := run("correct horse\n", "web", "password")
	if code != 0 || !strings.Contains(out, `"password_set": true`) || strings.Contains(out, "correct horse") {
		t.Fatalf("set: %d %s", code, out)
	}
	if b, err := os.ReadFile(path); err != nil || !strings.HasPrefix(string(b), "$2") {
		t.Fatalf("password file: %v %q", err, b)
	}
	if code, _ := run("", "web", "password", "--clear"); code != 0 {
		t.Fatalf("clear: %d", code)
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("--clear left the password file")
	}
}
