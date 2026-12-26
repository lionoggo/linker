package daemon

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/elevation"
)

// SetTUN turns enhanced mode on or off. Turning it on installs the Linker
// Helper first when it does not answer and the app can install it (macOS
// shows its administrator password prompt), then saves the profile and
// reloads a running core into the helper.
func (s *Service) SetTUN(req api.TUNRequest) (api.Change, error) {
	var updateWarning string
	if req.Enabled && !req.DryRun {
		s.mu.Lock()
		state, update := s.helperStatus()
		// Updating restarts the Helper: only when nothing runs in it (after
		// an update handoff the core can run there with TUN off).
		sw, _ := s.core.(switcher)
		turningOn := !s.prof.TUN && !(sw != nil && sw.Remoted() && s.core.Running()) && !s.st.HelperCore
		s.mu.Unlock()
		switch state {
		case "":
			return api.Change{}, errorf(api.CodeUnsupported, "use the desktop app", "enhanced mode is not available in this build")
		case "missing", "outdated":
			if err := s.InstallHelper(); err != nil {
				return api.Change{}, err
			}
		case "ready":
			// A working Helper of another revision: turning enhanced mode
			// on (nothing runs in it yet) is the moment to update it. A
			// failed update keeps the working Helper.
			if update && turningOn && s.installHelper != nil {
				if err := s.InstallHelper(); err != nil {
					updateWarning = "the Linker Helper could not be updated (" + err.Error() + "); the installed one is used"
				}
			}
		}
	}
	s.proxyMu.Lock() // a profile that does not build may stop the proxy too
	defer s.proxyMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := s.prof
	wasRunning := s.core.Running()
	recoverHeldDNS := !req.Enabled && !req.DryRun && s.dnsReloadSuspended
	p := s.prof.Clone()
	p.TUN = req.Enabled
	sm := sum(api.SumTUNOff, "enhanced mode off: back to the system proxy")
	if req.Enabled {
		sm = sum(api.SumTUNOn, "enhanced mode on: every app's traffic goes through Linker")
	}
	if req.Enabled && req.DryRun && s.installHelper != nil {
		state, update := s.helperStatus()
		sw, _ := s.core.(switcher)
		inHelper := sw != nil && sw.Remoted() && s.core.Running() || s.st.HelperCore
		s.helperFirst = state == "missing" || state == "outdated" || update && !prev.TUN && !inHelper
	}
	ch, err := s.apply(p, req.DryRun, sm)
	s.helperFirst = false
	if recoverHeldDNS && ch.Applied && !ch.Reloaded {
		// A failed reload deliberately kept DNS pointed at Linker even
		// after its listeners stopped. Explicitly turning enhanced mode
		// off must release that takeover without starting a new core.
		sw, _ := s.core.(switcher)
		var recoveryErr error
		if sw != nil && sw.Remoted() {
			recoveryErr = sw.UseRemote(false) // stops the Helper, including DNS recovery
		} else if s.st.HelperCore {
			recoveryErr = s.stopHandedOffHelper()
		} else {
			recoveryErr = s.core.Stop()
		}
		if recoveryErr != nil {
			err = s.savedDNSReloadError(ch, errors.Join(err, recoveryErr))
			s.lastErr = err.Error()
		} else {
			s.st.HelperCore, s.st.Running = false, false
			s.coreDownLocked()
			s.runNamedDNS, s.runULA, s.dnsReloadSuspended = false, false, false
			s.runDNSRevision = ""
			s.runDNSGeneration++
			s.lastErr = ""
			s.saveState()
		}
	}
	if prev.TUN && !req.Enabled && !req.DryRun && ch.Applied {
		s.recordNetworkRecovery()
	}
	if err != nil && req.Enabled && !req.DryRun && ch.Applied && len(p.DNS.Servers) > 0 {
		// Do not turn off DNS capture as an implicit recovery action.
		// applyConfig usually returns this error already; wrap only others.
		var e *api.Error
		if saved, ok := err.(*api.Error); ok && saved.AppliedRevision == ch.Revision && ch.Revision != "" {
			copied := *saved
			e = &copied
		} else {
			e = s.savedDNSReloadError(ch, err)
		}
		e.Suggestion = "fix the cause and run `linker core start`, or turn enhanced mode off explicitly"
		return ch, e
	}
	if err != nil && req.Enabled && !req.DryRun && ch.Applied {
		// Saved, but the core would not start in the helper: go back to
		// normal mode rather than leave the computer without Linker.
		back := prev.Clone()
		back.TUN = false
		if _, rerr := s.apply(back, false, sum(api.SumTUNFallback, "enhanced mode could not start; back to normal mode")); rerr == nil && wasRunning && !s.core.Running() {
			if _, _, cfg, berr := s.build(back); berr == nil && s.pickCore(back) == nil {
				_ = s.startCore(cfg)
				s.reselect()
			}
		}
		s.eventCode("start", sum(api.EvTUNFailed, "enhanced mode could not start (%v); back to normal mode", "error", err))
		hint := "Linker went back to normal mode; `linker event list` and the helper log say more"
		if dnsPortBusy(err) {
			hint = "another program answers DNS on this computer's port 53 (another Linker in enhanced mode, or a VPN or DNS tool): turn its enhanced/TUN mode or DNS server off and try again"
		}
		return api.Change{}, errorf(api.CodeUnavailable, hint, "enhanced mode could not start: %v", err)
	}
	if updateWarning != "" {
		ch.Warnings = append(ch.Warnings, updateWarning)
	}
	return ch, err
}

