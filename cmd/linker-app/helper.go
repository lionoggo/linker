package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/chenhg5/linker/internal/appshell"
	"github.com/chenhg5/linker/internal/core/remote"
	"github.com/chenhg5/linker/internal/helper"
	"github.com/chenhg5/linker/internal/i18n"
)

// helperLabel is the Linker Helper this app uses: the preview has its own,
// so testing it never touches the official app's helper.
func helperLabel() string {
	if isPreview() {
		return helper.PreviewLabel
	}
	return helper.Label
}

// installHelper installs (or upgrades) the Linker Helper with the CLI
// shipped in the app bundle. macOS shows its own administrator password
// prompt; Linker never sees the password.
func installHelper() error {
	if runtime.GOOS == "windows" {
		// Windows enhanced mode runs in the app itself: ask for UAC and
		// restart elevated. No Helper service is installed.
		return installHelperWindows()
	}
	if runtime.GOOS == "linux" {
		return installHelperLinux()
	}
	if runtime.GOOS != "darwin" {
		return errors.New("enhanced mode's helper is available on macOS and Linux")
	}
	err := macHelper().Install()
	if helperRegCache != nil {
		helperRegCache.Forget() // show the new state at once
	}
	return err
}

// macHelper installs the Linker Helper on macOS: the one in this app,
// registered with SMAppService (macOS 13+; approved once in System
// Settings, then updated with the app, no password), else with the
// administrator password.
func macHelper() appshell.HelperInstall {
	h := appshell.HelperInstall{Legacy: installHelperPassword, Restart: restartHelper, Logf: log.Printf}
	if d := bundledHelper(helperLabel()); d != nil {
		h.Service = d
	}
	return h
}

// helperRegCache holds the bundled Helper's SMAppService state between
// status reads (see appshell.HelperStatusTTL); nil where there is none.
var helperRegCache *appshell.CachedStatus

// helperRegistrationFunc is the bundled Helper's SMAppService state for
// status helper_registration; nil where there is none (before macOS 13,
// Linux, Windows). Status is read every second, so macOS is asked at
// most once per appshell.HelperStatusTTL.
func helperRegistrationFunc() func() string {
	d := bundledHelper(helperLabel())
	if d == nil {
		return nil
	}
	helperRegCache = appshell.NewCachedStatus(d.Status, appshell.HelperStatusTTL)
	return helperRegCache.Status
}

// openHelperApprovalFunc opens System Settings where the bundled Helper
// is allowed (Login Items & Extensions); nil where there is none.
func openHelperApprovalFunc() func() error {
	d := bundledHelper(helperLabel())
	if d == nil {
		return nil
	}
	return func() error {
		d.OpenSettings()
		if helperRegCache != nil {
			helperRegCache.Forget()
		}
		return nil
	}
}

// restartHelper asks the running bundled Helper to restart into the build
// now in this app (after an update): no password.
func restartHelper() error {
	c := remote.Dial(helper.PathsFor(helperLabel()).Socket)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if c.Ping(ctx) != nil {
		return appshell.ErrHelperNotAnswering
	}
	return c.Restart(ctx)
}

// installHelperPassword installs (or upgrades) the Linker Helper the old
// way, with the CLI in the app bundle, as root: macOS asks for the
// administrator password.
func installHelperPassword() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cli := filepath.Join(filepath.Dir(exe), "..", "Resources", "linker")
	if cli, err = filepath.Abs(cli); err != nil {
		return err
	}
	if _, err := os.Stat(cli); err != nil {
		return errors.New("the app bundle has no linker CLI to install the helper from")
	}
	cmd := fmt.Sprintf("%s helper install --label %s --owner-uid %d", shellQuote(cli), shellQuote(helperLabel()), os.Getuid())
	prompt := i18n.Pick(appLang(),
		"Linker needs your password once to install its helper for enhanced mode.",
		"Linker 需要你的密码来安装增强模式的助手（只需一次）。",
		"Linker 需要你的密碼來安裝增強模式的輔助程式（只需要一次）。")
	script := fmt.Sprintf("do shell script %s with prompt %s with administrator privileges", appleString(cmd), appleString(prompt))
	out, err := exec.Command("/usr/bin/osascript", "-e", script).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if strings.Contains(msg, "-128") {
			return errors.New("cancelled: the helper was not installed")
		}
		return fmt.Errorf("installing the helper: %s", msg)
	}
	return nil
}

// shellQuote quotes s for /bin/sh.
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// appleString quotes s as an AppleScript string literal.
func appleString(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}
