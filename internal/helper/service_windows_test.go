package helper

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

func TestWindowsOwnerCanOnlyQueryServiceProcess(t *testing.T) {
	owner := "S-1-5-21-1-2-3-1001"
	sd, err := processQueryDescriptor(owner)
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if dacl.AceCount != 3 {
		t.Fatalf("unexpected process ACL: %s", sd.String())
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	if err := windows.GetAce(dacl, 2, &ace); err != nil {
		t.Fatal(err)
	}
	if ace.Mask != windows.PROCESS_QUERY_LIMITED_INFORMATION || (*windows.SID)(unsafe.Pointer(&ace.SidStart)).String() != owner {
		t.Fatalf("unsafe owner process rights: %s", sd.String())
	}
	if _, err := processQueryDescriptor(owner + ")(A;;GA;;;WD)"); err == nil {
		t.Fatal("SID injection accepted")
	}
	tokenSD, err := windows.SecurityDescriptorFromString(primaryTokenSDDL)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkProtectedDescriptor(tokenSD, true); err != nil {
		t.Fatal(err)
	}
	acl, _, err := tokenSD.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if acl.AceCount != 2 {
		t.Fatal("primary token grants rights beyond SYSTEM/Administrators")
	}
}

func TestWindowsProtectedACL(t *testing.T) {
	for _, test := range []struct {
		name, sddl    string
		private, want bool
	}{
		{"private", privateSDDL, true, true},
		{"binary", binarySDDL, false, true},
		{"private cannot expose read", binarySDDL, true, false},
		{"user owned", "O:S-1-5-21-1-2-3-1001D:P(A;;FA;;;SY)(A;;FA;;;BA)", false, false},
		{"users write", "O:BAD:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;GW;;;BU)", false, false},
		{"users delete children", "O:BAD:P(A;;FA;;;SY)(A;;FA;;;BA)(A;;0x40;;;BU)", false, false},
		{"null DACL", "O:BAD:NO_ACCESS_CONTROL", false, false},
		{"inherit only", "O:BAD:P(A;;FA;;;SY)(A;;FA;;;BA)(A;IOCI;GW;;;CO)", false, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			sd, err := windows.SecurityDescriptorFromString(test.sddl)
			if err != nil {
				t.Fatal(err)
			}
			if err := checkProtectedDescriptor(sd, test.private); (err == nil) != test.want {
				t.Fatalf("accepted=%v want=%v: %v", err == nil, test.want, err)
			}
		})
	}
}

func TestWindowsRejectsJunctionInstallationTarget(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "target")
	junction := filepath.Join(dir, "junction")
	if err := os.Mkdir(target, 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", junction, target)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("create isolated test junction: %v %s", err, out)
	}
	h, err := lockProtected(junction, false)
	if err == nil {
		windows.CloseHandle(h)
		t.Fatal("junction installation target accepted")
	}
	if !strings.Contains(err.Error(), "reparse") {
		t.Fatalf("expected reparse rejection before ACL: %v", err)
	}
}

