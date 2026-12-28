package daemon

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/backup"
	"github.com/chenhg5/linker/internal/secretstore"
)

const filePhrase = "correct horse battery"

func apiErr(err error) (code, reasonCode string) {
	var e *api.Error
	if errors.As(err, &e) {
		return e.Code, e.ReasonCode
	}
	return "", ""
}

// An export with a passphrase is an encrypted backup (.linker-backup.enc)
// that holds neither the credentials nor the passphrase in the clear; it
// previews with the passphrase. Without it, with a wrong one and damaged,
// it gives different structured errors; a plain backup still previews.
func TestEncryptedExportRoundTrip(t *testing.T) {
	s, _ := newBackupService(t)
	s.secrets = secretstore.NewFileStore(filepath.Join(s.home, "secrets"))
	plain, err := s.ExportBackup(api.BackupExportRequest{IncludeSecrets: true})
	if err != nil || plain.Encrypted || !strings.HasSuffix(plain.Filename, ".linker-backup.json") {
		t.Fatalf("plain: %+v %v", plain.Filename, err)
	}
	out, err := s.ExportBackup(api.BackupExportRequest{IncludeSecrets: true, Passphrase: filePhrase})
	if err != nil {
		t.Fatal(err)
	}
	if !out.Encrypted || !out.IncludesSecrets || !strings.HasSuffix(out.Filename, ".linker-backup.enc") || !backup.IsEncrypted([]byte(out.Data)) {
		t.Fatalf("encrypted export: %+v", out.Filename)
	}
	if strings.Contains(out.Data, filePhrase) || strings.Contains(out.Data, `"profile"`) {
		t.Fatal("the encrypted file shows its passphrase or content")
	}
	// The passphrase opens it to the same document.
	got, err := backup.Decrypt([]byte(out.Data), filePhrase)
	if err != nil || !backup.IsEncrypted([]byte(out.Data)) {
		t.Fatal(err)
	}
	if d, err := backup.Decode(got); err != nil || !d.IncludesSecrets {
		t.Fatalf("decrypted: %v", err)
	}
	v, err := s.PreviewRestore(api.RestorePreviewRequest{Data: out.Data, Passphrase: filePhrase})
	if err != nil || !v.CanApply || !v.IncludesSecrets {
		t.Fatalf("preview: %+v %v", v, err)
	}
	if v, err := s.PreviewRestore(api.RestorePreviewRequest{Data: plain.Data}); err != nil || !v.CanApply {
		t.Fatalf("plain preview: %+v %v", v, err)
	}
	for name, c := range map[string]struct {
		data, pass     string
		code, reasonIs string
	}{
		"no passphrase":    {out.Data, "", api.CodeUnauthorized, api.ReasonBackupEncrypted},
		"wrong passphrase": {out.Data, "not the passphrase", api.CodeUnauthorized, api.ReasonBackupPassphrase},
		"damaged":          {strings.Replace(out.Data, `"ciphertext": "`, `"ciphertext": "AAAA`, 1), filePhrase, api.CodeInvalid, api.ReasonBackupDamaged},
		"cut short":        {out.Data[:len(out.Data)/2], filePhrase, api.CodeBadRequest, ""},
	} {
		_, err := s.PreviewRestore(api.RestorePreviewRequest{Data: c.data, Passphrase: c.pass})
		code, rc := apiErr(err)
		if code != c.code || rc != c.reasonIs {
			t.Errorf("%s: %v (%s, %s)", name, err, code, rc)
		}
		if err != nil && (strings.Contains(err.Error(), filePhrase) || strings.Contains(err.Error(), "android-test")) {
			t.Errorf("%s: the error shows a secret: %v", name, err)
		}
	}
}

// The saved backup passphrase (the one WebDAV uploads use) can encrypt an
// export and opens such a file without asking; with none saved, asking
// for it is a structured error. Short passphrases are refused.
func TestEncryptedExportSavedPassphrase(t *testing.T) {
	s, _ := newBackupService(t)
	s.secrets = secretstore.NewFileStore(filepath.Join(s.home, "secrets"))
	_, err := s.ExportBackup(api.BackupExportRequest{UseSavedPassphrase: true})
	if code, rc := apiErr(err); code != api.CodeBadRequest || rc != api.ReasonBackupNoPassphrase {
		t.Fatalf("no saved passphrase: %v", err)
	}
	_, err = s.ExportBackup(api.BackupExportRequest{Passphrase: "short"})
	if code, rc := apiErr(err); code != api.CodeBadRequest || rc != api.ReasonBackupPassphraseShort {
		t.Fatalf("short: %v", err)
	}
	if _, err := s.ExportBackup(api.BackupExportRequest{Passphrase: filePhrase, UseSavedPassphrase: true}); err == nil {
		t.Fatal("both a passphrase and the saved one")
	}
	if err := s.secretsStore().Set(secretPassphrase, filePhrase); err != nil {
		t.Fatal(err)
	}
	s.st.WebDAV.PassphraseSet = true
	out, err := s.ExportBackup(api.BackupExportRequest{UseSavedPassphrase: true})
	if err != nil || !out.Encrypted {
		t.Fatalf("saved passphrase: %+v %v", out.Filename, err)
	}
	if v, err := s.PreviewRestore(api.RestorePreviewRequest{Data: out.Data}); err != nil || !v.CanApply {
		t.Fatalf("preview with the saved passphrase: %+v %v", v, err)
	}
}
