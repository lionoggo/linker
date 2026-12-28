package daemon

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/backup"
	"github.com/chenhg5/linker/internal/secretstore"
	"github.com/chenhg5/linker/internal/webdav/webdavtest"
)

const (
	davPassword  = "dav-pa55word-xyz"
	davPhrase    = "my backup passphrase"
	nodePassword = "node-secret-pw-777"
)

// webdavService is a backup service with a node whose password must
// never leave unencrypted, a file secret store, and a WebDAV server.
func webdavService(t *testing.T) (*Service, *webdavtest.Server) {
	t.Helper()
	s, _ := newBackupService(t)
	s.secrets = secretstore.NewFileStore(filepath.Join(s.home, "secrets"))
	link := "ss://" + base64.RawURLEncoding.EncodeToString([]byte("aes-128-gcm:"+nodePassword)) + "@203.0.113.10:8388#Tokyo"
	if _, err := s.ImportNodes(api.ImportRequest{Text: link}); err != nil {
		t.Fatal(err)
	}
	srv := webdavtest.New("alice", davPassword)
	t.Cleanup(srv.Close)
	return s, srv
}

func TestWebDAVURLRules(t *testing.T) {
	for raw, ok := range map[string]bool{
		"https://dav.example.com/backups":   true,
		"http://dav.example.com/backups":    false, // the password would cross the internet in the clear
		"http://192.168.1.5:5005/dav":       true,
		"http://nas.local/dav":              true,
		"http://localhost:8080/":            true,
		"https://alice:pw@dav.example.com/": false,
		"ftp://dav.example.com/":            false,
		"https://dav.example.com/?token=1":  false,
		"dav.example.com":                   false,
	} {
		_, plain, err := checkWebDAVURL(raw)
		if (err == nil) != ok {
			t.Errorf("%s: %v", raw, err)
		}
		if err == nil && plain != strings.HasPrefix(raw, "http:") {
			t.Errorf("%s: plain %v", raw, plain)
		}
	}
}

// The root of 坚果云 takes no files: Linker uses a linker folder inside it,
// and saves that address. Other addresses are kept as given.
func TestWebDAVJianguoyunRoot(t *testing.T) {
	s, _ := webdavService(t)
	for _, raw := range []string{"https://dav.jianguoyun.com/dav/", "https://dav.jianguoyun.com/dav"} {
		w, err := s.SetWebDAV(api.WebDAVPatch{URL: ptr(raw), DryRun: true})
		if err != nil || w.URL != "https://dav.jianguoyun.com/dav/linker/" {
			t.Fatalf("%s: %q %v", raw, w.URL, err)
		}
	}
	w, err := s.SetWebDAV(api.WebDAVPatch{URL: ptr("https://dav.jianguoyun.com/dav/")})
	if err != nil || w.URL != "https://dav.jianguoyun.com/dav/linker/" || s.WebDAV().URL != w.URL {
		t.Fatalf("saved %q %v", w.URL, err)
	}
	if w, _ := s.SetWebDAV(api.WebDAVPatch{URL: ptr("https://dav.jianguoyun.com/dav/backups")}); w.URL != "https://dav.jianguoyun.com/dav/backups" {
		t.Fatalf("a folder inside: %q", w.URL)
	}
	// An address saved before (the root) is used as its linker folder.
	s.mu.Lock()
	s.st.WebDAV.URL = "https://dav.jianguoyun.com/dav/"
	ws := s.webdavSetupLocked()
	s.mu.Unlock()
	c, err := s.webdavClient(ws)
	if err != nil || c.Base.String() != "https://dav.jianguoyun.com/dav/linker/" {
		t.Fatalf("client for the saved root: %v %v", c, err)
	}
}

