package appshell

import (
	"errors"
	"strings"
	"testing"

	"github.com/chenhg5/linker/internal/elevation"
)

// fakeSM is SMAppService: register moves it to next.
type fakeSM struct {
	status      string
	next        string
	registerErr error
	// statusAfterErr: a failed register still moves the state to next.
	statusAfterErr bool
	registered     int
	opened         int
}

func (f *fakeSM) Status() string { return f.status }
func (f *fakeSM) Register() error {
	f.registered++
	if f.registerErr != nil {
		if f.statusAfterErr {
			f.status = f.next
		}
		return f.registerErr
	}
	f.status = f.next
	return nil
}
func (f *fakeSM) OpenSettings() { f.opened++ }

func TestHelperInstall(t *testing.T) {
	for _, c := range []struct {
		name                        string
		sm                          *fakeSM
		restartErr                  error
		want                        error
		legacy, register, open, rst int
	}{
		{name: "older macOS: password install", sm: nil, legacy: 1},
		{name: "never registered, reported not found: registers", sm: &fakeSM{status: HelperNotFound, next: HelperRequiresApproval}, want: elevation.ErrApprovalNeeded, register: 1, open: 1},
		{name: "not found and registering fails: password install", sm: &fakeSM{status: HelperNotFound, registerErr: errors.New("Invalid argument")}, legacy: 1, register: 1},
		{name: "first time, approved at once", sm: &fakeSM{status: HelperNotRegistered, next: HelperEnabled}, register: 1},
		{name: "first time, waits for approval", sm: &fakeSM{status: HelperNotRegistered, next: HelperRequiresApproval}, want: elevation.ErrApprovalNeeded, register: 1, open: 1},
		{name: "registering refused: password install", sm: &fakeSM{status: HelperNotRegistered, registerErr: errors.New("Operation not permitted")}, legacy: 1, register: 1},
		{name: "register says approval needed (an error, status requires approval)", sm: &fakeSM{status: HelperNotRegistered, next: HelperRequiresApproval, registerErr: errors.New("Operation not permitted"), statusAfterErr: true}, want: elevation.ErrApprovalNeeded, register: 1, open: 1},
		{name: "registered but not found after: password install", sm: &fakeSM{status: HelperNotRegistered, next: HelperNotFound}, legacy: 1, register: 1},
		{name: "still waiting for approval", sm: &fakeSM{status: HelperRequiresApproval}, want: elevation.ErrApprovalNeeded, open: 1},
		{name: "enabled: an update restarts it, no password", sm: &fakeSM{status: HelperEnabled}, rst: 1},
		{name: "enabled, not answering: launchd starts it", sm: &fakeSM{status: HelperEnabled}, restartErr: ErrHelperNotAnswering, rst: 1},
	} {
		legacy, rst := 0, 0
		h := HelperInstall{
			Legacy:  func() error { legacy++; return nil },
			Restart: func() error { rst++; return c.restartErr },
		}
		if c.sm != nil {
			h.Service = c.sm
		}
		err := h.Install()
		if !errors.Is(err, c.want) || (c.want == nil && err != nil) {
			t.Errorf("%s: error %v, want %v", c.name, err, c.want)
		}
		reg, open := 0, 0
		if c.sm != nil {
			reg, open = c.sm.registered, c.sm.opened
		}
		if legacy != c.legacy || reg != c.register || open != c.open || rst != c.rst {
			t.Errorf("%s: legacy %d register %d open %d restart %d", c.name, legacy, reg, open, rst)
		}
	}
}

// A refused restart (once a minute) is said, not swallowed.
func TestHelperInstallRestartRefused(t *testing.T) {
	h := HelperInstall{Service: &fakeSM{status: HelperEnabled}, Legacy: func() error { t.Fatal("password install"); return nil },
		Restart: func() error { return errors.New("the Linker Helper restarted 10s ago; try again in 50s") }}
	if err := h.Install(); err == nil || !strings.Contains(err.Error(), "try again") {
		t.Fatalf("error %v", err)
	}
}
