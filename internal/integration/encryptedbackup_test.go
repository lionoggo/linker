package integration

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// `profile backup --passphrase -` writes an encrypted backup that holds
// no credential in the clear; `profile restore --file` opens it with the
// passphrase, and without it or with a wrong one exits with a structured
// error that names no secret.
func TestEncryptedBackupCLI(t *testing.T) {
	h := newHarness(t)
	const pw = "EncFixturePw-77"
	const phrase = "a long enough passphrase"
	h.ok(nil, "node", "import", "--text", "trojan://"+pw+"@127.0.0.1:9#enc-tr")
	file := filepath.Join(t.TempDir(), "b.linker-backup.enc")
	code, out, errs := h.runIn(phrase+"\n", "profile", "backup", "--file", file, "--include-secrets", "--passphrase", "-")
	if code != 0 || !strings.Contains(out, `"encrypted": true`) {
		t.Fatalf("backup: %d %s %s", code, out, errs)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "linker-backup-encrypted") || strings.Contains(string(b), pw) || strings.Contains(string(b), phrase) {
		t.Fatal("the encrypted file shows a secret or is not encrypted")
	}
	// A passphrase on the command line itself is refused.
	if code, _, _ := h.run("profile", "backup", "--file", file+"2", "--passphrase", phrase); code == 0 {
		t.Fatal("a passphrase given on the command line was taken")
	}
	code, out, errs = h.runIn(phrase+"\n", "profile", "restore", "--file", file, "--passphrase", "-")
	if code != 0 || !strings.Contains(out, `"can_apply": true`) {
		t.Fatalf("restore preview: %d %s %s", code, out, errs)
	}
	for _, c := range []struct{ stdin, want string }{
		{"", "backup.encrypted"},
		{"not the passphrase\n", "backup.passphrase"},
	} {
		args := []string{"profile", "restore", "--file", file}
		if c.stdin != "" {
			args = append(args, "--passphrase", "-")
		}
		code, out, errs := h.runIn(c.stdin, args...)
		if code == 0 || !strings.Contains(out+errs, c.want) || strings.Contains(out+errs, pw) || strings.Contains(out+errs, phrase) {
			t.Fatalf("%q: %d %s %s", c.want, code, out, errs)
		}
	}
}
