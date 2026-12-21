package daemon

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/update"
	"github.com/chenhg5/linker/internal/version"
)

// UpdateEvery is how often Linker looks for a newer release by itself.
var UpdateEvery = 6 * time.Hour

type updateState struct {
	mu         sync.Mutex
	rel        *update.Release
	checked    time.Time
	err        string
	downloaded string // verified file, ready to install
	// The download under way: how far it is and how to stop it.
	downloading bool
	done, total int64
	cancel      context.CancelFunc
	// Why the last download failed (cleared by the next one).
	dlErr, dlErrCode string
}

func (s *Service) updatesDir() string { return filepath.Join(s.home, "updates") }

// UpdateInfo reports what Linker knows about releases, checking GitHub
// first when force is set or the last check is older than UpdateEvery.
func (s *Service) UpdateInfo(ctx context.Context, force bool) api.UpdateInfo {
	info := api.UpdateInfo{Current: version.Version}
	if s.noUpdates != "" {
		info.Disabled = s.noUpdates
		return info
	}
	u := &s.update
	u.mu.Lock()
	due := force || u.checked.IsZero() || time.Since(u.checked) > UpdateEvery
	u.mu.Unlock()
	if due {
		s.checkUpdate(ctx)
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	info.CheckedAt, info.Error = u.checked, u.err
	if r := u.rel; r != nil {
		info.Latest, info.Notes, info.URL, info.Published = r.Tag, r.Notes, r.URL, r.Published
		info.Newer = update.Newer(version.Version, r.Tag)
		if name := update.AssetName(r.Tag, runtime.GOOS, runtime.GOARCH); name != "" && r.Assets[name] != "" {
			info.Asset = name
			if u.downloaded != "" && filepath.Base(u.downloaded) == name {
				if _, err := os.Stat(u.downloaded); err == nil {
					info.Downloaded = true
				}
			}
		}
	}
	info.CanInstall = s.installUpdate != nil && info.Asset != ""
	if u.downloading {
		info.Downloading = true
		info.Progress = &api.UpdateProgress{Done: u.done, Total: u.total}
	}
	info.DownloadError, info.DownloadErrorCode = u.dlErr, u.dlErrCode
	return info
}

func (s *Service) checkUpdate(ctx context.Context) {
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	rel, err := update.Latest(cctx, s.downloadAny, s.updateAPI)
	u := &s.update
	u.mu.Lock()
	defer u.mu.Unlock()
	u.checked = time.Now()
	if err != nil {
		u.err = shortError(err)
		return
	}
	newly := u.rel == nil || u.rel.Tag != rel.Tag
	u.rel, u.err = rel, ""
	if newly && update.Newer(version.Version, rel.Tag) {
		s.eventCode("update", sum(api.EvUpdateAvailable, "Linker %s is out (this is %s)", "version", rel.Tag, "current", version.Version))
	}
}

// DownloadUpdate downloads this computer's file of the latest release and
// verifies it against the release's SHA256SUMS.
func (s *Service) DownloadUpdate(ctx context.Context) (api.UpdateInfo, error) {
	info := s.UpdateInfo(ctx, false)
	switch {
	case info.Disabled != "":
		return info, errorf(api.CodeUnsupported, "", "this build does not update itself: %s", info.Disabled)
	case !info.Newer:
		return info, errorf(api.CodeInvalid, "", "Linker %s is up to date", info.Current)
	case info.Asset == "":
		return info, errorf(api.CodeUnsupported, "download the release yourself: "+info.URL, "the release has no app for this system")
	case info.Downloaded:
		return info, nil
	}
	u := &s.update
	u.mu.Lock()
	if u.downloading {
		u.mu.Unlock()
		return info, errorf(api.CodeConflict, "wait for the download in progress", "already downloading")
	}
	// The download outlives the request that started it (an app reload,
	// a CLI that gives up) and stops only by CancelUpdateDownload.
	dctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	u.downloading, u.cancel, u.done, u.total, u.dlErr, u.dlErrCode = true, cancel, 0, 0, "", ""
	rel := u.rel
	u.mu.Unlock()
	defer func() {
		cancel()
		u.mu.Lock()
		u.downloading, u.cancel = false, nil
		u.mu.Unlock()
	}()
	fail := func(err error, suggestion, format string, args ...any) (api.UpdateInfo, error) {
		if dctx.Err() != nil {
			s.event("update", "download of %s cancelled", info.Asset)
			return s.UpdateInfo(ctx, false), actFirst(errorf(api.CodeConflict, "", "the download was cancelled"))
		}
		e := errorf(api.CodeUnavailable, suggestion, format, args...)
		u.mu.Lock()
		u.dlErr, u.dlErrCode = e.Error(), updateReason(err)
		u.mu.Unlock()
		return s.UpdateInfo(ctx, false), e
	}

	sums, err := s.downloadAny(dctx, rel.Assets["SHA256SUMS"])
	if err != nil {
		return fail(err, "try again later", "SHA256SUMS: %s", shortError(err))
	}
	want, err := update.Checksum(sums, info.Asset)
	if err != nil {
		return fail(err, "", "%v", err)
	}
	// Directly first, then through Linker's own proxy (GitHub's download
	// host is slow or blocked on some networks).
	var path string
	for _, c := range s.updateClients() {
		cctx, ccancel := context.WithTimeout(dctx, 15*time.Minute)
		path, err = update.DownloadProgress(cctx, c, rel.Assets[info.Asset], s.updatesDir(), info.Asset, want, func(done, total int64) {
			u.mu.Lock()
			u.done, u.total = done, total
			u.mu.Unlock()
		})
		ccancel()
		if err == nil || dctx.Err() != nil || errors.Is(err, update.ErrChecksum) {
			break
		}
	}
	if err != nil {
		return fail(err, "try again later, or download it from "+info.URL, "download: %s", shortError(err))
	}
	u.mu.Lock()
	u.downloaded = path
	u.mu.Unlock()
	s.event("update", "downloaded and verified %s", info.Asset)
	return s.UpdateInfo(ctx, false), nil
}

// CancelUpdateDownload stops the download under way, if any (its partial
// file is removed), and reports the state once it has stopped.
func (s *Service) CancelUpdateDownload(ctx context.Context) api.UpdateInfo {
	u := &s.update
	u.mu.Lock()
	cancel := u.cancel
	u.mu.Unlock()
	if cancel != nil {
		cancel()
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			u.mu.Lock()
			busy := u.downloading
			u.mu.Unlock()
			if !busy {
				break
			}
		}
	}
	return s.UpdateInfo(ctx, false)
}

