package main

import "os/exec"

// nativeConfirm asks before the app's window exists (osascript): true when
// the person chose ok.
func nativeConfirm(title, msg, ok, cancel string) bool {
	script := "display dialog " + appleString(msg) + " with title " + appleString(title) +
		" buttons {" + appleString(cancel) + ", " + appleString(ok) + "} default button " + appleString(ok) +
		" cancel button " + appleString(cancel) + " with icon caution"
	return exec.Command("/usr/bin/osascript", "-e", script).Run() == nil
}

// nativeAlert tells something before the app's window exists.
func nativeAlert(title, msg string) {
	_ = exec.Command("/usr/bin/osascript", "-e", "display alert "+appleString(title)+" message "+appleString(msg)+" as warning").Run()
}
