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
	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/update"
	"github.com/chenhg5/linker/internal/version"
)

// UpdateEvery is how often Linker looks for a newer release by itself.
var UpdateEvery = time.Hour

// updateFresh is how recent a good answer from GitHub must be for a
// download or install to use it without asking again.
var updateFresh = time.Minute

// updateOnShow is the least time between the checks that showing the app's
// window starts (CheckUpdateOnShow).
var updateOnShow = 10 * time.Minute

type updateState struct {
	mu         sync.Mutex
	rel        *update.Release
	checked    time.Time // the last check, even a failed one
	okAt       time.Time // the last check GitHub answered
	showAt     time.Time // the last check CheckUpdateOnShow started
	err        string
	errKind    string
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
// With update reminders off (settings update_reminders) only force checks.
func (s *Service) UpdateInfo(ctx context.Context, force bool) api.UpdateInfo {
	info := api.UpdateInfo{Current: version.Version}
	reminders, dismissed := s.updateReminders()
	info.Reminders, info.Dismissed = reminders, dismissed
	if s.noUpdates != "" {
		info.Disabled = s.noUpdates
		return info
	}
	u := &s.update
	u.mu.Lock()
	due := force || (reminders && (u.checked.IsZero() || time.Since(u.checked) > UpdateEvery))
	u.mu.Unlock()
	if due {
		s.checkUpdate(ctx, reminders)
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	info.CheckedAt, info.Error, info.ErrorKind = u.checked, u.err, u.errKind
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

// updateReminders reports the update_reminders setting and the release
// dismissed.
func (s *Service) updateReminders() (on bool, dismissed string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.st.NoUpdateReminders, s.st.UpdateDismissed
}

// DismissUpdate stops reminding of version (empty: of none). It answers
// the update state.
func (s *Service) DismissUpdate(ctx context.Context, req api.UpdateDismiss) (api.UpdateInfo, error) {
	v := strings.TrimSpace(req.Version)
	if !req.DryRun {
		s.mu.Lock()
		if s.st.UpdateDismissed != v {
			s.st.UpdateDismissed = v
			s.saveState()
		}
		s.mu.Unlock()
	}
	info := s.UpdateInfo(ctx, false)
	if req.DryRun {
		info.Dismissed = v
	}
	return info, nil
}

// checkUpdate asks GitHub for the latest release; announce says to tell
// (an event and its notification) when a newer one turns up.
func (s *Service) checkUpdate(ctx context.Context, announce bool) {
	cctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	// A route may answer HTTP 200 after an earlier route failed, but its
	// body can still fail validation. Retain those earlier failures too.
	partial := make(map[string][]update.Attempt)
	get := func(ctx context.Context, address string) ([]byte, error) {
		var failed []update.Attempt
		body, err := s.updateCheckGet(ctx, address, &failed)
		if err == nil && len(failed) > 0 {
			partial[address] = failed
		}
		return body, err
	}
	rel, err := update.LatestFrom(cctx, get, s.updateAPI, s.updateSums)
	if check, ok := err.(*update.CheckError); ok {
		withParse := func(address string, cause error) error {
			if failed := partial[address]; len(failed) > 0 {
				return &update.AttemptsError{Attempts: append(failed, update.Attempt{Way: wayDirect, Err: cause})}
			}
			return cause
		}
		check.API = withParse(s.updateAPI, check.API)
		check.Fallback = withParse(s.updateSums, check.Fallback)
	}
	u := &s.update
	u.mu.Lock()
	defer u.mu.Unlock()
	u.checked = time.Now()
	if err != nil {
		u.err = update.BriefError(err) // the release known before stays
		u.errKind = update.ErrorKind(err)
		return
	}
	u.okAt = u.checked
	newly := u.rel == nil || u.rel.Tag != rel.Tag
	u.rel, u.err, u.errKind = rel, "", ""
	if newly && announce && update.Newer(version.Version, rel.Tag) {
		s.eventCode("update", sum(api.EvUpdateAvailable, "Linker %s is out (this is %s)", "version", rel.Tag, "current", version.Version))
	}
}

// freshRelease asks GitHub for the latest release again unless the last
// good answer is under updateFresh old, so a download gets the release out
// now rather than one looked up hours ago (a release made since would
// otherwise be skipped: the app updated to an old version and offered the
// new one right after). When GitHub cannot be reached the release known
// before is used. Nothing is asked while a download runs.
func (s *Service) freshRelease(ctx context.Context) {
	u := &s.update
	u.mu.Lock()
	skip := u.downloading || (!u.okAt.IsZero() && time.Since(u.okAt) < updateFresh)
	u.mu.Unlock()
	if skip || s.noUpdates != "" {
		return
	}
	reminders, _ := s.updateReminders()
	s.checkUpdate(ctx, reminders)
}

// CheckUpdateOnShow looks for a newer release in the background when the
// app's window is shown or focused, with update reminders on, unless
// Linker looked in the last updateOnShow. The first check after a start is
// UpdateLoop's, once the core is up.
func (s *Service) CheckUpdateOnShow() {
	if s.noUpdates != "" {
		return
	}
	if reminders, _ := s.updateReminders(); !reminders {
		return
	}
	u := &s.update
	u.mu.Lock()
	last := u.checked
	if u.showAt.After(last) {
		last = u.showAt
	}
	due := !u.checked.IsZero() && !u.downloading && time.Since(last) > updateOnShow
	if due {
		u.showAt = time.Now()
	}
	u.mu.Unlock()
	if due {
		go s.checkUpdate(context.Background(), true)
	}
}

// DownloadUpdate downloads this computer's file of the latest release and
// verifies it against the release's SHA256SUMS. It asks GitHub first
// (freshRelease), so a file downloaded earlier that a newer release has
// replaced is not used: the newer one is downloaded instead, and the older
// downloads are removed.
func (s *Service) DownloadUpdate(ctx context.Context) (api.UpdateInfo, error) {
	u := &s.update
	u.mu.Lock()
	busy := u.downloading
	u.mu.Unlock()
	if busy {
		return s.UpdateInfo(ctx, false), errorf(api.CodeConflict, "wait for the download in progress", "already downloading")
	}
	s.freshRelease(ctx)
	info := s.UpdateInfo(ctx, false)
	switch {
	case info.Disabled != "":
		return info, errorf(api.CodeUnsupported, "", "this build does not update itself: %s", info.Disabled)
	case info.Latest == "" && info.Error != "":
		return info, errorf(api.CodeUnavailable, "try again later", "could not look for releases: %s", info.Error)
	case !info.Newer:
		return info, errorf(api.CodeInvalid, "", "Linker %s is up to date", info.Current)
	case info.Asset == "":
		return info, errorf(api.CodeUnsupported, "download the release yourself: "+info.URL, "the release has no app for this system")
	case info.Downloaded:
		return info, nil
	}
	u.mu.Lock()
	if u.downloading {
		u.mu.Unlock()
		return info, errorf(api.CodeConflict, "wait for the download in progress", "already downloading")
	}
	if u.rel == nil || u.rel.Tag != info.Latest {
		// Another check found a newer release since info was read.
		u.mu.Unlock()
		return s.UpdateInfo(ctx, false), errorf(api.CodeConflict, "try again", "a newer release turned up; download that")
	}
	// The download outlives the request that started it (an app reload,
	// a CLI that gives up) and stops only by CancelUpdateDownload.
	dctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	rel := u.rel
	// The release says the file's size, so progress has a total before the
	// server answers (and when it sends no length).
	var size int64
	if rel != nil {
		size = rel.Sizes[info.Asset]
	}
	u.downloading, u.cancel, u.done, u.total, u.dlErr, u.dlErrCode = true, cancel, 0, size, "", ""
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

	sums, err := s.updateGet(dctx, rel.Assets["SHA256SUMS"])
	if err != nil {
		return fail(err, "try again later", "SHA256SUMS: %s", shortError(err))
	}
	want, err := update.Checksum(sums, info.Asset)
	if err != nil {
		return fail(err, "", "%v", err)
	}
	// Through Linker first (the line chosen on Home, then the proxy port),
	// then directly (see updateClients).
	// Each way continues what the one before got (update.DownloadProgress).
	var path string
	routes := s.updateClients()
	again := false
	for i := 0; i < len(routes); i++ {
		r := routes[i]
		starts := s.coreStarts.Load()
		cctx, ccancel := context.WithTimeout(dctx, 15*time.Minute)
		path, err = update.DownloadProgress(cctx, r.client, rel.Assets[info.Asset], s.updatesDir(), info.Asset, want, func(done, total int64) {
			if total <= 0 {
				total = size
			}
			u.mu.Lock()
			u.done, u.total = done, total
			u.mu.Unlock()
		})
		ccancel()
		if err == nil || dctx.Err() != nil || errors.Is(err, update.ErrChecksum) {
			break
		}
		// Linker reloaded its core meanwhile (an app's route, a rule, a
		// line: V2EX #208), which drops connections through it. That says
		// nothing about the way: go on through Linker once more, from where
		// the download stopped, before trying directly.
		if r.viaLinker && !again && s.reloadedSince(starts) {
			again = true
			s.event("update", "Linker reloaded during the download; going on through Linker")
			routes = s.updateClients()
			i--
		}
	}
	if err != nil {
		return fail(err, "try again later, or download it from "+info.URL, "download: %s", shortError(err))
	}
	u.mu.Lock()
	prev := u.downloaded
	u.downloaded = path
	u.mu.Unlock()
	s.event("update", "downloaded and verified %s", info.Asset)
	// Older downloads are of no use now: the file downloaded before (any
	// system) and Windows release files left from earlier runs.
	if prev != "" && prev != path {
		os.Remove(prev)
	}
	update.PruneUpdates(s.updatesDir(), info.Asset)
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

// updateClients are the ways to download an update, in order: through
// the line chosen on Home while Linker runs with one (its own port for
// its downloads, as subscriptions retry: whatever the rules say, so a
// rule that sends GitHub out directly does not leave an update crawling
// on a network where GitHub is slow, V2EX #333), then through Linker's
// proxy port, so GitHub is reached the way the user's rules send it,
// then directly. Linker's own requests do not go
// through the system proxy, so with only the system proxy on (no enhanced
// mode) a direct download of GitHub failed or crawled on networks where
// it is blocked or slow, and the update never finished. A server that
// stops sending is given up on (update.StallTimeout) for the next way.
func (s *Service) updateClients() []updateRoute {
	var out []updateRoute
	for _, w := range s.linkerWays() {
		c := &http.Client{Timeout: 15 * time.Minute, Transport: &http.Transport{Proxy: http.ProxyURL(w.proxy), ResponseHeaderTimeout: 20 * time.Second, IdleConnTimeout: oneOffIdle}}
		out = append(out, updateRoute{client: c, viaLinker: true, way: w.way})
	}
	// Give up waiting for the server's answer after 20 seconds so a
	// blocked network moves on quickly.
	direct := http.DefaultTransport.(*http.Transport).Clone()
	direct.ResponseHeaderTimeout = 20 * time.Second
	return append(out, updateRoute{client: &http.Client{Timeout: 15 * time.Minute, Transport: direct}})
}

// updateRoute is one way to download an update.
type updateRoute struct {
	client    *http.Client
	viaLinker bool
	way       string
}

// linkerWay is a way through Linker's core for its own downloads.
type linkerWay struct {
	way   string
	proxy *url.URL
}

// Names of the ways in update errors.
const (
	wayLine   = "via the line chosen on Home"
	wayLinker = "via Linker"
	wayDirect = "direct"
)

// linkerWays are the ways through Linker while its core runs, in order:
// its port for its own downloads, which goes out by the line chosen on
// Home whatever the rules say (only while one is chosen), then the proxy
// port, by the rules.
func (s *Service) linkerWays() []linkerWay {
	if !s.core.Running() {
		return nil
	}
	var out []linkerWay
	if p := s.fetchVia.Load(); p != nil && *p != "" {
		out = append(out, linkerWay{wayLine, &url.URL{Scheme: "http", Host: *p, User: url.UserPassword(compile.FetchUser, s.fetchPass)}})
	}
	if host, port, err := s.listenHostPort(); err == nil {
		out = append(out, linkerWay{wayLinker, &url.URL{Scheme: "http", Host: net.JoinHostPort(host, strconv.Itoa(port))}})
	}
	return out
}

// linkerClients are http clients for linkerWays.
func (s *Service) linkerClients() []linkerClient {
	var out []linkerClient
	for _, w := range s.linkerWays() {
		out = append(out, linkerClient{w.way, &http.Client{Timeout: s.http.Timeout, Transport: &http.Transport{Proxy: http.ProxyURL(w.proxy), IdleConnTimeout: oneOffIdle}}})
	}
	return out
}

type linkerClient struct {
	way    string
	client *http.Client
}

// reloadedSince says the core started again after starts was read and
// runs now. A reload under way holds mu (apply, Start), so this waits for
// it to finish first: the connection drops while the old core stops.
func (s *Service) reloadedSince(starts uint64) bool {
	s.mu.Lock()
	running := s.core.Running()
	s.mu.Unlock()
	return running && s.coreStarts.Load() != starts
}

// updateCheckGet gives every route its own budget. Four 12-second attempts
// (API and manifest, through Linker and directly) fit in the 60-second
// check, and six 9-second ones with the line chosen on Home too.
// DownloadUpdate's checksum and asset timeouts remain independent of this.
func (s *Service) updateCheckGet(ctx context.Context, address string, failed *[]update.Attempt) ([]byte, error) {
	vias := s.linkerClients()
	budget := s.updateAttemptTimeout
	if budget <= 0 {
		budget = 12 * time.Second
		if len(vias) > 1 {
			budget = 9 * time.Second
		}
	}
	fetch := func(way string, client *http.Client) ([]byte, error) {
		attemptCtx, cancel := context.WithTimeout(ctx, budget)
		defer cancel()
		body, err := update.Fetch(attemptCtx, noDowngrade(client), address)
		if err != nil {
			*failed = append(*failed, update.Attempt{Way: way, Err: err})
		}
		return body, err
	}
	for _, via := range vias {
		if ctx.Err() != nil {
			break
		}
		if body, err := fetch(via.way, via.client); err == nil {
			return body, nil
		}
	}
	if ctx.Err() == nil {
		if body, err := fetch(wayDirect, s.http); err == nil {
			return body, nil
		}
	}
	if len(*failed) == 0 {
		*failed = append(*failed, update.Attempt{Way: wayDirect, Err: ctx.Err()})
	}
	return nil, &update.AttemptsError{Attempts: *failed}
}

// updateGet fetches the release information and checksums the way
// updateClients downloads: through Linker while it runs (the line chosen
// on Home, then the proxy port), then directly.
func (s *Service) updateGet(ctx context.Context, u string) ([]byte, error) {
	var first error
	for _, via := range s.linkerClients() {
		body, err := update.Fetch(ctx, noDowngrade(via.client), u)
		if err == nil {
			return body, nil
		}
		if first == nil {
			first = err // keep the first route's typed failure if none works
		}
		if ctx.Err() != nil {
			return nil, first
		}
	}
	body, err := update.Fetch(ctx, noDowngrade(s.http), u)
	if err != nil && first != nil {
		return nil, first
	}
	return body, err
}

// InstallUpdate installs the downloaded update (the app does this: it
// checks the file, quits, replaces itself and opens again). It downloads
// first when nothing is downloaded, or when a release newer than the
// downloaded file is out (DownloadUpdate asks GitHub), so the app never
// installs an update a newer one has replaced.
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
