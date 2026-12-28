package helper

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/chenhg5/linker/internal/power"
)

// Install copies the running linker binary to a root-owned place and
// registers it with launchd as a system service that starts at boot and
// restarts if it exits. It needs root (the app asks for the administrator
// password once). Installing again replaces the binary (an upgrade).
func Install(label string, ownerUID int) error {
	if os.Geteuid() != 0 {
		return errors.New("installing the Linker Helper needs administrator rights")
	}
	if ownerUID <= 0 {
		return errors.New("owner uid is required")
	}
	src, err := os.Executable()
	if err != nil {
		return err
	}
	p := PathsFor(label)
	for _, d := range []string{filepath.Dir(p.Binary), p.Dir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	if err := copyRootOwned(src, p.Binary); err != nil {
		return err
	}
	plist := fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key><string>%s</string>
	<key>ProgramArguments</key>
	<array>
		<string>%s</string>
		<string>helper</string>
		<string>run</string>
		<string>--label</string>
		<string>%s</string>
		<string>--owner-uid</string>
		<string>%d</string>
	</array>
	<key>EnvironmentVariables</key>
	<dict>
		<key>HOME</key><string>%s</string>
	</dict>
	<key>RunAtLoad</key><true/>
	<key>KeepAlive</key><true/>
	<key>StandardOutPath</key><string>%s</string>
	<key>StandardErrorPath</key><string>%s</string>
</dict>
</plist>
`, label, p.Binary, label, ownerUID, p.Dir, filepath.Join(p.Dir, "helper.log"), filepath.Join(p.Dir, "helper.log"))
	old, _ := os.ReadFile(p.Plist)
	if err := os.WriteFile(p.Plist, []byte(plist), 0o644); err != nil {
		return err
	}
	_ = os.Chown(p.Plist, 0, 0)
	target := "system/" + label
	if loaded(target) && string(old) == plist {
		// An upgrade: same service, new binary. Restart it in place; booting
		// it out and straight back in fails while launchd is still tearing
		// the old one down ("Bootstrap failed: 5: Input/output error").
		if out, err := exec.Command("launchctl", "kickstart", "-k", target).CombinedOutput(); err != nil {
			return fmt.Errorf("launchctl kickstart: %v: %s", err, bytes.TrimSpace(out))
		}
		return nil
	}
	if loaded(target) {
		_ = exec.Command("launchctl", "bootout", target).Run()
		for i := 0; i < 50 && loaded(target); i++ {
			time.Sleep(100 * time.Millisecond)
		}
	}
	var lastErr error
	for i := 0; i < 5; i++ {
		out, err := exec.Command("launchctl", "bootstrap", "system", p.Plist).CombinedOutput()
		if err == nil {
			return nil
		}
		lastErr = fmt.Errorf("launchctl bootstrap: %v: %s", err, bytes.TrimSpace(out))
		time.Sleep(time.Second)
	}
	return lastErr
}

// loaded reports whether launchd has the service (system/<label>).
func loaded(target string) bool {
	return exec.Command("launchctl", "print", target).Run() == nil
}

// Uninstall stops the helper and removes its files.
func Uninstall(label string) error {
	if os.Geteuid() != 0 {
		return errors.New("removing the Linker Helper needs administrator rights")
	}
	p := PathsFor(label)
	if err := stopForSleepRecovery(p, label); err != nil {
		return err
	}
	_ = exec.Command("launchctl", "bootout", "system/"+label).Run()
	sleep := power.NewLidManager(p.Dir, power.SystemSleep{})
	if err := sleep.Restore(); err != nil {
		return err
	}
	if st := sleep.State(); st.Detail != "" {
		logSleepRecovery(errors.New(st.Detail))
	}
	for _, f := range []string{p.Plist, p.Binary, p.Socket} {
		if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return os.RemoveAll(p.Dir)
}

// Installed reports whether the helper's service is registered.
func Installed(label string) bool {
	_, err := os.Stat(PathsFor(label).Plist)
	return err == nil
}

// launchctl bootout is asynchronous. Wait for a journal-owning Helper to
// exit before restoring/removing its journal, so an in-flight enable cannot
// write pmset after the recovery record has been deleted.
func stopForSleepRecovery(p Paths, label string) error {
	if _, err := os.Stat(filepath.Join(p.Dir, "sleep-backup.json")); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	var pids []int
	for _, job := range []string{label, DaemonLabel(label)} {
		target := "system/" + job
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		b, err := exec.CommandContext(ctx, "launchctl", "print", target).Output()
		cancel()
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(b), "\n") {
			f := strings.Fields(line)
			if len(f) == 3 && f[0] == "pid" && f[1] == "=" {
				pid, e := strconv.Atoi(f[2])
				if e == nil && pid > 1 {
					pids = append(pids, pid)
				}
			}
		}
		ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
		err = exec.CommandContext(ctx, "launchctl", "bootout", target).Run()
		cancel()
		if err != nil {
			return fmt.Errorf("stop Helper before sleep recovery: %w", err)
		}
	}
	deadline := time.Now().Add(12 * time.Second)
	for _, pid := range pids {
		for {
			err := syscall.Kill(pid, 0)
			if errors.Is(err, syscall.ESRCH) {
				break
			}
			if time.Now().After(deadline) {
				return errors.New("Helper is still stopping; sleep recovery record retained; retry uninstall")
			}
			time.Sleep(25 * time.Millisecond)
		}
	}
	return nil
}
