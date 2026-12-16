package cli

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/server"
)

// cliFakeSystem is enough machine for the CLI: nothing is installed, and
// what install does is recorded.
type cliFakeSystem struct {
	root, systemd bool
	files         map[string]string
	ran           []string
}

func (f *cliFakeSystem) Root() bool                    { return f.root }
func (f *cliFakeSystem) Systemd() bool                 { return f.systemd }
func (f *cliFakeSystem) UserExists(string) bool        { return false }
func (f *cliFakeSystem) Exists(p string) bool          { _, ok := f.files[p]; return ok }
func (f *cliFakeSystem) Remove(p string) error         { delete(f.files, p); return nil }
func (f *cliFakeSystem) RemoveAll(string) error        { return nil }
func (f *cliFakeSystem) MakeHome(string, string) error { return nil }
func (f *cliFakeSystem) ReadFile(p string) ([]byte, error) {
	if v, ok := f.files[p]; ok {
		return []byte(v), nil
	}
	return nil, os.ErrNotExist
}
func (f *cliFakeSystem) WriteFile(p string, b []byte, _ os.FileMode) error {
	f.files[p] = string(b)
	return nil
}
func (f *cliFakeSystem) InstallBinary(_, dst string) error { f.files[dst] = "bin"; return nil }
func (f *cliFakeSystem) SetWebPassword(home, pw string) error {
	f.files[home+"/web-password"] = pw
	return nil
}
func (f *cliFakeSystem) Run(name string, args ...string) (string, error) {
	f.ran = append(f.ran, name+" "+strings.Join(args, " "))
	return "", nil
}

func fakeServer(t *testing.T, sys *cliFakeSystem) {
	t.Helper()
	oldSys, oldOS := serverSystem, serverGOOS
	serverSystem, serverGOOS = func() server.System { return sys }, "linux"
	t.Cleanup(func() { serverSystem, serverGOOS = oldSys, oldOS })
}

func runServer(t *testing.T, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var out, errb strings.Builder
	code := Main(append([]string{"--home", t.TempDir()}, args...), strings.NewReader(stdin), &out, &errb)
	return code, out.String(), errb.String()
}

func TestServerInstallDryRun(t *testing.T) {
	sys := &cliFakeSystem{files: map[string]string{}} // not root, no systemd
	fakeServer(t, sys)
	code, out, errs := runServer(t, "", "server", "install", "--dry-run")
	if code != ExitDryRun {
		t.Fatalf("exit %d: %s", code, errs)
	}
	var r struct {
		Action   string
		DryRun   bool `json:"dry_run"`
		Unit     string
		Warnings []string
		Steps    []struct{ Do string }
	}
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(err)
	}
	if r.Action != "install" || !r.DryRun || !strings.Contains(r.Unit, "--web-addr 0.0.0.0:9099 --server") || len(r.Steps) == 0 {
		t.Fatalf("%+v", r)
	}
	if len(sys.ran) != 0 || len(sys.files) != 0 {
		t.Fatalf("dry run changed the system: %v %v", sys.ran, sys.files)
	}
	joined := strings.Join(r.Warnings, "\n")
	for _, want := range []string{"plain HTTP", "asks for the web password", "systemd"} {
		if !strings.Contains(joined, want) {
			t.Errorf("no warning about %q: %v", want, r.Warnings)
		}
	}
}

func TestServerInstallRefusals(t *testing.T) {
	sys := &cliFakeSystem{files: map[string]string{}, systemd: true}
	fakeServer(t, sys)
	// Not root.
	if code, _, errs := runServer(t, "", "server", "install"); code != ExitAuth || !strings.Contains(errs, "sudo") {
		t.Fatalf("not root: %d %s", code, errs)
	}
	sys.root = true
	// No password, none on stdin, not a terminal.
	code, _, errs := runServer(t, "", "server", "install")
	if code != ExitInvalid || !strings.Contains(errs, "server.password_required") {
		t.Fatalf("no password: %d %s", code, errs)
	}
	if len(sys.ran) != 0 {
		t.Fatalf("changed the system: %v", sys.ran)
	}
	// Not Linux.
	serverGOOS = "darwin"
	if code, _, _ := runServer(t, "", "server", "install", "--dry-run"); code != ExitUnsupported {
		t.Fatalf("darwin: %d", code)
	}
}

func TestServerInstallWithPasswordStdin(t *testing.T) {
	sys := &cliFakeSystem{files: map[string]string{}, systemd: true, root: true}
	fakeServer(t, sys)
	code, out, errs := runServer(t, "s3cret\n", "server", "install", "--password-stdin", "--home-dir", "/srv/linker")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errs)
	}
	if sys.files["/srv/linker/web-password"] != "s3cret" || !strings.Contains(sys.files[server.UnitPath], "--home /srv/linker") {
		t.Fatalf("files %v", sys.files)
	}
	if strings.Contains(out, "s3cret") || strings.Contains(errs, "s3cret") {
		t.Fatal("the password was printed")
	}
	// Again: an upgrade that keeps /srv/linker.
	code, out, _ = runServer(t, "", "server", "install", "--dry-run")
	if code != ExitDryRun || !strings.Contains(out, `"action": "upgrade"`) || !strings.Contains(out, "/srv/linker") {
		t.Fatalf("upgrade: %d %s", code, out)
	}
	if code, out, _ := runServer(t, "", "server", "status"); code != 0 || !strings.Contains(out, `"installed": true`) {
		t.Fatalf("status: %s", out)
	}
	if code, out, _ := runServer(t, "", "server", "uninstall", "--dry-run"); code != ExitDryRun || !strings.Contains(out, "remove unit") {
		t.Fatalf("uninstall: %s", out)
	}
}
