// Package hotkey manages desktop shortcuts without depending on a GUI toolkit.
package hotkey

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Actions is also the stable order used when restoring saved shortcuts.
var Actions = []string{"mode_rule", "mode_global", "mode_direct", "system_proxy", "tun", "window"}

// Backend is implemented by the desktop application's global shortcut manager.
type Backend interface {
	Register(string, func()) error
	Unregister(string) error
}

// View separates the saved preference from the shortcuts currently active.
type View struct {
	Supported    bool                `json:"supported"`
	Ready        bool                `json:"ready"`
	Bindings     map[string]string   `json:"bindings"`
	Active       map[string]string   `json:"active"`
	Errors       map[string]string   `json:"errors"` // Registration/configuration errors only.
	ActionErrors map[string]string   `json:"action_errors,omitempty"`
	Warnings     map[string][]string `json:"warnings,omitempty"`
}

// Result keeps successful actions' notices separate from action failures.
type Result struct {
	Warnings []string
}

// Normalize accepts an intentionally small, portable subset of Wails accelerators.
// A non-Shift modifier is required so ordinary typing cannot trigger an action.
func Normalize(raw, platform string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", nil
	}
	parts := strings.Split(raw, "+")
	mods := map[string]bool{}
	for _, part := range parts[:len(parts)-1] {
		var mod string
		switch strings.ToLower(strings.TrimSpace(part)) {
		case "ctrl", "control":
			mod = "Ctrl"
		case "cmd", "command", "super", "win":
			mod = "Super"
		case "cmdorctrl":
			mod = "Ctrl"
			if platform == "darwin" {
				mod = "Super"
			}
		case "alt", "option":
			mod = "Alt"
		case "shift":
			mod = "Shift"
		default:
			return "", fmt.Errorf("unknown modifier %q", part)
		}
		if mods[mod] {
			return "", fmt.Errorf("repeated modifier %s", mod)
		}
		mods[mod] = true
	}
	if !mods["Ctrl"] && !mods["Super"] && !mods["Alt"] {
		return "", fmt.Errorf("include Command/Windows, Control or Alt/Option")
	}
	key := strings.ToUpper(strings.TrimSpace(parts[len(parts)-1]))
	valid := len(key) == 1 && (key[0] >= 'A' && key[0] <= 'Z' || key[0] >= '0' && key[0] <= '9')
	if strings.HasPrefix(key, "F") {
		n, err := strconv.Atoi(key[1:])
		valid = valid || err == nil && n >= 1 && n <= 20 && key == "F"+strconv.Itoa(n)
	}
	named := map[string]string{"SPACE": "Space", "ENTER": "Enter", "RETURN": "Enter", "TAB": "Tab",
		"ESC": "Escape", "ESCAPE": "Escape", "UP": "Up", "DOWN": "Down", "LEFT": "Left", "RIGHT": "Right",
		"HOME": "Home", "END": "End", "PAGEUP": "Page Up", "PAGE UP": "Page Up", "PAGEDOWN": "Page Down", "PAGE DOWN": "Page Down"}
	if name, ok := named[key]; ok {
		key, valid = name, true
	}
	if !valid {
		return "", fmt.Errorf("use A–Z, 0–9, F1–F20 or a navigation key")
	}
	out := []string{}
	for _, mod := range []string{"Super", "Ctrl", "Alt", "Shift"} {
		if mods[mod] {
			out = append(out, mod)
		}
	}
	return strings.Join(append(out, key), "+"), nil
}

// Manager serializes registrations and preference writes. Failed edits preserve
// the previous binding; startup failures leave a saved binding inactive with a reason.
type Manager struct {
	mu       sync.Mutex
	backend  Backend
	platform string
	save     func(map[string]string) error
	run      func(string) (Result, error)
	view     View
	running  map[string]bool
	last     map[string]time.Time
	closed   atomic.Bool
}

func New(backend Backend, platform string, saved map[string]string, save func(map[string]string) error, run func(string) (Result, error)) *Manager {
	return &Manager{backend: backend, platform: platform, save: save, run: run,
		running: map[string]bool{}, last: map[string]time.Time{},
		view: View{Supported: backend != nil, Bindings: maps.Clone(saved), Active: map[string]string{}, Errors: map[string]string{},
			ActionErrors: map[string]string{}, Warnings: map[string][]string{}}}
}