// A 401 is told as the user name or password; a 403 (a folder that takes
// no files) is not, and says what to do instead.
func TestWebDAVUnauthorizedAndForbidden(t *testing.T) {
	s, srv := webdavService(t)
	if _, err := s.SetWebDAV(api.WebDAVPatch{URL: ptr(srv.URL + "/dav"), Username: ptr("alice"), Password: ptr("account-password")}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	_, err := s.TestWebDAV(ctx, api.WebDAVTestRequest{})
	var ae *api.Error
	if !errors.As(err, &ae) || ae.Code != api.CodeUnauthorized || ae.ReasonCode != api.ReasonWebDAVUnauthorized || !strings.Contains(ae.Suggestion, "app password") {
		t.Fatalf("401: %+v", err)
	}
	// A server that knows the user but takes no files here.
	refuse := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "MKCOL" {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.WriteHeader(http.StatusForbidden)
	}))
	defer refuse.Close()
	if _, err := s.SetWebDAV(api.WebDAVPatch{URL: ptr(refuse.URL + "/dav"), Password: ptr(davPassword)}); err != nil {
		t.Fatal(err)
	}
	for _, call := range []func() error{
		func() error { _, err := s.TestWebDAV(ctx, api.WebDAVTestRequest{}); return err },
		func() error { _, err := s.UploadWebDAV(ctx, api.WebDAVUploadRequest{}); return err },
		func() error { _, err := s.WebDAVFiles(ctx); return err },
	} {
		err := call()
		if !errors.As(err, &ae) || ae.Code == api.CodeUnauthorized || ae.ReasonCode != api.ReasonWebDAVForbidden || ae.Retryable ||
			!strings.Contains(ae.Message, "403") || strings.Contains(ae.Message, "password") || !strings.Contains(ae.Suggestion, "https://dav.jianguoyun.com/dav/linker/") {
			t.Fatalf("403: %+v", err)
		}
	}
	if last := s.WebDAV().LastError; !strings.Contains(last, "403") || strings.Contains(last, "password") {
		t.Fatalf("last error %q", last)
	}
}

// The password and passphrase are write-only, kept in the secret store
// (not state.json), and a new server forgets the password.
func TestWebDAVSettingsKeepSecretsOut(t *testing.T) {
	s, srv := webdavService(t)
	if _, err := s.SetWebDAV(api.WebDAVPatch{IncludeSecrets: ptr(true), URL: ptr(srv.URL + "/dav")}); err == nil {
		t.Fatal("credentials without a passphrase")
	}
	if _, err := s.SetWebDAV(api.WebDAVPatch{Passphrase: ptr("short")}); err == nil {
		t.Fatal("a short passphrase")
	}
	w, err := s.SetWebDAV(api.WebDAVPatch{Enabled: ptr(true), URL: ptr(srv.URL + "/dav"), Username: ptr("alice"), Password: ptr(davPassword), IncludeSecrets: ptr(true), Passphrase: ptr(davPhrase), Device: ptr("Glenn's MacBook!")})
	if err != nil || !w.PasswordSet || !w.PassphraseSet || !w.PlainHTTP || w.Device != "glenn-s-macbook" || w.Keep != 30 || w.SecretStore.Kind != "file" {
		t.Fatalf("set: %+v %v", w, err)
	}
	view, _ := json.Marshal(s.WebDAV())
	state, _ := os.ReadFile(s.statePath())
	for _, b := range [][]byte{view, state} {
		if strings.Contains(string(b), davPassword) || strings.Contains(string(b), davPhrase) {
			t.Fatalf("a secret in %s", b)
		}
	}
	if v, ok, _ := s.secretsStore().Get(secretWebDAVPassword); !ok || v != davPassword {
		t.Fatal("password not in the store")
	}
	// Another path on the same server keeps the password; another server
	// forgets it.
	if w, _ := s.SetWebDAV(api.WebDAVPatch{URL: ptr(srv.URL + "/other")}); !w.PasswordSet {
		t.Fatal("same server forgot the password")
	}
	if w, _ := s.SetWebDAV(api.WebDAVPatch{URL: ptr("https://evil.example.com/dav")}); w.PasswordSet {
		t.Fatal("a new server kept the password")
	}
	if _, ok, _ := s.secretsStore().Get(secretWebDAVPassword); ok {
		t.Fatal("password still stored")
	}
	if w, _ := s.SetWebDAV(api.WebDAVPatch{IncludeSecrets: ptr(false), ClearPassphrase: true}); w.PassphraseSet {
		t.Fatal("passphrase not cleared")
	}
	if _, err := s.SetWebDAV(api.WebDAVPatch{URL: ptr("http://dav.example.com/x")}); err == nil {
		t.Fatal("plain http to the internet")
	}
}

