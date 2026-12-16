package jumplist

import (
	"errors"
	"os"
	"testing"

	"github.com/chenhg5/linker/internal/i18n"
)

// skipUnavailable skips when this Windows has no shell jump lists (Server
// Core and other systems without the shell's COM classes).
func skipUnavailable(t *testing.T, err error) {
	t.Helper()
	if errors.Is(err, ErrUnavailable) {
		t.Skipf("shell jump lists unavailable on this system: %v", err)
	}
	// A session without an interactive shell (some CI runners) may refuse
	// to write the list. That says nothing about the code: skip, and say so.
	var he *hresultError
	if errors.As(err, &he) && he.hr == eAccessDenied {
		t.Skipf("this session may not write jump lists (E_ACCESSDENIED): %v", err)
	}
}

// Set writes a real list for an AppUserModelID no app uses, pointing at
// the test binary, and Clear deletes it again, in every language and with
// the separator.
func TestSetClear(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = Clear(testAppID) })
	for _, lang := range []i18n.Lang{i18n.En, i18n.Zh, i18n.ZhTW} {
		err := Set(testAppID, exe, Tasks(lang, "Linker Test"))
		skipUnavailable(t, err)
		if err != nil {
			t.Fatalf("Set (%s): %v", lang, err)
		}
	}
	// An empty list replaces the tasks.
	if err := Set(testAppID, exe, nil); err != nil {
		t.Fatalf("Set with no tasks: %v", err)
	}
	if err := Clear(testAppID); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	// Clearing a list that is gone is fine too.
	if err := Clear(testAppID); err != nil {
		t.Fatalf("Clear again: %v", err)
	}
}

// COM is set up and torn down on each call's own thread: calls in a row,
// and at once, all work.
func TestCOMTwice(t *testing.T) {
	for i := range 2 {
		err := withCOM(func() error { return nil })
		if err != nil {
			t.Fatalf("withCOM #%d: %v", i+1, err)
		}
		err = withCOM(func() error {
			list, err := create(&clsidDestinationList, &iidICustomDestinationList)
			if err != nil {
				return err
			}
			release(list)
			return nil
		})
		skipUnavailable(t, err)
		if err != nil {
			t.Fatalf("create #%d: %v", i+1, err)
		}
	}
	errs := make(chan error, 4)
	for range cap(errs) {
		go func() { errs <- Clear(testAppID) }()
	}
	for range cap(errs) {
		if err := <-errs; err != nil {
			skipUnavailable(t, err)
			t.Errorf("concurrent Clear: %v", err)
		}
	}
}

func TestHRESULTError(t *testing.T) {
	for hr, unavailable := range map[uint32]bool{
		regdbEClassNotReg: true,
		coEClassString:    true,
		0x80070005:        false, // E_ACCESSDENIED
	} {
		err := error(&hresultError{op: "x", hr: hr})
		if errors.Is(err, ErrUnavailable) != unavailable {
			t.Errorf("0x%08X: unavailable = %v", hr, !unavailable)
		}
	}
	if err := check("x")(1, 0, 0); err != nil { // S_FALSE
		t.Errorf("S_FALSE is an error: %v", err)
	}
	if err := check("x")(0x80004005, 0, 0); err == nil { // E_FAIL
		t.Error("E_FAIL is not an error")
	}
}