// Supported is immutable and stays responsive while a preference write waits
// for the daemon. The app's capability/restart probe must not take that lock.
func (m *Manager) Supported() bool { return m.backend != nil }

func (m *Manager) View() View {
	m.mu.Lock()
	defer m.mu.Unlock()
	v := m.view
	v.Bindings, v.Active, v.Errors = maps.Clone(v.Bindings), maps.Clone(v.Active), maps.Clone(v.Errors)
	v.ActionErrors, v.Warnings = maps.Clone(v.ActionErrors), maps.Clone(v.Warnings)
	for action, warnings := range v.Warnings {
		v.Warnings[action] = slices.Clone(warnings)
	}
	if v.Bindings == nil {
		v.Bindings = map[string]string{}
	}
	return v
}

// Start must run after the native app starts, so OS registration failures are
// returned synchronously rather than lost in Wails' pre-start pending queue.
func (m *Manager) Start() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed.Load() || m.view.Ready || !m.view.Supported {
		return
	}
	m.view.Ready = true
	for _, action := range Actions {
		combo, err := Normalize(m.view.Bindings[action], m.platform)
		if combo == "" && err == nil {
			continue
		}
		if err == nil {
			err = m.backend.Register(combo, m.callback(action, combo))
		}
		if err != nil {
			m.view.Errors[action] = err.Error()
		} else {
			m.view.Active[action] = combo
		}
	}
}

func (m *Manager) Set(action, raw string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed.Load() || !m.view.Supported || !m.view.Ready {
		return fmt.Errorf("global shortcuts are not available in this session")
	}
	if !slices.Contains(Actions, action) {
		return fmt.Errorf("unknown shortcut action %q", action)
	}
	combo, err := Normalize(raw, m.platform)
	if err != nil {
		return err
	}
	for other, raw := range m.view.Bindings {
		if !slices.Contains(Actions, other) {
			continue // Preserve a newer version's preferences without reserving its keys.
		}
		normal, _ := Normalize(raw, m.platform)
		if other != action && combo != "" && normal == combo {
			return fmt.Errorf("shortcut already assigned to %s", other)
		}
	}
	old := m.view.Active[action]
	if combo != "" && combo != old {
		if err := m.backend.Register(combo, m.callback(action, combo)); err != nil {
			return err
		}
	}
	next := maps.Clone(m.view.Bindings)
	if next == nil {
		next = map[string]string{}
	}
	delete(next, action)
	if combo != "" {
		next[action] = combo
	}
	if err := m.save(next); err != nil {
		if combo != "" && combo != old {
			_ = m.backend.Unregister(combo)
		}
		return fmt.Errorf("save shortcut: %w", err)
	}
	m.view.Bindings = next
	delete(m.view.Active, action)
	delete(m.view.Errors, action)
	delete(m.view.ActionErrors, action)
	delete(m.view.Warnings, action)
	if combo != "" {
		m.view.Active[action] = combo
	}
	if old != "" && old != combo {
		if err := m.backend.Unregister(old); err != nil {
			// The old callback is now gated off even if native removal failed.
			m.view.Errors[action] = "release previous shortcut: " + err.Error()
		}
	}
	return nil
}

// Stop rejects new dispatch; it does not wait for already running actions.
// The native application releases registrations during its own shutdown.
func (m *Manager) Stop() { m.closed.Store(true) }

func (m *Manager) callback(action, combo string) func() {
	return func() {
		m.mu.Lock()
		if m.closed.Load() || m.view.Active[action] != combo || m.running[action] || time.Since(m.last[action]) < 400*time.Millisecond {
			m.mu.Unlock()
			return
		}
		m.running[action], m.last[action] = true, time.Now()
		m.mu.Unlock()
		result, err := m.run(action)
		m.mu.Lock()
		defer m.mu.Unlock()
		m.running[action] = false
		if err != nil {
			m.view.ActionErrors[action] = err.Error()
		} else {
			delete(m.view.ActionErrors, action)
		}
		if len(result.Warnings) != 0 {
			m.view.Warnings[action] = slices.Clone(result.Warnings)
		} else {
			delete(m.view.Warnings, action)
		}
	}
}