func TestWindowsOwnerConfiguration(t *testing.T) {
	good := windowsOwner{Label: Label, SID: "S-1-5-21-1-2-3-1001", Home: `C:\Users\Owner`, Version: "v1.2.3"}
	if err := good.validate(Label); err != nil {
		t.Fatal(err)
	}
	for _, home := range []string{`C:relative`, `\Users\owner`, `\\server\owner`, `\\?\C:\Users\Owner`, `C:\Users\Owner:stream`, "",
		`C:\`, `C:\Users\Owner\..`, `C:\Users\Owner\.`, `C:\Users\Owner.`, `C:\Users\Owner `, `C:\Users\\Owner`, `C:\Users\Owner\`, `C:/Users/Owner`} {
		o := good
		o.Home = home
		if o.validate(Label) == nil {
			t.Fatalf("accepted home %q", home)
		}
	}
	for _, sid := range []string{"", "SY", "S-1-5-18", "S-1-5-32-544", good.SID + ")(A;;GA;;;WD)"} {
		o := good
		o.SID = sid
		if o.validate(Label) == nil {
			t.Fatalf("accepted owner %q", sid)
		}
	}
	if good.validate(PreviewLabel) == nil {
		t.Fatal("accepted preview config in stable service")
	}
}

func TestWindowsOwnerHomeRejectsReparseAncestors(t *testing.T) {
	dir := t.TempDir()
	if err := validateOwnerHomeDirectory(dir); err != nil {
		t.Fatal(err)
	}
	target, junction := filepath.Join(dir, "target"), filepath.Join(dir, "junction")
	if err := os.MkdirAll(filepath.Join(target, "home"), 0700); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", junction, target).CombinedOutput(); err != nil {
		t.Fatalf("junction: %v %s", err, out)
	}
	if err := validateOwnerHomeDirectory(filepath.Join(junction, "home")); err == nil || !strings.Contains(err.Error(), "reparse") {
		t.Fatalf("reparse home accepted: %v", err)
	}
}

func TestWindowsServiceReportsPendingBeforePreparingAndTimesOut(t *testing.T) {
	changes := make(chan svc.Status, 16)
	requests := make(chan svc.ChangeRequest)
	preparedCanceled := make(chan struct{})
	reported := false
	s := windowsService{startupTimeout: 1200 * time.Millisecond,
		report: func(stage string, err error) { reported = stage == "startup failed" && err != nil },
		prepare: func(ctx context.Context) (Options, func(), error) {
			select {
			case status := <-changes:
				if status.State != svc.StartPending {
					t.Error("preparation started before START_PENDING")
				}
			default:
				t.Error("preparation started without reporting to SCM")
			}
			<-ctx.Done()
			close(preparedCanceled)
			return Options{}, nil, ctx.Err()
		}}
	specific, code := s.Execute(nil, requests, changes)
	if !specific || code != 2 || !reported {
		t.Fatalf("startup timeout not reported: %v %d %v", specific, code, reported)
	}
	select {
	case <-preparedCanceled:
	case <-time.After(time.Second):
		t.Fatal("preparation context was not canceled")
	}
	select {
	case status := <-changes:
		if status.State != svc.StartPending || status.CheckPoint == 0 {
			t.Fatalf("missing startup progress: %+v", status)
		}
	default:
		t.Fatal("startup progress was not reported")
	}
}

type fakeWindowsService struct {
	state                  svc.State
	controls               int
	queryErr, errorControl error
	neverStops             bool
	pendingReads           int
}

func (s *fakeWindowsService) Query() (svc.Status, error) {
	state := s.state
	if s.pendingReads > 0 {
		s.pendingReads--
		if s.pendingReads == 0 {
			s.state = svc.Running
		}
	}
	return svc.Status{State: state}, s.queryErr
}
func (s *fakeWindowsService) Control(c svc.Cmd) (svc.Status, error) {
	s.controls++
	if c != svc.Stop {
		panic("unexpected service control")
	}
	if s.state == svc.StartPending {
		return svc.Status{State: s.state}, errors.New("service cannot accept STOP while starting")
	}
	if s.errorControl == nil && !s.neverStops {
		s.state = svc.Stopped
	}
	return svc.Status{State: s.state}, s.errorControl
}

func TestWindowsWaitsForStoppedBeforeReplacingExecutable(t *testing.T) {
	starting := &fakeWindowsService{state: svc.StartPending, pendingReads: 2}
	if err := stopWindowsService(starting); err != nil || starting.controls != 1 || starting.state != svc.Stopped {
		t.Fatalf("startup stop/rollback: %+v %v", starting, err)
	}
	for _, state := range []svc.State{svc.Stopped, svc.Running} {
		s := &fakeWindowsService{state: state}
		if err := stopWindowsService(s); err != nil {
			t.Fatal(err)
		}
		want := 0
		if state == svc.Running {
			want = 1
		}
		if s.controls != want {
			t.Fatalf("stop requests=%d want=%d", s.controls, want)
		}
	}
	for _, s := range []*fakeWindowsService{
		{state: svc.Running, queryErr: errors.New("query denied")},
		{state: svc.Running, errorControl: errors.New("stop denied")},
		{state: svc.StopPending, neverStops: true},
		{state: svc.Running, neverStops: true},
	} {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if stopServiceContext(ctx, s) == nil {
			t.Fatal("replacement authorized without stopped state")
		}
	}
}

func TestWindowsM1ConfigGateRunsBeforePathProcessing(t *testing.T) {
	f := &filtered{beforeConfig: windowsConfigPolicy}
	// An invalid JSON plus nil core/home proves the gate runs before both
	// Sanitize and the actual core, not merely before opening a TUN device.
	for _, op := range []func([]byte) error{f.Check, f.Start} {
		if err := op([]byte("not config")); err == nil || !strings.Contains(err.Error(), "not available") {
			t.Fatalf("M1 gate bypassed: %v", err)
		}
	}
}

func TestWindowsInstallerRejectsCLIOrTestExecutable(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if validateAppImage(exe) == nil {
		t.Fatal("test exe accepted as service App")
	}
}

func TestWindowsAuthenticatedContextStillCannotActivateCore(t *testing.T) {
	ctx, _, _ := authenticatedTestContext(t, "authenticated test peer")
	calls := 0
	f := &filtered{Core: &fakeCore{}, requireConfigAuth: true, beforeConfig: windowsConfigPolicy, prepare: func(context.Context, []byte) (preparedConfig, error) { calls++; return preparedConfig{}, nil }}
	for _, run := range []func(context.Context, []byte) error{f.CheckContext, f.StartContext} {
		if err := run(ctx, []byte(`{}`)); err == nil || !strings.Contains(err.Error(), "not available") {
			t.Fatal("Windows activation gate bypassed", err)
		}
	}
	if calls != 0 {
		t.Fatal("closed Windows gate reached file preparation")
	}
}