// updateReason is the reason code of a failed update download.
func updateReason(err error) string {
	var he *update.HTTPError
	switch {
	case errors.Is(err, update.ErrChecksum):
		return api.ReasonUpdateChecksum
	case errors.As(err, &he), strings.Contains(err.Error(), "HTTP "):
		return api.ReasonUpdateServer
	}
	return api.ReasonUpdateNetwork
}

func (s *Service) updateClients() []*http.Client {
	out := []*http.Client{{Timeout: 15 * time.Minute}}
	if s.core.Running() {
		if host, port, err := s.listenHostPort(); err == nil {
			pu := &url.URL{Scheme: "http", Host: net.JoinHostPort(host, strconv.Itoa(port))}
			out = append(out, &http.Client{Timeout: 15 * time.Minute, Transport: &http.Transport{Proxy: http.ProxyURL(pu)}})
		}
	}
	return out
}

// InstallUpdate installs the downloaded update (the app does this: it
// checks the file, quits, replaces itself and opens again).
func (s *Service) InstallUpdate(ctx context.Context) (api.UpdateInfo, error) {
	info, err := s.DownloadUpdate(ctx)
	if err != nil {
		return info, err
	}
	if s.installUpdate == nil {
		return info, errorf(api.CodeUnsupported, "open the release page and install it yourself: "+info.URL, "this Linker cannot install updates itself")
	}
	s.update.mu.Lock()
	path := s.update.downloaded
	s.update.mu.Unlock()
	if err := s.PrepareRestartForApp(); err != nil {
		return info, err
	}
	s.event("update", "installing %s; Linker restarts", info.Latest)
	if err := s.installUpdate(path); err != nil {
		return info, errorf(api.CodeInternal, "download it from "+info.URL, "install: %v", errors.Join(err, s.CancelRestart()))
	}
	return info, nil
}