// Uploads: public by default (no node password, no share link), or
// encrypted with the passphrase; retention removes only this device's
// oldest; nothing secret reaches the log or a diagnostics report.
func TestWebDAVUpload(t *testing.T) {
	s, srv := webdavService(t)
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	s.clock = func() time.Time { return now }
	srv.PutFile("/dav/linker-other-20260101-000000.linker-backup.json", []byte("{}"))
	srv.PutFile("/dav/notes.txt", []byte("mine"))
	if _, err := s.SetWebDAV(api.WebDAVPatch{Enabled: ptr(true), URL: ptr(srv.URL + "/dav"), Username: ptr("alice"), Password: ptr(davPassword), Keep: ptr(2), Device: ptr("box")}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if r, err := s.TestWebDAV(ctx, api.WebDAVTestRequest{}); err != nil || !r.OK || r.Files != 2 {
		t.Fatalf("test: %+v %v", r, err)
	}
	up, err := s.UploadWebDAV(ctx, api.WebDAVUploadRequest{})
	if err != nil || up.Encrypted || up.File != "linker-box-20261203-100000.linker-backup.json" {
		t.Fatalf("upload: %+v %v", up, err)
	}
	public := srv.Files()["/dav/"+up.File]
	if strings.Contains(string(public), nodePassword) || strings.Contains(string(public), "ss://") {
		t.Fatalf("public upload holds a credential: %s", public)
	}
	if d, err := backup.Decode(public); err != nil || d.IncludesSecrets || len(d.Omitted) == 0 {
		t.Fatalf("public upload: %v", err)
	}
	// With credentials: encrypted, and opens with the passphrase only.
	if _, err := s.SetWebDAV(api.WebDAVPatch{IncludeSecrets: ptr(true), Passphrase: ptr(davPhrase)}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Hour)
	up, err = s.UploadWebDAV(ctx, api.WebDAVUploadRequest{})
	if err != nil || !up.Encrypted || !strings.HasSuffix(up.File, ".enc") {
		t.Fatalf("encrypted: %+v %v", up, err)
	}
	sealed := srv.Files()["/dav/"+up.File]
	if strings.Contains(string(sealed), nodePassword) {
		t.Fatal("the encrypted upload holds the password in the clear")
	}
	if plain, err := backup.Decrypt(sealed, davPhrase); err != nil || !strings.Contains(string(plain), nodePassword) {
		t.Fatalf("decrypt: %v", err)
	}
	// Keep 2: the third upload removes this device's oldest, nothing else.
	now = now.Add(time.Hour)
	up, err = s.UploadWebDAV(ctx, api.WebDAVUploadRequest{})
	if err != nil || len(up.Removed) != 1 || up.Removed[0] != "linker-box-20261203-100000.linker-backup.json" {
		t.Fatalf("retention: %+v %v", up, err)
	}
	files := srv.Files()
	for _, keep := range []string{"/dav/linker-other-20260101-000000.linker-backup.json", "/dav/notes.txt"} {
		if _, ok := files[keep]; !ok {
			t.Fatalf("removed %s", keep)
		}
	}
	// Dry run: says what, writes nothing.
	n := len(srv.Files())
	if up, err := s.UploadWebDAV(ctx, api.WebDAVUploadRequest{DryRun: true}); err != nil || !up.DryRun || len(srv.Files()) != n {
		t.Fatalf("dry run: %+v %v", up, err)
	}
	// Basic authentication only in the header, never a path.
	for _, r := range srv.Requests {
		if strings.Contains(r.Path, davPassword) {
			t.Fatal("password in a path")
		}
	}
	// The password and passphrase are masked in the log; the diagnostics
	// report names the server by host only.
	s.addLog("linker", "warn", "auth "+davPassword+" and "+davPhrase+" seen", now)
	if l := s.Logs(api.LogQuery{Q: "auth"}); len(l.Logs) != 1 || strings.Contains(l.Logs[0].Text, davPassword) || strings.Contains(l.Logs[0].Text, davPhrase) {
		t.Fatalf("log: %+v", l.Logs)
	}
	rec := httptest.NewRecorder()
	InProcessHandler(s).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/diagnostics", nil))
	diag := rec.Body.String()
	if strings.Contains(diag, davPassword) || strings.Contains(diag, davPhrase) || strings.Contains(diag, "/dav") || !strings.Contains(diag, `"webdav_host":"127.0.0.1"`) {
		t.Fatalf("diagnostics: %s", diag)
	}
}

// Failed uploads are recorded and told once; a wrong password is told as
// such; uploading through Linker needs Linker on.
func TestWebDAVFailures(t *testing.T) {
	s, srv := webdavService(t)
	if _, err := s.SetWebDAV(api.WebDAVPatch{Enabled: ptr(true), URL: ptr(srv.URL + "/dav"), Username: ptr("alice"), Password: ptr("wrong")}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := s.TestWebDAV(ctx, api.WebDAVTestRequest{}); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("wrong password: %v", err)
	}
	for i := 0; i < 4; i++ {
		if _, err := s.UploadWebDAV(ctx, api.WebDAVUploadRequest{}); err == nil {
			t.Fatal("uploaded with a wrong password")
		}
	}
	told := 0
	for _, e := range s.Events(0).Events {
		if e.Code == api.EvUploadFailed {
			told++
		}
	}
	if w := s.WebDAV(); w.Failures != 4 || w.LastError == "" || told != 1 {
		t.Fatalf("failures %d, told %d: %+v", w.Failures, told, w)
	}
	if _, err := s.SetWebDAV(api.WebDAVPatch{Password: ptr(davPassword)}); err != nil {
		t.Fatal(err)
	}
	// Back up now uploads too, and a success clears the failures.
	r, err := s.RunAutoBackup(api.AutoBackupRun{})
	if err != nil || r.Upload == nil || r.UploadError != "" {
		t.Fatalf("run: %+v %v", r, err)
	}
	if w := s.WebDAV(); w.Failures != 0 || w.LastError != "" || w.LastUpload == nil {
		t.Fatalf("not cleared: %+v", w)
	}
	on := false
	s.core.(*backupCore).on = &on
	if _, err := s.SetWebDAV(api.WebDAVPatch{ViaProxy: ptr(true)}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UploadWebDAV(ctx, api.WebDAVUploadRequest{}); err == nil || !strings.Contains(err.Error(), "Linker on") {
		t.Fatalf("via proxy while off: %v", err)
	}
}

// The first setup saves a device name with a random suffix; a dry-run test
// reads the password and makes no request; errors name no address, path
// or secret.
func TestWebDAVDeviceDryRunAndErrorText(t *testing.T) {
	s, srv := webdavService(t)
	w, err := s.SetWebDAV(api.WebDAVPatch{URL: ptr(srv.URL + "/dav/private-folder"), Username: ptr("alice"), Password: ptr(davPassword)})
	if err != nil {
		t.Fatal(err)
	}
	base := defaultDevice()
	if !strings.HasPrefix(w.Device, strings.TrimRight(base[:min(len(base), 27)], "-")+"-") || len(w.Device) != len(strings.TrimRight(base[:min(len(base), 27)], "-"))+5 {
		t.Fatalf("device %q from %q", w.Device, base)
	}
	if again, _ := s.SetWebDAV(api.WebDAVPatch{Keep: ptr(5)}); again.Device != w.Device {
		t.Fatalf("device changed: %q → %q", w.Device, again.Device)
	}
	before := srv.RequestCount()
	if r, err := s.TestWebDAV(context.Background(), api.WebDAVTestRequest{DryRun: true}); err != nil || !r.DryRun {
		t.Fatalf("dry run: %+v %v", r, err)
	}
	if n := srv.RequestCount(); n != before {
		t.Fatalf("a dry run made %d requests", n-before)
	}
	// A broken secret store: the error is a fixed text.
	if err := os.WriteFile(filepath.Join(s.home, "secrets", "key"), []byte("bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = s.UploadWebDAV(context.Background(), api.WebDAVUploadRequest{})
	last := s.WebDAV().LastError
	for _, bad := range []string{s.home, "private-folder", srv.URL, davPassword} {
		if err == nil || strings.Contains(err.Error(), bad) || strings.Contains(last, bad) {
			t.Fatalf("error %v / last %q holds %q", err, last, bad)
		}
	}
}

// A dry-run upload that fails records nothing.
func TestWebDAVDryRunFailureNotRecorded(t *testing.T) {
	s, srv := webdavService(t)
	if _, err := s.SetWebDAV(api.WebDAVPatch{URL: ptr(srv.URL + "/dav"), Username: ptr("alice"), Password: ptr(davPassword)}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.home, "secrets", "key"), []byte("bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UploadWebDAV(context.Background(), api.WebDAVUploadRequest{DryRun: true}); err == nil {
		t.Fatal("dry run with an unreadable password")
	}
	if w := s.WebDAV(); w.Failures != 0 || w.LastError != "" {
		t.Fatalf("a dry run was recorded: %+v", w)
	}
}
