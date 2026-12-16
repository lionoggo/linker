package integration

import (
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/cli"
	"github.com/chenhg5/linker/internal/webdav/webdavtest"
)

// webdav set takes the password from stdin only; show never prints it;
// test and upload reach the server.
func TestWebDAVCommands(t *testing.T) {
	h := newHarness(t)
	srv := webdavtest.New("me", "cli-dav-password")
	defer srv.Close()
	if code, _, errs := h.run("webdav", "set", "--url", srv.URL+"/linker", "--password", "cli-dav-password"); code != cli.ExitUsage || !strings.Contains(errs, "stdin") {
		t.Fatalf("a password on the command line: exit %d %s", code, errs)
	}
	if code, out, errs := h.runIn("cli-dav-password\n", "webdav", "set", "--url", srv.URL+"/linker", "--username", "me", "--password", "-", "--device", "ci", "--dry-run"); code != cli.ExitDryRun || strings.Contains(out, "cli-dav-password") {
		t.Fatalf("dry run: exit %d %s %s", code, out, errs)
	}
	var w api.WebDAV
	if code, out, errs := h.runIn("cli-dav-password\n", "webdav", "set", "--url", srv.URL+"/linker", "--username", "me", "--password", "-", "--device", "ci", "--enabled"); code != 0 {
		t.Fatalf("set: exit %d %s %s", code, out, errs)
	}
	h.ok(&w, "webdav", "show")
	if !w.Enabled || !w.PasswordSet || !w.PlainHTTP || w.Device != "ci" {
		t.Fatalf("show: %+v", w)
	}
	var tst api.WebDAVTest
	h.ok(&tst, "webdav", "test")
	if !tst.OK {
		t.Fatalf("test: %+v", tst)
	}
	var up api.WebDAVUpload
	h.ok(&up, "webdav", "upload")
	if up.Encrypted || !strings.HasPrefix(up.File, "linker-ci-") || len(srv.Files()) != 1 {
		t.Fatalf("upload: %+v %v", up, srv.Files())
	}
	var files api.WebDAVFiles
	h.ok(&files, "webdav", "list")
	if len(files.Files) != 1 || files.Files[0].Name != up.File || !files.Files[0].ThisDevice {
		t.Fatalf("list: %+v", files)
	}
	var preview api.RestorePreview
	h.ok(&preview, "webdav", "restore", "--file", up.File)
	if !preview.CanApply || preview.PreviewID == "" {
		t.Fatalf("restore preview: %+v", preview)
	}
	if code, _, errs := h.run("webdav", "restore", "--file", "../state.json"); code != cli.ExitUsage || !strings.Contains(errs, "not a Linker backup") {
		t.Fatalf("bad name: exit %d %s", code, errs)
	}
	// Two secrets cannot both come from stdin.
	if code, _, errs := h.runIn("a\nb\n", "webdav", "set", "--password", "-", "--passphrase", "-"); code != cli.ExitUsage || !strings.Contains(errs, "one secret") {
		t.Fatalf("two from stdin: exit %d %s", code, errs)
	}
}