// PrepareRestart readies Linker to quit and open again (the app's Restart
// button), as for an update: with the Linker Helper, the core moves into
// it and the next Linker takes it over, so the proxy keeps working.
// Without one, Shutdown stops the core and restores the system proxy, and
// the next Linker turns both back on (Resume). CancelRestart undoes it
// when the new Linker could not be started.
func (s *Service) PrepareRestart() {
	s.handOffToHelper()
	s.mu.Lock()
	s.event("restart", "Linker restarts")
	s.mu.Unlock()
}

// PrepareRestartForApp never launches a successor until handoff or network
// recovery finished. A timed-out preparation is cancelled after it finishes,
// so it cannot leave the retained app with a stopped local core.
// The limit covers a core stop plus networksetup on every service, and
// stays under the app's 10-second restart request.
//
// Restart is also the way out of a daemon that stopped answering (the
// offline screen offers it): when the profile lock cannot be taken within
// restartProbe, the restart goes ahead unprepared, as before preparation
// existed, and the next Linker recovers the network on start.
func (s *Service) PrepareRestartForApp() error { return s.prepareRestartForApp(8 * time.Second) }

// restartProbe is how long a restart waits for the daemon's lock before it
// treats the daemon as stuck.
var restartProbe = 3 * time.Second

func (s *Service) prepareRestartForApp(timeout time.Duration) error {
	if _, err := s.enterLifecycle(lifeRestarting, lifeRunning); err != nil {
		return err
	}
	probed := time.Now()
	if !s.responsive(restartProbe) {
		s.setLifecycle(lifeRestartingUnprepared)
		log.Printf("linkerd: the daemon did not answer within %s; restarting without handing off the core", restartProbe)
		return nil
	}
	var decision atomic.Int32 // 0 pending, 1 accepted, 2 timed out
	result := make(chan error, 1)
	go func() {
		s.PrepareRestart()
		s.mu.Lock()
		handed := s.st.HelperCore
		s.mu.Unlock()
		var err error
		if !handed {
			err = s.prepareQuitNetwork()
		}
		cancelled := err != nil
		var cancelErr error
		if cancelled {
			cancelErr = s.CancelRestart()
			err = errors.Join(err, cancelErr)
		}
		if decision.CompareAndSwap(0, 1) {
			result <- err
			return
		}
		if cancelled {
			if cancelErr != nil {
				s.event("network", "cancelled restart could not restore the previous core: %v", cancelErr)
			}
			return // already cancelled; never touch a later lifecycle operation
		}
		if err := s.CancelRestart(); err != nil {
			s.event("network", "cancelled restart could not restore the previous core: %v", err)
		}
	}()
	// The probe's wait counts against the limit, which stays under the
	// app's request timeout.
	timer := time.NewTimer(max(timeout-time.Since(probed), 0))
	defer timer.Stop()
	select {
	case err := <-result:
		return err
	case <-timer.C:
		if decision.CompareAndSwap(0, 2) {
			return errorf(api.CodeUnavailable, "wait for recovery and retry restarting", "restart preparation timed out; Linker remains open")
		}
		return <-result
	}
}

// CancelRestart: Linker stays, so nothing is left for another to take over.
// An unprepared restart handed off and stopped nothing, so cancelling it
// leaves the (possibly stuck) daemon's state alone.
func (s *Service) CancelRestart() error {
	prev, err := s.enterLifecycle(lifeCancelling, lifeRunning, lifeRestarting, lifeRestartingUnprepared)
	if err != nil {
		return err
	}
	defer s.setLifecycle(lifeRunning)
	if prev == lifeRestartingUnprepared {
		return nil
	}
	s.mu.Lock()
	resume := s.quitNet != quitNetLive
	s.quitNet = quitNetLive
	s.st.HelperCore = false
	s.saveState()
	s.event("restart", "restart cancelled: the new Linker could not be started")
	s.mu.Unlock()
	if resume {
		err = s.resume(true)
	}
	return err
}

// UpdateLoop checks for releases now and then (the result shows in the app).
func (s *Service) UpdateLoop(ctx context.Context) {
	if s.noUpdates != "" {
		return
	}
	t := time.NewTicker(time.Hour)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return
	case <-time.After(2 * time.Minute): // let the core come up first
	}
	for {
		s.UpdateInfo(ctx, false)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
