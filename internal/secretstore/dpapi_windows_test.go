package secretstore

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDPAPIStore(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "secrets")
	s := &dpapiStore{dir: dir}
	roundTrip(t, s)
	if err := s.Set("webdav-password", secret); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "webdav-password.dpapi"))
	if len(b) == 0 || strings.Contains(string(b), "s3cret") {
		t.Fatal("not encrypted")
	}
	// Another secret's name does not open it.
	if err := os.WriteFile(filepath.Join(dir, "backup-passphrase.dpapi"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Get("backup-passphrase"); err == nil {
		t.Fatal("a renamed secret opened")
	}
}
