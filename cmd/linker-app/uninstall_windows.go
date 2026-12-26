//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/client"
	"github.com/chenhg5/linker/internal/helper"
	"github.com/chenhg5/linker/internal/instance"
	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/wininstall"
)

// uninstallQuitWait is how long the uninstaller waits for a running
// Linker to quit after asking it to.
const uninstallQuitWait = 15 * time.Second

// uninstallApp is `Linker.exe --uninstall`, the command the uninstall
// entry runs (#294):
//
//  1. A running Linker for this profile is asked to quit (through its
//     API, the same way a second launch hands it a task) and waited for;
//     if it will not quit, the person is told to quit it and nothing is
//     deleted under it.
//  2. A system proxy still pointing at Linker is turned off; another
//     program's proxy is left alone (#287).
//  3. The login item that starts this Linker is removed.
//  4. The Linker Helper service, when installed, is removed; it needs
//     administrator rights, otherwise the person is told what to run.
//     So are the filters of apps blocked when Linker is off (UAC).
//  5. The Start menu shortcut, uninstall entry, CLI shim (only when it is
//     Linker's CLI) and installed files are removed, and the running
//     executable deletes itself.
//
// The profile folder is kept: the person's settings, subscriptions and
// logs are theirs.
func uninstallApp(exe, home string) error {
	listen, err := quitRunning(home)
	if err != nil {
		return err
	}
	if listen == "" {
		listen = savedListen(home)
	}
	if off, err := wininstall.DisableProxyIfLinkers(listen); err != nil {
		log.Printf("uninstall: system proxy: %v", err)
	} else if off {
		log.Printf("uninstall: turned off Linker's system proxy")
	}
	removeHelper(exe)
	clearAppBlock(exe)
	return wininstall.Uninstall(exe, home)
}

// quitRunning asks the Linker serving home to quit and waits for it to
// end. It returns the running app's listen address, or "" when no app
// was running. A command-line daemon is not this app: it answers but has
// no window, and is reported instead.
func quitRunning(home string) (string, error) {
	c, err := client.New(home)
	if err != nil {
		return "", nil // nothing answers: no Linker is running
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	var st api.Status
	err = c.Do(ctx, http.MethodGet, "/v1/status", nil, &st)
	cancel()
	if err != nil {
		return "", nil
	}
	listen := st.Listen
	ctx, cancel = context.WithTimeout(context.Background(), 3*time.Second)
	err = c.Do(ctx, http.MethodPost, "/v1/app/show", api.AppShowRequest{Args: []string{"--jump=quit"}}, nil)
	cancel()
	var ae *api.Error
	if errors.As(err, &ae) && ae.Code == api.CodeUnsupported {
		return "", errors.New("the Linker command-line daemon is running for this profile; stop it (linker daemon stop) and run the uninstall again")
	}
	// The app's quit runs its shutdown (stops the core, restores the
	// system proxy, releases the instance lock); wait for the lock.
	deadline := time.Now().Add(uninstallQuitWait)
	for {
		l, _, err := instance.Acquire(home)
		if err == nil {
			l.Release()
			return listen, nil
		}
		if !errors.Is(err, instance.ErrHeld) {
			return listen, nil // cannot tell: treat it as gone
		}
		if time.Now().After(deadline) {
			return "", errors.New("Linker is still running. Quit Linker (tray icon → Quit), then run the uninstall again")
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// savedListen is Linker's listen address from the saved profile (the
// default when there is none): it finds a system proxy that points at
// Linker while the app is not running.
func savedListen(home string) string {
	p, err := profile.Load(filepath.Join(home, "profile.yaml"))
	if err != nil || p == nil || p.Listen == "" {
		return profile.Default().Listen
	}
	return p.Listen
}

// removeHelper removes the Linker Helper service when it is installed
// (Windows enhanced mode's SYSTEM service). It needs administrator rights:
// the uninstaller runs as the person, so without elevation the person is
// told what to run instead.
func removeHelper(exe string) {
	label := helperLabel()
	if !helper.Installed(label) {
		return
	}
	if err := helper.Uninstall(label); err != nil {
		log.Printf("uninstall: Linker Helper service: %v", err)
		nativeAlert(appName(), fmt.Sprintf(
			"The Linker Helper service (enhanced mode) is still installed.\n\nTo remove it, open a terminal as administrator and run:\n\n\"%s\" --uninstall-helper", exe))
	}
}
