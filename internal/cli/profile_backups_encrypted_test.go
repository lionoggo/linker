package cli

import (
	bytebuf "bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/daemon"
)

// An older daemon ignores the passphrase and answers a plain export: the
// CLI refuses it with a structured error and writes nothing.
func TestEncryptedBackupRefusesPlainAnswer(t *testing.T) {
	home := t.TempDir()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.BackupExport{Data: `{"format":"linker-backup","version":1}`, Filename: "x.linker-backup.json", IncludesSecrets: true})
	}))
	defer srv.Close()
	ep, _ := json.Marshal(daemon.Endpoint{Addr: strings.TrimPrefix(srv.URL, "http://"), Token: "t"})
	if err := os.WriteFile(filepath.Join(home, "daemon.json"), ep, 0600); err != nil {
		t.Fatal(err)
	}
	pass := filepath.Join(t.TempDir(), "pass")
	if err := os.WriteFile(pass, []byte("a long enough passphrase\n"), 0600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "x.linker-backup.enc")
	var out, errs bytebuf.Buffer
	code := Main([]string{"--home", home, "profile", "backup", "--include-secrets", "--passphrase-file", pass, "--file", file}, strings.NewReader(""), &out, &errs)
	if code == 0 || !strings.Contains(out.String()+errs.String(), "did not encrypt") {
		t.Fatalf("exit %d: %s %s", code, out.String(), errs.String())
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("a plain file was written where an encrypted one was asked for")
	}
	// --passphrase belongs to --file: with --backup it is refused.
	out.Reset()
	errs.Reset()
	code = Main([]string{"--home", home, "profile", "restore", "--backup", "b1", "--passphrase-file", pass}, strings.NewReader(""), &out, &errs)
	if code == 0 || !strings.Contains(out.String()+errs.String(), "recovery points are not encrypted") {
		t.Fatalf("--backup with --passphrase: %d %s %s", code, out.String(), errs.String())
	}
}
