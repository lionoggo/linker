package hotkey

import (
	"errors"
	"maps"
	"strings"
	"sync/atomic"
	"testing"
)

type fakeBackend struct {
	keys map[string]func()
	fail string
}

func (b *fakeBackend) Register(key string, fn func()) error {
	if key == b.fail || b.keys[key] != nil {
		return errors.New("shortcut is already registered by another application")
	}
	b.keys[key] = fn
	return nil
}

func (b *fakeBackend) Unregister(key string) error { delete(b.keys, key); return nil }

func TestNormalize(t *testing.T) {
	for _, tc := range []struct{ raw, os, want string }{
		{"", "darwin", ""}, {"  ", "windows", ""},
		{"Command+Shift+l", "darwin", "Super+Shift+L"},
		{"alt+control+f12", "windows", "Ctrl+Alt+F12"},
		{"Option+CmdOrCtrl+1", "darwin", "Super+Alt+1"},
		{"CmdOrCtrl+1", "linux", "Ctrl+1"},
		{"Ctrl+Return", "windows", "Ctrl+Enter"},
		{"Ctrl+PageDown", "linux", "Ctrl+Page Down"},
	} {
		got, err := Normalize(tc.raw, tc.os)
		if err != nil || got != tc.want {
			t.Errorf("%s: got %q, %v; want %q", tc.raw, got, err, tc.want)
		}
	}
	for _, raw := range []string{"L", "Shift+L", "Cmd+", "Fn+X", "Alt+F21", "Ctrl+Ctrl+L", "Ctrl+Alt++", "Ctrl+F01", "Ctrl+é"} {
		if _, err := Normalize(raw, "darwin"); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
}

func TestEditFailurePreservesBindingAndClearReleases(t *testing.T) {
	b := &fakeBackend{keys: map[string]func(){}}
	saved := map[string]string{}
	failSave := false
	runs := 0
	m := New(b, "darwin", nil, func(v map[string]string) error {
		if failSave {
			return errors.New("disk full")
		}
		saved = maps.Clone(v)
		return nil
	}, func(string) (Result, error) { runs++; return Result{}, nil })
	m.Start()
	if len(b.keys) != 0 || len(m.View().Bindings) != 0 {
		t.Fatal("defaults registered a shortcut")
	}
	if err := m.Set("window", "Cmd+Shift+L"); err != nil {
		t.Fatal(err)
	}
	old := "Super+Shift+L"
	callback := b.keys[old]
	if saved["window"] != old {
		t.Fatal(saved)
	}
	for _, tc := range []struct{ action, key string }{
		{"window", "Shift+A"}, {"unknown", "Ctrl+L"},
		{"mode_rule", "Cmd+Shift+L"},
	} {
		if m.Set(tc.action, tc.key) == nil || m.View().Active["window"] != old {
			t.Fatal("invalid edit changed the active binding")
		}
	}
	b.fail = "Ctrl+K"
	if m.Set("window", "Ctrl+K") == nil || m.View().Active["window"] != old || saved["window"] != old {
		t.Fatal("native conflict lost the original binding")
	}
	failSave = true
	if m.Set("window", "Ctrl+J") == nil || len(b.keys) != 1 || b.keys[old] == nil {
		t.Fatal("save failure did not roll registration back")
	}
	failSave = false
	callback()
	if runs != 1 {
		t.Fatal("shortcut did not execute")
	}
	if err := m.Set("window", ""); err != nil || len(b.keys) != 0 || len(saved) != 0 {
		t.Fatal("clear did not release and persist", err)
	}
	m.last["window"] = m.last["window"].Add(-10e9)
	callback()
	if runs != 1 {
		t.Fatal("a queued callback fired after clear")
	}
}

func TestStartupFailuresStayVisibleAndCanBeRetried(t *testing.T) {
	b := &fakeBackend{keys: map[string]func(){}, fail: "Ctrl+K"}
	m := New(b, "windows", map[string]string{"window": "Ctrl+K", "tun": "Shift+L"}, func(map[string]string) error { return nil }, func(string) (Result, error) { return Result{}, errors.New("helper unavailable") })
	m.Start()
	m.Start() // Does not register twice.
	v := m.View()
	if len(v.Errors) != 2 || len(v.Active) != 0 || len(v.Bindings) != 2 {
		t.Fatal(v)
	}
	delete(v.Errors, "window")
	if m.View().Errors["window"] == "" {
		t.Fatal("View exposed mutable state")
	}
	b.fail = ""
	if err := m.Set("window", "Ctrl+K"); err != nil || m.View().Errors["window"] != "" {
		t.Fatal("retry failed", err)
	}
	b.keys["Ctrl+K"]()
	if !strings.Contains(m.View().ActionErrors["window"], "helper unavailable") || m.View().Errors["window"] != "" {
		t.Fatal("action failure was not exposed")
	}
	if err := m.Set("tun", ""); err != nil || m.View().Errors["tun"] != "" {
		t.Fatal("cannot clear a corrupt saved preference")
	}
}

func TestUnknownSavedActionsDoNotReserveKeys(t *testing.T) {
	b := &fakeBackend{keys: map[string]func(){}}
	var saved map[string]string
	m := New(b, "darwin", map[string]string{"future_action": "Cmd+L"}, func(v map[string]string) error {
		saved = maps.Clone(v)
		return nil
	}, func(string) (Result, error) { return Result{}, nil })
	m.Start()
	if len(b.keys) != 0 {
		t.Fatal("registered an unknown action")
	}
	if err := m.Set("window", "Cmd+L"); err != nil {
		t.Fatal("unknown preference reserved a key", err)
	}
	if saved["future_action"] != "Cmd+L" || saved["window"] != "Super+L" {
		t.Fatal("lost forward-compatible preferences", saved)
	}
}

func TestWarningsAndActionFailuresDoNotInvalidateRegistration(t *testing.T) {
	b := &fakeBackend{keys: map[string]func(){}}
	result := Result{Warnings: []string{"the core is not running"}}
	var actionErr error
	m := New(b, "darwin", nil, func(map[string]string) error { return nil }, func(string) (Result, error) {
		return result, actionErr
	})
	m.Start()
	if err := m.Set("system_proxy", "Ctrl+P"); err != nil {
		t.Fatal(err)
	}
	callback := b.keys["Ctrl+P"]
	callback()
	v := m.View()
	if len(v.Errors) != 0 || len(v.ActionErrors) != 0 || v.Active["system_proxy"] != "Ctrl+P" || len(v.Warnings["system_proxy"]) != 1 {
		t.Fatal("warning was treated as a failed action/registration", v)
	}
	v.Warnings["system_proxy"][0] = "changed view"
	result.Warnings[0] = "changed return value"
	if m.View().Warnings["system_proxy"][0] != "the core is not running" {
		t.Fatal("warning slices were not copied")
	}
	result, actionErr = Result{}, errors.New("action unavailable")
	m.last["system_proxy"] = m.last["system_proxy"].Add(-10e9)
	callback()
	v = m.View()
	if v.Errors["system_proxy"] != "" || v.ActionErrors["system_proxy"] != "action unavailable" || v.Active["system_proxy"] != "Ctrl+P" || len(v.Warnings) != 0 {
		t.Fatal("action failure invalidated the key or kept a stale warning", v)
	}
	m.view.Errors["system_proxy"] = "could not release a previous key"
	actionErr = nil
	m.last["system_proxy"] = m.last["system_proxy"].Add(-10e9)
	callback()
	if len(m.View().ActionErrors) != 0 || m.View().Errors["system_proxy"] == "" {
		t.Fatal("successful action cleared a registration issue or kept an action failure")
	}
	if err := m.Set("system_proxy", ""); err != nil || len(m.View().ActionErrors) != 0 || len(m.View().Warnings) != 0 || len(m.View().Errors) != 0 {
		t.Fatal("clear kept old feedback", err)
	}
}

func TestDifferentActionsDoNotShareDebounce(t *testing.T) {
	b := &fakeBackend{keys: map[string]func(){}}
	var ran []string
	m := New(b, "darwin", nil, func(map[string]string) error { return nil }, func(action string) (Result, error) {
		ran = append(ran, action)
		return Result{}, nil
	})
	m.Start()
	for action, key := range map[string]string{"mode_rule": "Ctrl+R", "mode_global": "Ctrl+G"} {
		if err := m.Set(action, key); err != nil {
			t.Fatal(err)
		}
	}
	b.keys["Ctrl+R"]()
	b.keys["Ctrl+G"]()
	if len(ran) != 2 || ran[0] != "mode_rule" || ran[1] != "mode_global" {
		t.Fatal("different actions shared debounce", ran)
	}
}

func TestUnavailableDoesNotRegister(t *testing.T) {
	m := New(nil, "linux", nil, nil, nil)
	m.Start()
	if m.View().Supported || m.Set("window", "Ctrl+K") == nil {
		t.Fatal("unsupported session accepted a shortcut")
	}
}

func TestDispatchDoesNotRepeatActionAndRejectsNewWorkAfterStop(t *testing.T) {
	b := &fakeBackend{keys: map[string]func(){}}
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var runs atomic.Int32
	m := New(b, "darwin", nil, func(map[string]string) error { return nil }, func(string) (Result, error) {
		runs.Add(1)
		close(entered)
		<-release
		return Result{}, nil
	})
	m.Start()
	if err := m.Set("window", "Cmd+L"); err != nil {
		t.Fatal(err)
	}
	callback := b.keys["Super+L"]
	go func() { callback(); close(done) }()
	<-entered
	callback() // Key repeat while an action is running is discarded.
	if runs.Load() != 1 {
		t.Fatal("overlapping actions")
	}
	m.Stop()
	close(release)
	<-done
	m.last["window"] = m.last["window"].Add(-10e9)
	callback()
	if runs.Load() != 1 || m.Set("window", "Cmd+K") == nil {
		t.Fatal("accepted shortcut work during shutdown")
	}
}

func TestWindowRemainsAvailableDuringSlowCoreAction(t *testing.T) {
	b := &fakeBackend{keys: map[string]func(){}}
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var windows atomic.Int32
	m := New(b, "darwin", nil, func(map[string]string) error { return nil }, func(action string) (Result, error) {
		if action == "tun" {
			close(entered)
			<-release
		} else {
			windows.Add(1)
		}
		return Result{}, nil
	})
	m.Start()
	for action, key := range map[string]string{"tun": "Cmd+T", "window": "Cmd+L"} {
		if err := m.Set(action, key); err != nil {
			t.Fatal(err)
		}
	}
	go func() { b.keys["Super+T"](); close(done) }()
	<-entered
	b.keys["Super+L"]()
	close(release)
	<-done
	if windows.Load() != 1 {
		t.Fatal("slow enhanced-mode action disabled the window shortcut")
	}
}
