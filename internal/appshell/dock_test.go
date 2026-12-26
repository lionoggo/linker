package appshell

import "testing"

func TestDock(t *testing.T) {
	// Off (the default): the icon never goes.
	var off Dock
	if off.Start(false, true) != DockNone || off.WindowGone(false) != DockNone || off.WindowShown() != DockNone {
		t.Fatal("off: the icon changed")
	}

	// On: closing hides it once; showing brings it back, to the front.
	var d Dock
	if d.Start(true, false) != DockNone {
		t.Fatal("a start with the window keeps the icon")
	}
	if d.WindowGone(true) != DockHide || !d.Hidden() {
		t.Fatal("close: not hidden")
	}
	if d.WindowGone(true) != DockNone {
		t.Fatal("a second close hides again")
	}
	if d.WindowShown() != DockShowFront || d.Hidden() {
		t.Fatal("show: not back")
	}
	if d.WindowShown() != DockNone {
		t.Fatal("a show with the icon there changes the policy")
	}

	// Started silently with it on: no icon from the start.
	var s Dock
	if s.Start(true, true) != DockHide || !s.Hidden() {
		t.Fatal("silent start: icon shown")
	}
	if s.WindowShown() != DockShowFront {
		t.Fatal("first show after a silent start")
	}

	// Turned on while the window is open: nothing until the next close.
	var c Dock
	if c.SettingChanged(true) != DockNone || c.Hidden() {
		t.Fatal("turning it on hid the icon")
	}
	if c.WindowGone(true) != DockHide {
		t.Fatal("next close")
	}
	// Turned off while hidden: the icon comes back, the window stays closed.
	if c.SettingChanged(false) != DockShow || c.Hidden() {
		t.Fatal("turning it off left the icon hidden")
	}
	if c.WindowShown() != DockNone {
		t.Fatal("the icon is already there")
	}
	// Turned off while the window is open: nothing; a close keeps the icon.
	if c.SettingChanged(false) != DockNone || c.WindowGone(false) != DockNone {
		t.Fatal("off: the icon changed")
	}
}
