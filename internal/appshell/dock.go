package appshell

import "sync"

// DockAction is what the app does to its macOS Dock icon.
type DockAction int

const (
	DockNone DockAction = iota
	// DockHide: the accessory activation policy (menu bar icon only).
	DockHide
	// DockShow: the regular policy again, the window staying as it is.
	DockShow
	// DockShowFront: the regular policy, then activate the app and bring
	// the window up, in a later turn of the main thread (activating in
	// the turn that changes the policy can leave the window behind other
	// apps).
	DockShowFront
)

// Dock decides when the macOS Dock icon shows, for the "hide the Dock
// icon when the window is closed" setting. It only decides; the app does
// the action on the main thread. Safe for concurrent use; it never waits.
type Dock struct {
	mu     sync.Mutex
	hidden bool // the app's icon is hidden (it applied DockHide)
}

// Start is the app starting: silent (no window) with the setting on
// starts without the icon. The app passes the result's policy when it
// creates the application.
func (d *Dock) Start(on, silent bool) DockAction {
	d.mu.Lock()
	defer d.mu.Unlock()
	if on && silent {
		d.hidden = true
		return DockHide
	}
	return DockNone
}

// WindowGone is the window closing or hiding, with the setting as it is
// now.
func (d *Dock) WindowGone(on bool) DockAction {
	d.mu.Lock()
	defer d.mu.Unlock()
	if on && !d.hidden {
		d.hidden = true
		return DockHide
	}
	return DockNone
}

// WindowShown is the window about to be shown (menu bar menu, shortcut,
// reopen, link, second launch): the icon comes back if it was hidden.
func (d *Dock) WindowShown() DockAction {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.hidden {
		d.hidden = false
		return DockShowFront
	}
	return DockNone
}

// SettingChanged is the setting turned on or off. Turning it on changes
// nothing until the window next closes; turning it off while the icon is
// hidden brings the icon back, without showing the window.
func (d *Dock) SettingChanged(on bool) DockAction {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !on && d.hidden {
		d.hidden = false
		return DockShow
	}
	return DockNone
}

// Hidden reports whether the icon is hidden.
func (d *Dock) Hidden() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.hidden
}
