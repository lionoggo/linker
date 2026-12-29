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
	if err := os.WriteFile(p.Plist, []byte(plist), 0o644); err != nil {
		return err
	}
	_ = os.Chown(p.Plist, 0, 0)
	ctl := func(args ...string) ([]byte, error) { return exec.Command("launchctl", args...).CombinedOutput() }
	return register("system/"+label, p.Plist, ctl, time.Sleep)
}

// register loads the service target from plist, again when launchd has it.
// An upgrade must not restart it in place (kickstart -k): launchd pins a
// registered job to the code signature it had (a launch constraint on recent
// macOS), and an ad hoc signed build, with a new signature every time, is
// then refused with EX_CONFIG and never starts.
func register(target, plist string, ctl func(args ...string) ([]byte, error), sleep func(time.Duration)) error {
	has := func() bool { _, err := ctl("print", target); return err == nil }
	if has() {
		_, _ = ctl("bootout", target)
		// bootout is asynchronous, and bootstrapping while launchd still
		// tears the old one down fails ("5: Input/output error"). The old
		// Helper stops its core first; launchd kills it after 20 s.
		for i := 0; i < 300 && has(); i++ {
			sleep(100 * time.Millisecond)
		}
	}
	var lastErr error
	for i := 0; i < 10; i++ {
		out, err := ctl("bootstrap", "system", plist)
		if err == nil {
			return nil
		}
		lastErr = fmt.Errorf("launchctl bootstrap: %v: %s", err, bytes.TrimSpace(out))
		sleep(time.Second)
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
