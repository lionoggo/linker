package helper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/localpipe"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/eventlog"
)

type windowsOwner struct {
	Label   string `json:"label"`
	SID     string `json:"owner_sid"`
	Home    string `json:"owner_home"`
	Version string `json:"version"`
}

func (o windowsOwner) validate(label string) error {
	if o.Label != label || o.Version == "" {
		return errors.New("invalid Windows helper owner configuration")
	}
	sid, err := windows.StringToSid(o.SID)
	if err != nil || (!strings.HasPrefix(sid.String(), "S-1-5-21-") && !strings.HasPrefix(sid.String(), "S-1-12-1-")) {
		return errors.New("Windows helper owner must be an account SID")
	}
	return validateWindowsHome(o.Home)
}

func validateWindowsHome(home string) error {
	if !filepath.IsAbs(home) || len(filepath.VolumeName(home)) != 2 || strings.HasPrefix(home, `\\`) || strings.Contains(home[2:], ":") {
		return errors.New("Windows helper owner home must be an absolute local drive path")
	}
	if len(home) <= 3 || filepath.Clean(home) != home {
		return errors.New("Windows helper owner home must be a clean, non-root directory")
	}
	for _, part := range strings.Split(home[3:], `\`) {
		if part == "" || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") || strings.ContainsAny(part, "\x00<>\"|?*") {
			return errors.New("Windows helper owner home contains an ambiguous path component")
		}
	}
	return nil
}

// WindowsOwnerSID is the current process's account identity, including when
// elevated. InstallWindows compares it with the pre-UAC identity so entering
// another account's credentials cannot accidentally change the owner.
func WindowsOwnerSID() (string, error) {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return "", err
	}
	return u.User.Sid.String(), nil
}

// RunWindowsService is dispatched before Wails, app logging, singleton and
// daemon initialization. Only SCM running the protected copy as SYSTEM may
// enter this mode; command-line owner/path overrides are not accepted.
func RunWindowsService(label string, c core.Core) error {
	name, err := localpipe.ServiceName(label)
	if err != nil {
		return err
	}
	return svc.Run(name, &windowsService{name: name, prepare: func(ctx context.Context) (Options, func(), error) {
		return prepareWindowsService(ctx, label, c)
	}})
}

// All filesystem/identity preparation runs after Execute reports START_PENDING.
func prepareWindowsService(ctx context.Context, label string, c core.Core) (_ Options, cleanup func(), result error) {
	var handles []windows.Handle
	var logFile *os.File
	release := func() {
		if logFile != nil {
			logFile.Close()
		}
		closeLocks(handles)
	}
	cleanup = release
	defer func() {
		if result != nil {
			release()
		}
	}()
	_, binary, dir, endpoint, err := localpipe.ServiceLocation(label)
	if err != nil {
		return Options{}, nil, err
	}
	underSCM, err := svc.IsWindowsService()
	if err != nil || !underSCM {
		return Options{}, nil, errors.New("helper-run is only available to the Windows service manager")
	}
	sid, err := WindowsOwnerSID()
	if err != nil || sid != "S-1-5-18" {
		return Options{}, nil, errors.New("Windows helper service must run as LocalSystem")
	}
	exe, err := os.Executable()
	if err != nil || !strings.EqualFold(exe, binary) {
		return Options{}, nil, errors.New("Windows helper must run from its protected installation path")
	}
	locks, err := lockServiceDirectories(binary, dir, false)
	if err != nil {
		return Options{}, nil, err
	}
	// The protected Linker children are now pinned. Do not hold the Windows
	// known-folder roots open for the lifetime of a service.
	closeLocks(locks[:2])
	handles = append(handles, locks[2:]...)
	imageHandle, err := lockProtected(binary, false)
	if err != nil {
		return Options{}, nil, err
	}
	handles = append(handles, imageHandle)
	if err := ctx.Err(); err != nil {
		return Options{}, nil, err
	}
	ownerPath := filepath.Join(dir, "owner.json")
	h, err := lockProtected(ownerPath, true)
	if err != nil {
		return Options{}, nil, err
	}
	handles = append(handles, h)
	b, err := os.ReadFile(ownerPath)
	if err != nil {
		return Options{}, nil, err
	}
	var owner windowsOwner
	if err = json.Unmarshal(b, &owner); err != nil {
		return Options{}, nil, errors.New("invalid Windows helper owner.json")
	}
	if err := owner.validate(label); err != nil {
		return Options{}, nil, err
	}
	if err := validateOwnerHomeDirectory(owner.Home); err != nil {
		return Options{}, nil, err
	}
	if err := protectPrimaryToken(); err != nil {
		return Options{}, nil, err
	}
	if err := allowOwnerProcessQuery(owner.SID); err != nil {
		return Options{}, nil, err
	}
	// The private directory is locked and writable only by SYSTEM/Admins.
	logPath := filepath.Join(dir, "helper.log")
	if _, err := os.Lstat(logPath); err == nil {
		lh, err := lockProtected(logPath, true)
		if err != nil {
			return Options{}, nil, err
		}
		handles = append(handles, lh)
	} else if !os.IsNotExist(err) {
		return Options{}, nil, err
	}
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return Options{}, nil, err
	}
	logFile = f
	log.SetOutput(f)
	if err := ctx.Err(); err != nil {
		return Options{}, nil, err
	}
	return Options{Socket: endpoint, Dir: dir, OwnerSID: owner.SID, OwnerHome: owner.Home, Core: c,
		beforeConfig: windowsConfigPolicy, requireConfigAuth: true}, cleanup, nil
}

const primaryTokenSDDL = "O:SYG:SYD:P(A;;GA;;;SY)(A;;GA;;;BA)"

func protectPrimaryToken() error {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.READ_CONTROL|windows.WRITE_DAC, &token); err != nil {
		return err
	}
	defer token.Close()
	sd, err := windows.SecurityDescriptorFromString(primaryTokenSDDL)
	if err != nil {
		return err
	}
	return windows.SetKernelObjectSecurity(windows.Handle(token), windows.DACL_SECURITY_INFORMATION, sd)
}

func processQueryDescriptor(owner string) (*windows.SECURITY_DESCRIPTOR, error) {
	sid, err := windows.StringToSid(owner)
	if err != nil {
		return nil, err
	}
	// Only PROCESS_QUERY_LIMITED_INFORMATION: no memory access, handle
	// duplication, termination, process creation or token access is granted.
	return windows.SecurityDescriptorFromString("D:P(A;;GA;;;SY)(A;;GA;;;BA)(A;;0x1000;;;" + sid.String() + ")")
}

func allowOwnerProcessQuery(owner string) error {
	sd, err := processQueryDescriptor(owner)
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetSecurityInfo(windows.CurrentProcess(), windows.SE_KERNEL_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
}

// M1 deliberately has no privileged config execution. M2 replaces this gate
// only after Windows path authorization and TUN behavior are verified.
func windowsConfigPolicy([]byte) error {
	return errors.New("Windows helper core activation is not available in this build")
}

type windowsService struct {
	name           string
	options        Options
	prepare        func(context.Context) (Options, func(), error)
	report         func(string, error)
	startupTimeout time.Duration
}

func (s *windowsService) reportError(stage string, err error) {
	if s.report != nil {
		s.report(stage, err)
		return
	}
	log.Printf("linker helper: %s: %v", stage, err)
	if e, openErr := eventlog.Open(s.name); openErr == nil {
		defer e.Close()
		_ = e.Error(1, fmt.Sprintf("Linker helper %s: %v", stage, err))
	}
}

func (s *windowsService) Execute(_ []string, requests <-chan svc.ChangeRequest, changes chan<- svc.Status) (bool, uint32) {
	changes <- svc.Status{State: svc.StartPending, WaitHint: 15000}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready, done := make(chan struct{}), make(chan error, 1)
	o := s.options
	o.ready = func() { close(ready) }
	go func() {
		if s.prepare != nil {
			prepared, cleanup, err := s.prepare(ctx)
			if err != nil {
				done <- err
				return
			}
			if cleanup != nil {
				defer cleanup()
			}
			prepared.ready = o.ready
			o = prepared
		}
		if err := ctx.Err(); err != nil {
			done <- err
			return
		}
		done <- Serve(ctx, o)
	}()
	timeout := s.startupTimeout
	if timeout == 0 {
		// Leave time to terminate and roll back inside the installer's
		// 15-second health deadline.
		timeout = 10 * time.Second
	}
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	progress := time.NewTicker(time.Second)
	defer progress.Stop()
	checkpoint := uint32(1)
waiting:
	for {
		select {
		case <-ready:
			break waiting
		case err := <-done:
			s.reportError("startup failed", err)
			return true, 1
		case <-progress.C:
			changes <- svc.Status{State: svc.StartPending, CheckPoint: checkpoint, WaitHint: 15000}
			checkpoint++
		case <-deadline.C:
			s.reportError("startup failed", errors.New("service preparation exceeded startup deadline"))
			return true, 2
		}
	}
	deadline.Stop()
	progress.Stop()
	status := svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	changes <- status
	for {
		select {
		case err := <-done:
			s.reportError("service ended", err)
			return true, 1
		case request, ok := <-requests:
			if !ok {
				cancel()
				return true, 1
			}
			switch request.Cmd {
			case svc.Interrogate:
				changes <- status
			case svc.Stop, svc.Shutdown:
				changes <- svc.Status{State: svc.StopPending, WaitHint: 10000}
				cancel()
				select {
				case err := <-done:
					if err != nil {
						s.reportError("shutdown failed", err)
						return true, 1
					}
					return false, 0
				case <-time.After(10 * time.Second):
					return true, 2
				}
			}
		}
	}
}