// InstallHelper installs or upgrades the Linker Helper and waits until it
// answers.
func (s *Service) InstallHelper() error {
	if s.installHelper == nil {
		hint := "start it from a terminal (see `linker schema` for the helper commands)"
		switch {
		case s.helperSetup.Command != "" && s.helperSetup.Mode == api.HelperSetupRun:
			hint = fmt.Sprintf("run `%s` in a terminal and keep it running, then try again", s.helperSetup.Command)
		case s.helperSetup.Command != "":
			hint = fmt.Sprintf("run `%s` in a terminal, then try again", s.helperSetup.Command)
		case elevation.Supported():
			hint = "start Linker as administrator (the desktop app can restart itself for this), then turn on enhanced mode"
		}
		msg := "the Linker Helper is not running, and this Linker cannot install it itself"
		if elevation.Supported() {
			msg = "enhanced mode needs administrator rights, and this Linker is not elevated"
		}
		return errorf(api.CodeUnsupported, hint, "%s", msg)
	}
	// Replacing the Helper stops a core running in the old one: note
	// whether Linker was connected (or meant to be), to connect again in
	// the new Helper.
	s.mu.Lock()
	wasRunning := s.core.Running() || s.st.Running
	s.mu.Unlock()
	if err := s.installHelper(); err != nil {
		switch {
		case errors.Is(err, elevation.ErrApprovalNeeded):
			return reason(errorf(api.CodeUnavailable, "allow the Linker Helper in System Settings › General › Login Items & Extensions (now open), then turn enhanced mode on again", "the Linker Helper waits for your approval in System Settings"), api.ReasonHelperApproval)
		case errors.Is(err, elevation.ErrRestarting):
			// The app launched an elevated copy and is quitting; the new one
			// turns enhanced mode on after it starts.
			return reason(errorf(api.CodeUnavailable, "Linker is restarting with administrator rights", "restarting with administrator rights"), api.ReasonAdminRestarting)
		case errors.Is(err, elevation.ErrCancelled):
			return reason(errorf(api.CodeUnavailable, "enhanced mode needs administrator rights; nothing changed", "administrator rights were not granted"), api.ReasonAdminCancelled)
		}
		return errorf(api.CodeUnavailable, "try again; your system asks for the administrator password", "%v", err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		state, update := s.helperStatus()
		s.mu.Unlock()
		if state == "ready" && !update {
			s.event("start", "Linker Helper installed and answering")
			s.mu.Lock()
			defer s.mu.Unlock()
			return s.reconnectAfterHelperLocked(wasRunning)
		}
		time.Sleep(300 * time.Millisecond)
	}
	return actFirst(errorf(api.CodeUnavailable, "check `linker helper status`; reinstalling may help", "the Linker Helper was installed but does not answer"))
}

// reconnectAfterHelperLocked starts the core again once a new Linker
// Helper answers: the old Helper's core stopped with it (wasRunning: Linker
// was connected, or meant to be, before), and a core still running in
// enhanced mode was built for the old Helper. Not connected before: it
// stays so. Callers hold s.mu.
func (s *Service) reconnectAfterHelperLocked(wasRunning bool) error {
	running := s.core.Running()
	if !(wasRunning && !running) && !(s.prof.TUN && running) {
		return nil
	}
	if err := s.reloadLocked("Linker Helper updated", running); err != nil {
		s.eventCode("start", sum(api.EvHelperReconnect, "the Linker Helper was updated, but Linker could not connect again (%v)", "error", err))
		return errorf(api.CodeUnavailable, "press Connect on the Home page, or turn enhanced mode off and on again; `linker event list` says more", "the Linker Helper was updated, but Linker could not connect again: %v", err)
	}
	if !running {
		s.st.Running = true
		s.saveState()
	}
	s.event("start", "Linker Helper updated; connected again")
	return nil
}

// OpenHelperApproval opens System Settings where the Linker Helper bundled
// in the app is allowed (macOS 13+; POST /v1/helper/approve).
func (s *Service) OpenHelperApproval() error {
	if s.helperApprove == nil {
		return errorf(api.CodeUnsupported, "on macOS 13 or later, use the Linker app", "approving the Linker Helper is for the macOS app")
	}
	if err := s.helperApprove(); err != nil {
		return errorf(api.CodeUnsupported, "", "%v", err)
	}
	return nil
}

// dnsPortBusy: enhanced mode failed because its DNS listener's port 53 is
// taken by another program.
func dnsPortBusy(err error) bool {
	m := err.Error()
	return strings.Contains(m, ":53: bind") && strings.Contains(m, "address already in use")
}
