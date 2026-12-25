// Package daemon is linkerd: it owns the profile, drives the proxy core,
// manages subscriptions and the system proxy, and serves the local API.
package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chenhg5/linker/internal/api"
	"github.com/chenhg5/linker/internal/appicon"
	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/core/dual"
	"github.com/chenhg5/linker/internal/core/remote"
	"github.com/chenhg5/linker/internal/migration"
	"github.com/chenhg5/linker/internal/netaudit"
	"github.com/chenhg5/linker/internal/netinfo"
	"github.com/chenhg5/linker/internal/node"
	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/route"
	"github.com/chenhg5/linker/internal/secretstore"
	"github.com/chenhg5/linker/internal/sysproxy"
	"github.com/chenhg5/linker/internal/update"
	"github.com/chenhg5/linker/internal/version"
	"gopkg.in/yaml.v3"
)

// SystemProxy abstracts the OS proxy settings (swapped out in tests).
type SystemProxy interface {
	Enable(host string, port int) error
	Disable() error
	Get() (sysproxy.Status, error)
}

type osProxy struct{}

func (osProxy) Enable(h string, p int) error  { return sysproxy.Enable(h, p) }
func (osProxy) Disable() error                { return sysproxy.Disable() }
func (osProxy) Get() (sysproxy.Status, error) { return sysproxy.Get() }

// Config configures a Service.
type Config struct {
	// Secrets keeps the WebDAV password and backup passphrase; nil: the
	// platform's (secretstore.Open), or the file store with
	// LINKER_SECRETS=file. Tests pass a file store.
	Secrets secretstore.Store
	// MigrationSources overrides the source locations for isolated tests.
	// It is independent of Home, which holds Linker's own configuration.
	MigrationSources *migration.Detector
	// NetworkAudit replaces host observations in isolated tests.
	NetworkAudit func(context.Context, []string) netaudit.Report
	Home         string
	Core         core.Core
	SystemProxy  SystemProxy // nil: the real OS settings
	HTTPClient   *http.Client
	// AppExe is the desktop app's executable; set by the app to enable
	// launch at login.
	AppExe string
	// TraceURL overrides DefaultTraceURL (tests).
	TraceURL string
	// InstallHelper installs or upgrades the Linker Helper for enhanced
	// mode (the app sets it; it asks for the administrator password).
	InstallHelper func() error
	// HelperSetup is how a person starts the Linker Helper when this
	// daemon cannot install it (no InstallHelper): the command to run and
	// whether it installs a service or runs in the foreground.
	HelperSetup api.HelperSetup
	// InstallUpdate installs a downloaded, verified release file and
	// restarts the app (the app sets it).
	InstallUpdate func(path string) error
	// NoUpdates, when set, says why this build does not look for updates
	// (a preview build).
	NoUpdates string
	// Server: the daemon runs as a service on a server without a desktop
	// (`linker server install`); the web UI hides what needs one.
	Server bool
	// UpdateAPI overrides update.DefaultAPI (tests).
	UpdateAPI string
	// Platform is "" on a desktop, or PlatformIOS / PlatformAndroid when
	// the daemon runs inside a phone app (mobile/linkerkit). On a phone the
	// core always runs in the system VPN (enhanced mode, whatever the
	// profile says) and the desktop's system integration is off: no system
	// proxy, no Linker Helper, no updates (the app store has them), no
	// migration from other apps' folders (the sandbox has none) and no
	// commands run.
	Platform string
	// ReadNetwork, if set, reads the current network for network
	// policies and SUBNET rules instead of asking the OS tools (which
	// phones do not have); the phone app supplies it.
	ReadNetwork func(context.Context) (netinfo.Snapshot, error)
}

// Config.Platform inside the phone apps.
const (
	PlatformIOS     = compile.PlatformIOS
	PlatformAndroid = compile.PlatformAndroid
)

// noSystemProxy is the SystemProxy of a platform that has none.
type noSystemProxy struct{}

func (noSystemProxy) Enable(string, int) error { return sysproxy.ErrUnsupported }
func (noSystemProxy) Disable() error           { return nil }
func (noSystemProxy) Get() (sysproxy.Status, error) {
	return sysproxy.Status{}, sysproxy.ErrUnsupported
}

// state is persisted runtime state that is not part of the profile.
type state struct {
	Selected map[string]string `json:"selected,omitempty"`
	// SystemProxy records that Linker turned the OS proxy on, so it is
	// turned off again on stop even after a crash.
	SystemProxy bool `json:"system_proxy,omitempty"`
	// SystemProxyServer is the endpoint installed by Linker, including across
	// a listen-address edit or an application restart.
	SystemProxyServer string `json:"system_proxy_server,omitempty"`
	// Running asks the daemon to start the core when it starts.
	Running bool `json:"running,omitempty"`
	// ResumeSystemProxy asks it to turn the OS proxy back on too: the app
	// was quit while Linker was the system proxy.
	ResumeSystemProxy bool `json:"resume_system_proxy,omitempty"`
	// HelperCore says the core was left running in the Linker Helper for
	// an update: the next daemon takes it over instead of starting its
	// own, so the proxy keeps working while Linker is replaced.
	HelperCore bool `json:"helper_core,omitempty"`
	// HideMenuBarSpeed: the app's menu-bar icon shows no speed (an app
	// preference, so not in the profile).
	HideMenuBarSpeed bool `json:"hide_menu_bar_speed,omitempty"`
	// ShowAtLogin: opened at login, the app shows its window (by default
	// it starts silently in the tray). LightweightWindow: closing the
	// window frees it. App preferences, so not in the profile.
	ShowAtLogin       bool `json:"show_at_login,omitempty"`
	LightweightWindow bool `json:"lightweight_window,omitempty"`
	// QuickLinksTrusted are the kinds of linker:// action the person chose
	// not to be asked about again (an app preference; see quickaction).
	QuickLinksTrusted []string `json:"quick_links_trusted,omitempty"`
	// LogLevel is the log setting (log_level); empty: DefaultLogLevel.
	LogLevel string `json:"log_level,omitempty"`
	// Accent is the UI's accent colour (accent); empty: none chosen yet,
	// api.DefaultAccent. A preference of this computer, so not in the
	// profile.
	Accent string `json:"accent,omitempty"`
	// HomeLayout is the UI's home page (home_layout); nil: the UI's
	// default. A preference of this computer, like Accent.
	HomeLayout *api.HomeLayout `json:"home_layout,omitempty"`
	// AutoBackup is the backup schedule and what it last did.
	AutoBackup autoBackupState `json:"auto_backup,omitzero"`
	// WebDAV is where backups are uploaded (the password is in the
	// secret store, not here).
	WebDAV webdavState `json:"webdav,omitzero"`
	// Notifications: the categories the person turned on or off (an app
	// preference); others follow api.NoteDefaults.
	Notifications map[string]bool `json:"notifications,omitempty"`
	// Layers are rules laid over the profile without changing it:
	// temporary rules (layers.go).
	Layers []layer `json:"layers,omitempty"`
	// Modules are the modules, in the order their rules apply
	// (modules.go).
	Modules []moduleMeta `json:"modules,omitempty"`
}

// subCache is the cached content of one subscription.
type subCache struct {
	Nodes     []node.Node `yaml:"nodes"`
	Format    string      `yaml:"format,omitempty"`
	UpdatedAt time.Time   `yaml:"updated_at,omitempty"`
	LastError string      `yaml:"last_error,omitempty"`
	// LastErrorCode and LastErrorArgs: which known problem it was.
	LastErrorCode string             `yaml:"last_error_code,omitempty"`
	LastErrorArgs map[string]string  `yaml:"last_error_args,omitempty"`
	Skipped       []node.SkippedItem `yaml:"skipped,omitempty"`
	// LastAttempt is the last fetch, successful or not; Failures counts
	// failed fetches in a row, for backing off (subRetryAfter).
	LastAttempt time.Time `yaml:"last_attempt,omitempty"`
	Failures    int       `yaml:"failures,omitempty"`
	// Usage is the plan's data and expiry (subscription-userinfo), and
	// Suggested the provider's update interval (profile-update-interval).
	Usage     *subUsage `yaml:"usage,omitempty"`
	Suggested string    `yaml:"suggested_interval,omitempty"`
	// Alerted is the plan alert last put in the event log, to note each
	// once.
	Alerted string `yaml:"alerted,omitempty"`
}

// Service implements the daemon's operations. It is safe for concurrent use.
type Service struct {
	cpu      cpuMeter  // GET /v1/performance
	perf     perfWatch // memory samples and alert, core starts
	logs     *logRing  // the latest log lines (logs.go)
	logState logState
	// fallbackNow is the member each fallback group used at the last look
	// (WatchFallback), to log switches.
	fallbackMu     sync.Mutex
	fallbackNow    map[string]string
	smartSeen      map[string]time.Time // latest switch seen per smart group
	migration      migrationState
	collectNetwork func(context.Context, []string) netaudit.Report
	home           string
	appExe         string
	// installHelper installs the Linker Helper (Config.InstallHelper).
	installHelper func() error
	helperSetup   api.HelperSetup
	installUpdate func(path string) error
	// gatewayOn mirrors prof.GatewayOn() for readers that do not hold mu
	// (usage sampling): LAN devices then arrive through the TUN inbound.
	gatewayOn atomic.Bool
	noUpdates string
	server    bool // runs as a server's service (Config.Server)
	updateAPI string
	update    updateState
	core      core.Core
	sys       SystemProxy
	http      *http.Client

	// ctrl and secret address the core's private stats API.
	ctrl, secret string
	// ctrlTUN is the controller address of the core in the Linker Helper:
	// its own, because macOS keeps a port that root's closed connections
	// were using from being taken by another user for about 30 seconds.
	ctrlTUN string
	// handing is set while the core is being moved into the helper for an
	// update (see handOffToHelper).
	handing bool
	// quitNet is how far quit or restart network recovery got (guarded
	// by mu); life is the quit/restart phase (guarded by lifecycleMu).
	// See lifecycle.go.
	quitNet quitNetStage
	// stateWritten is what state.json last received (writeState).
	stateWritten []byte
	lifecycleMu  sync.Mutex
	life         lifecyclePhase
	traffic      trafficState
	apps         appTracker
	reqs         requestLog
	delays       delayCache
	// settingsMu serializes settings writes (SetSettings, PatchSettings).
	settingsMu sync.Mutex
	usage      usageLog
	// The network the computer is on (guarded by netMu alone) and what its
	// policy overlays (netOv, guarded by mu). See network.go.
	netMu    sync.Mutex
	netSnap  netinfo.Snapshot
	netKnown bool
	netRead  func(context.Context) (netinfo.Snapshot, error)
	// netChanged carries NetworkChanged to WatchNetwork on phones.
	netChanged chan struct{}
	// platform is Config.Platform.
	platform string
	netOv    netOverlay
	regions  regionCache
	unlock   unlockState
	icons    *appicon.Cache
	speed    speedState
	events   eventLog
	notes    noteStore
	// layers is what the last build laid over the profile (layers.go);
	// layerSkipped notes layers left out, so it is said once.
	layers layerView
	ovr    overrideView
	// builtRules are the rule layers of the latest build (ruleLayers);
	// runRules those of the config the core runs (startCore).
	builtRules    map[string]string
	runRules      atomic.Pointer[map[string]string]
	builtIndexes  map[string]int
	runReferences atomic.Pointer[ruleReferences]
	// Named DNS lookup explanations must not describe a revision that
	// failed to replace the running core. Protected by mu.
	builtNamedDNS, runNamedDNS bool
	// The same pair for ipv6_allow_ula: whether the last built and the
	// running config rely on the core's public IPv6 DNS filter.
	builtULA, runULA bool
	// helperFirst marks a dry run of turning enhanced mode on where the real
	// run installs or updates the Linker Helper before applying (SetTUN).
	helperFirst        bool
	runDNSRevision     string
	runDNSGeneration   uint64
	dnsReloadSuspended bool
	layerSkipped       map[string]bool
	// mods is each module's content (read once), modView how the last
	// build used it, modPreviews modules waiting to be added (modules.go).
	mods        map[string]*profile.Module
	modView     map[string]modView
	modPreviews map[string]*modPreview
	// clock is time.Now, or a test's clock.
	clock func() time.Time
	// secrets keeps the WebDAV password and backup passphrase
	// (secretsStore opens it on first use).
	secrets     secretstore.Store
	secretsOnce sync.Once
	// extraSecrets are secrets known only at run time (the WebDAV password
	// and passphrase once used), masked in the log too.
	extraSecrets []string
	// autoBackupRun keeps scheduled backups one at a time;
	// autoBackupFrom is when the loop's start delay is over;
	// autoBackupTimes, in tests, replaces the start delay and the tick.
	autoBackupRun   sync.Mutex
	autoBackupFrom  time.Time
	autoBackupTimes func() (delay, tick time.Duration)
	alerts          alertWatch
	// wantSel is the member each select group should start on, from the
	// last build; reselect applies it after the core starts.
	wantSel map[string]string
	// builtFiles are the rule list files from the last successful build;
	// compiledFiles are those loaded by the running core.
	builtFiles    map[string]compile.LocalRuleSet
	compiledFiles map[string]compile.LocalRuleSet
	// geoUsed are the geo rule sets the last build used (rulesets.go).
	geoMu   sync.Mutex
	geoUsed []compile.GeoSet
	// builtGeo are the geo sets of the latest build: a preview's are not
	// recorded, only those of a build the core loads.
	builtGeo []compile.GeoSet
	// ruleFileOverride replaces rule set copies in build with candidate
	// files while a downloaded copy is checked, and checkOnlyBuild marks
	// that build as a check that changes no state (checkBuildLocked).
	// Guarded by mu.
	ruleFileOverride map[string]compile.LocalRuleSet
	checkOnlyBuild   bool
	// reloadPending is an automatic reload that waits for the Linker
	// Helper to answer (network.go). Guarded by mu.
	reloadPending *pendingReload
	// updMu lets one rule set or rule list update run at a time.
	updMu sync.Mutex
	// storeMu guards writing a rule set copy and its metadata.
	storeMu  sync.Mutex
	traceURL atomic.Value // string

	// spCache holds the last OS proxy reading; reading it runs
	// networksetup on macOS, too slow for once-a-second polling.
	spMu    sync.Mutex
	spAt    time.Time
	spCache *sysproxy.Status
	// proxyMu serializes OS proxy changes with profile changes that need
	// to retarget them. Acquire it before mu.
	proxyMu sync.Mutex

	// bg is the work the service started on its own (background.go).
	bg background

	restorePreviews map[string]restorePreview
	rulePreviews    map[string]ruleEditPreview
	restoring       bool // guarded by mu; selections are supplied by a confirmed restore
	mu              sync.Mutex
	prof            *profile.Profile
	rev             string
	st              state
	subs            map[string]*subCache
	lastErr         string
	// lastDiagnosis is the last Diagnose result, for Diagnostics.
	lastDiagnosis *api.Diagnosis
	startIssue    *api.StartIssue
	warnings      []string
	// tn is the embedded tailnet's daemon side (tailnet.go); tsync its
	// hand-over to the Linker Helper (tailnet_helper.go).
	tn    tailnetRun
	tsync tailnetSync
}

// privateAddr returns a free loopback address for the core's stats API.
func privateAddr() string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "127.0.0.1:19090"
	}
	defer l.Close()
	return l.Addr().String()
}

// freeListen returns 127.0.0.1:<first free port in [from, to]>, or from.
func freeListen(from, to int) string {
	for p := from; p <= to; p++ {
		addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(p))
		if l, err := net.Listen("tcp", addr); err == nil {
			l.Close()
			return addr
		}
	}
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(from))
}

// Paths inside the home directory.
func (s *Service) profilePath() string { return filepath.Join(s.home, "profile.yaml") }
func (s *Service) statePath() string   { return filepath.Join(s.home, "state.json") }
func (s *Service) cachePath() string   { return filepath.Join(s.home, "cache.db") }
func (s *Service) subPath(name string) string {
	return filepath.Join(s.home, "subscriptions", safeName(name)+".yaml")
}

var unsafeChars = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func safeName(name string) string {
	h := sha256.Sum256([]byte(name))
	return unsafeChars.ReplaceAllString(name, "_") + "-" + hex.EncodeToString(h[:4])
}

// DefaultHome is the per-user data directory (LINKER_HOME overrides it).
func DefaultHome() (string, error) {
	if h := os.Getenv("LINKER_HOME"); h != "" {
		return h, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "linker"), nil
}

// New loads (or creates) the profile and state under cfg.Home.
func New(cfg Config) (*Service, error) {
	if cfg.Core == nil {
		return nil, errors.New("daemon: no core")
	}
	s := &Service{collectNetwork: cfg.NetworkAudit, home: cfg.Home, appExe: cfg.AppExe, installHelper: cfg.InstallHelper, helperSetup: cfg.HelperSetup, installUpdate: cfg.InstallUpdate,
		noUpdates: cfg.NoUpdates, server: cfg.Server, updateAPI: cfg.UpdateAPI, core: cfg.Core, sys: cfg.SystemProxy, http: cfg.HTTPClient, subs: map[string]*subCache{}, logs: newLogRing(),
		secrets: cfg.Secrets}
	s.platform, s.netRead = cfg.Platform, cfg.ReadNetwork
	s.netChanged = make(chan struct{}, 1)
	if h, ok := s.core.(interface{ SetHelperHooks(dual.HelperHooks) }); ok {
		h.SetHelperHooks(&s.tsync) // the tailnet's identity and files in enhanced mode
	}
	if s.mobile() {
		s.usage.noLocals = true
		if s.sys == nil {
			s.sys = noSystemProxy{}
		}
		if s.noUpdates == "" {
			s.noUpdates = "Linker on phones is updated by the app store"
		}
		if cfg.MigrationSources == nil {
			cfg.MigrationSources = migration.New(migration.Options{Platform: cfg.Platform})
		}
		if s.netRead == nil {
			s.netRead = func(context.Context) (netinfo.Snapshot, error) {
				return netinfo.Snapshot{}, errors.New("the network is not known on this device")
			}
		}
	}
	s.migration.sources = cfg.MigrationSources
	if s.migration.sources == nil {
		s.migration.sources = migration.System()
	}
	if s.updateAPI == "" {
		s.updateAPI = update.DefaultAPI
		if v := os.Getenv("LINKER_UPDATE_API"); v != "" {
			s.updateAPI = v // a staging release feed (testing)
		}
	}
	s.ctrl, s.secret = privateAddr(), NewToken()
	s.ctrlTUN = privateAddr()
	for s.ctrlTUN == s.ctrl {
		s.ctrlTUN = privateAddr()
	}
	s.traceURL.Store(DefaultTraceURL)
	if cfg.TraceURL != "" {
		s.traceURL.Store(cfg.TraceURL)
	}
	s.regions.load(filepath.Join(cfg.Home, "regions.json"))
	s.icons = appicon.NewCache(filepath.Join(cfg.Home, "icons"))
	s.speed.load(filepath.Join(cfg.Home, "speeds.json"))
	s.usage.load(filepath.Join(cfg.Home, "stats.json"))
	s.delays.load(filepath.Join(cfg.Home, "delays.json"))
	s.loadUnlock()
	if exe, err := os.Executable(); err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			exe = real
		}
		s.apps.self = exe
	}
	if s.sys == nil {
		s.sys = osProxy{}
	}
	if s.http == nil {
		s.http = &http.Client{Timeout: 30 * time.Second}
	}
	if err := os.MkdirAll(s.home, 0o700); err != nil {
		return nil, err
	}
	p, err := profile.Load(s.profilePath())
	switch {
	case errors.Is(err, os.ErrNotExist):
		p = profile.Default()
		// 7890 is popular (Clash, SSH tunnels): take the first free port.
		p.Listen, p.BrowserListen = freeListen(7890, 7899), freeListen(7900, 7909)
		if err := p.Save(s.profilePath()); err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	}
	if migrateAutoGroups(p) {
		// Linker's own automatic groups now choose per destination.
		if err := p.Save(s.profilePath()); err != nil {
			return nil, err
		}
	}
	if fixed := p.StripLegacyDNSFragments(); len(fixed) > 0 {
		// Older imports kept mihomo's "#outbound" suffix, which was always
		// ignored. Keep that direct behavior rather than refuse to start.
		if err := p.Save(s.profilePath()); err != nil {
			return nil, err
		}
		s.event("config", "DNS policies for %s: removed an ignored #outbound suffix from the server URL; they still resolve directly (use a named resolver to choose an outbound)", strings.Join(fixed, ", "))
	}
	s.prof = p
	s.gatewayOn.Store(p.GatewayOn())
	s.rev = revision(p)
	if b, err := os.ReadFile(s.statePath()); err == nil {
		_ = json.Unmarshal(b, &s.st)
		// A choice saved for a group that now picks by itself (Linker's
		// Auto, once a speed-picked select group) is dropped.
		if s.st.Selected != nil {
			s.st.Selected = selectOnly(p, s.st.Selected)
		}
	}
	s.notes.settings = maps.Clone(s.st.Notifications)
	for _, sub := range p.Subscriptions {
		s.loadSub(sub.Name)
	}
	s.applyLogLevel()
	s.updateLogSecrets()
	if ls, ok := cfg.Core.(core.LogSource); ok {
		ls.SetLogSink(s.coreLogSink)
	}
	return s, nil
}

func revision(p *profile.Profile) string {
	b, _ := p.Marshal()
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:6])
}

// saveState writes the state to the home directory. A Service without a
// home (as some tests make) keeps its state in memory only: a relative
// path would write into whatever directory the process runs in.
func (s *Service) saveState() {
	if s.home == "" {
		return
	}
	if err := s.writeState(false); err != nil {
		log.Printf("linkerd: save runtime state: %v", err)
	}
}

func (s *Service) loadSub(name string) *subCache {
	if c, ok := s.subs[name]; ok {
		return c
	}
	c := &subCache{}
	if b, err := os.ReadFile(s.subPath(name)); err == nil {
		_ = yaml.Unmarshal(b, c)
	}
	// Caches written before errors were scrubbed may hold the URL.
	c.LastError = scrubURLs(c.LastError, s.subURL(name))
	s.subs[name] = c
	return c
}

// subURL is the URL of the named subscription ("" if none).
func (s *Service) subURL(name string) string {
	for _, sub := range s.prof.Subscriptions {
		if sub.Name == name {
			return sub.URL
		}
	}
	return ""
}

func (s *Service) saveSub(name string, c *subCache) error {
	s.subs[name] = c
	b, err := yaml.Marshal(c)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.subPath(name)), 0o700); err != nil {
		return err
	}
	s.updateLogSecrets()
	return os.WriteFile(s.subPath(name), b, 0o600)
}

func (s *Service) subNodes(name string) []node.Node { return s.loadSub(name).Nodes }

// errorf builds an API error. Unavailable and conflict errors are
// retryable unless marked with actFirst.
func errorf(code, suggestion, format string, a ...any) *api.Error {
	return &api.Error{Code: code, Message: fmt.Sprintf(format, a...), Suggestion: suggestion,
		Retryable: code == api.CodeUnavailable || code == api.CodeConflict}
}

// actFirst marks e as not retryable as it is: something must change first
// (turn Linker on, preview again, pick another name), which the suggestion
// says. Retrying unchanged fails the same way.
func actFirst(e *api.Error) *api.Error {
	e.Retryable = false
	return e
}

// build resolves, compiles and checks p, with the network policy's
// overlay (mode, lines) on top.
func (s *Service) build(p *profile.Profile) (*profile.Resolved, *compile.Result, []byte, error) {
	// Overrides' groups and rules are applied before the layers, so the
	// applied copy no longer carries them: check them here.
	if errs := p.CheckOverrides(); len(errs) > 0 {
		return nil, nil, nil, errorf(api.CodeInvalid, "fix the overrides; `linker profile check` shows every problem", "%v", errors.Join(errs...))
	}
	// Only the profile in force gets its tailnet folders made: checking
	// another one, or a check-only build, changes nothing on disk.
	inForce := p == s.prof && !s.checkOnlyBuild
	p = s.withOverlay(p)
	if c := s.ovr.owner.Clashes; len(c) > 0 {
		var errs []error
		for _, w := range c {
			errs = append(errs, &profile.OverrideError{Override: w.Override, Code: w.Code, Msg: w.Text})
		}
		return nil, nil, nil, errorf(api.CodeInvalid, "rename the group or delete the existing one in the same override", "%v", errors.Join(errs...))
	}
	r, err := s.resolve(p)
	if err == nil {
		r.OverrideWarnings = append(slices.Clone(s.ovr.warnings), r.OverrideWarnings...)
	}
	if err != nil {
		e := errorf(api.CodeInvalid, "fix the profile; `linker profile check` shows every problem", "%v", err)
		if errors.Is(err, profile.ErrCycle) {
			reason(e, api.ReasonViaCycle)
		}
		tailscaleProfileReason(e, err)
		return nil, nil, nil, e
	}
	if p.GatewayOn() && !gatewayAllowed() {
		return nil, nil, nil, errorf(api.CodeUnsupported, "gateway is for Linux routers (OpenWrt): run `linker daemon run` as root there; on a computer use enhanced mode (tun) instead", "gateway mode needs Linux and root")
	}
	sel := s.startSelections(r)
	s.overlaySelections(r, sel)
	s.wantSel = sel
	files := s.ruleSetFiles(p)
	for key, f := range s.ruleFileOverride {
		files[key] = f
	}
	ctrl := s.ctrl
	remote := s.wantRemote(p)
	if remote {
		ctrl = s.ctrlTUN
	}
	platform := s.platform
	if platform == "" {
		platform = runtime.GOOS
	}
	noLinkerGroups := !s.mobile() && remote && hasLinkerGroups(r) && s.helperState() != "ready"
	if noLinkerGroups && len(r.DNS.Servers) > 0 {
		// The named DNS capability includes Linker's native fallback
		// semantics. A version difference alone does not require emulation.
		herr := s.checkNamedDNSHelper()
		if isHelperStateUnknown(herr) {
			return nil, nil, nil, herr // unknown is not "unsupported": do not emulate
		}
		noLinkerGroups = herr != nil
	}
	tn, err := s.tailnetOptions(p, inForce)
	if err != nil {
		return nil, nil, nil, err
	}
	var tnWarnings []string
	if !s.mobile() && !s.checkOnlyBuild {
		// A check-only build checks a rule set or the compiled rules, not
		// whether enhanced mode may start now.
		if err := tailnetExternalCheck(p, remote, &tnWarnings); err != nil {
			return nil, nil, nil, err
		}
	}
	res, err := compile.SingBox(r, compile.Options{Platform: platform, Tailnet: tn, Network: s.buildNetwork(), Selected: sel, CacheFile: s.cachePath(), Controller: ctrl, Secret: s.secret, RuleSetFiles: files, TUNIPv4Only: !s.mobile() && !hasIPv6(), TUNDNS: tunDNSListen,
		// LINKER_CORE_LOG (e.g. debug) raises the core's log level for
		// troubleshooting; in enhanced mode the log is the helper's.
		LogLevel: os.Getenv("LINKER_CORE_LOG"),
		// A Helper of another version may not know Linker's
		// load-balance and fallback outbounds; url-test stands in until
		// it is updated.
		NoLinkerGroups: noLinkerGroups})
	if err != nil {
		return nil, nil, nil, errorf(api.CodeInvalid, "", "compile: %v", err)
	}
	res.Warnings = append(res.Warnings, tnWarnings...)
	s.builtGeo = res.GeoSets // recorded when this build is loaded (startCore)
	// Override warnings (operations matching nothing now, fields a node
	// does not use, certificate checks turned off) and keys this version
	// does not know are shown with the compile warnings.
	for _, w := range r.OverrideWarnings {
		text := fmt.Sprintf("override %q: %s", w.Override, w.Text)
		if w.Node != "" {
			text = fmt.Sprintf("override %q, node %q: %s", w.Override, w.Node, w.Text)
		}
		res.Warnings = append(res.Warnings, text)
	}
	for _, k := range slices.Sorted(maps.Keys(p.Extra)) {
		res.Warnings = append(res.Warnings, fmt.Sprintf("unknown profile key %q: ignored (a typo, or a setting of a newer Linker; it is kept when the profile is saved)", k))
	}
	cfg := res.JSON()
	var names []string
	if rc, ok := s.core.(core.RuleChecker); ok {
		names, err = rc.CheckRules(cfg)
	} else {
		err = s.core.Check(cfg)
	}
	if err != nil {
		// The check runs in this process (core/dual checks with its local
		// core), so any error is a rejected configuration, even one that
		// wraps a URL or timeout error: never "the Helper did not answer".
		e := errorf(api.CodeInvalid, "this build may lack a protocol (see build tags) or the config uses an unsupported option", "%s", redactDNSURLs(err.Error(), p, s.prof))
		tailnetNotBuilt(e, err)
		return nil, nil, nil, e
	}
	s.builtRules = ruleLayers(names, res.RuleOrigin, func(i int) string {
		id, _ := s.layers.layerOf(i, s.ovr.owner)
		return id
	})
	s.builtIndexes = ruleIndexes(names, res.RuleOrigin, func(i int) (string, int) {
		return s.layers.layerOf(i, s.ovr.owner)
	})
	s.builtNamedDNS = len(r.DNS.Servers) > 0
	s.builtULA = s.allowULA(p)
	s.builtFiles = files
	return r, res, cfg, nil
}

// captureSelection stores the core's live select-group choices in state.
func (s *Service) captureSelection() {
	groups, err := s.core.Groups()
	if err != nil {
		return
	}
	if s.st.Selected == nil {
		s.st.Selected = map[string]string{}
	}
	for _, g := range groups {
		// A network policy's pick is not the person's: keep theirs.
		if _, overlaid := s.netOv.sel[g.Name]; overlaid {
			continue
		}
		// A temporary rule's own group is not either.
		if strings.HasPrefix(g.Name, tempGroupPrefix) {
			continue
		}
		// Nor a pick of an earlier network's policy that a reload still
		// waiting for the Linker Helper has not replaced yet.
		if p := s.reloadPending; p != nil {
			if _, stale := p.staleSel[g.Name]; stale {
				continue
			}
		}
		if g.Type == "select" && g.Selected != "" {
			s.st.Selected[g.Name] = g.Selected
		}
	}
	s.saveState()
}

// apply validates p and, unless dry, saves it and reloads a running core.
func (s *Service) apply(p *profile.Profile, dry bool, sm summary) (api.Change, error) {
	return s.applyConfig(p, dry, sm, "")
}

func (s *Service) applyConfig(p *profile.Profile, dry bool, sm summary, backupReason string) (api.Change, error) {
	clearRestoredMarks(p)
	// The new profile may bring other network policies: build with the
	// overlay it gives, and keep that only if the change is applied.
	prevOv := s.netOv
	n, known := s.Network()
	s.netOv = overlayFor(p, n, known, prevOv)
	_, res, cfg, err := s.build(p)
	if err != nil {
		s.netOv = prevOv
		return api.Change{}, err
	}
	ch := sm.change(api.Change{DryRun: dry, Revision: revision(p), Warnings: res.Warnings, Changes: profileChanges(s.prof, p)})
	if n := len(ch.Changes); n > api.MaxChangeItems {
		ch.Changes, ch.ChangesMore = ch.Changes[:api.MaxChangeItems], n-api.MaxChangeItems
	}
	ch.Changed = ch.Revision != s.rev
	if dry {
		_, err := s.checkULAChange(p)
		s.netOv = prevOv
		if err != nil {
			if !s.helperFirst {
				return api.Change{}, err
			}
			ch.Warnings = append(ch.Warnings, "turning enhanced mode on installs or updates the Linker Helper first: "+err.Error())
		}
		ch.Revision = s.rev
		return ch, nil
	}
	// Calls with s.prof explicitly refresh downloaded rules, subscription
	// data or locations without editing YAML. They must still reload.
	// So must an unchanged profile whose reload still waits for the Helper.
	if !ch.Changed && !s.restoring && p != s.prof && s.reloadPending == nil && !s.placementStale(p) {
		s.netOv = prevOv
		ch.Applied = true
		return ch, nil
	}
	named := len(p.DNS.Servers) > 0 || s.protectsDNS()
	var wasRunning bool
	if named {
		// Decide before committing the profile. A later status RPC can
		// fail even while the previous core is still accepting traffic.
		if s.st.HelperCore {
			if sw, ok := s.core.(switcher); ok && !sw.Remoted() {
				s.netOv = prevOv
				return api.Change{}, errorf(api.CodeUnavailable, "restart Linker or run `linker core stop` to recover the previous Helper first", "the previous Helper has not been taken over")
			}
		}
		wasRunning, err = s.coreRunningForDNSChange()
		if err != nil {
			s.netOv = prevOv
			return api.Change{}, err
		}
	}
	if len(p.DNS.Servers) > 0 && wasRunning && s.wantRemote(p) {
		if err := s.checkNamedDNSHelper(); err != nil {
			s.netOv = prevOv
			return api.Change{}, err
		}
	}
	ula, err := s.checkULAChange(p)
	if err != nil {
		s.netOv = prevOv
		return api.Change{}, err
	}
	if ula.involved {
		wasRunning = ula.running
	}
	if backupReason == "" && (len(s.prof.DNS.Servers) > 0 || len(p.DNS.Servers) > 0) &&
		(!slices.Equal(s.prof.DNS.Servers, p.DNS.Servers) || !slices.Equal(s.prof.DNS.Policy, p.DNS.Policy)) {
		backupReason = "before DNS resolver or policy change"
	}
	if !s.restoring && revision(p) != s.rev && (backupReason != "" || bulkRulesChanged(s.prof.Rules, p.Rules)) {
		if backupReason == "" {
			backupReason = "before bulk rule change"
		}
		currentOverlay := s.netOv
		s.netOv = prevOv
		info, backupErr := s.saveBackupLocked(backupReason)
		s.netOv = currentOverlay
		if backupErr != nil {
			s.netOv = prevOv
			return api.Change{}, backupErr
		}
		if info.ID != "" {
			at := info.CreatedAt
			ch.BackupID, ch.BackupAt = info.ID, &at
		}
	}
	if err := p.Save(s.profilePath()); err != nil {
		s.netOv = prevOv
		return api.Change{}, errorf(api.CodeInternal, "", "save profile: %v", err)
	}
	prevProfile := s.prof
	s.prof, s.rev, s.warnings = p, ch.Revision, res.Warnings
	s.updateLogSecrets()
	s.gatewayOn.Store(p.GatewayOn())
	ch.Applied = true
	if !named && !ula.involved {
		wasRunning = s.core.Running()
	}
	if wasRunning {
		// Capture the person's picks while the overlay in force until now
		// still says which live picks were a network policy's.
		cur := s.netOv
		s.netOv = prevOv
		if !s.restoring {
			s.captureSelection()
		}
		s.netOv = cur
		// Selections captured just now go into the reloaded config.
		_, _, cfg, err = s.build(p)
		if err != nil {
			if named {
				err = s.failDNSReload(err, len(p.DNS.Servers) > 0, prevProfile)
				err = s.savedDNSReloadError(ch, err, prevProfile)
				s.lastErr = err.Error()
			}
			return ch, err
		}
		if err := s.pickCore(p); err != nil {
			if !named && ula.involved && isHelperStateUnknown(err) && s.protectedHelperLocked() {
				// It answered before saving and stopped since: the running
				// core stays as it is until it answers again.
				s.markReloadPendingLocked(sm.text, err, nil)
				ch.Warnings = append(ch.Warnings, warnReloadLater)
				return ch, nil
			}
			if named {
				err = s.failDNSReload(err, len(p.DNS.Servers) > 0, prevProfile)
				err = s.savedDNSReloadError(ch, err, prevProfile)
				s.lastErr = err.Error()
			}
			return ch, err
		}
		if err := s.startCore(cfg, prevProfile); err != nil {
			if named {
				err = s.savedDNSReloadError(ch, err, prevProfile)
				s.lastErr = err.Error()
				return ch, err
			}
			s.lastErr = err.Error()
			return ch, actFirst(errorf(api.CodeUnavailable, "the profile was saved; run `linker core start` after fixing the cause", "reload: %v", err))
		}
		s.reselect()
		ch.Reloaded = true
		s.speed.markDirty()
		s.event("reload", "settings changed (%s); reloaded, so open connections restarted", sm.text)
		// New nodes (an import, a subscription update) get located too;
		// nodes with a recent result are skipped.
		s.locateInBackground()
	} else if ula.later {
		s.markReloadPendingLocked(sm.text, errHelperStatusUnknown(), nil)
		ch.Warnings = append(ch.Warnings, warnReloadLater)
	}
	return ch, nil
}

const warnReloadLater = "saved, but the Linker Helper does not answer, so its core may still run the previous configuration; Linker reloads it when the Helper answers"

// placementStale reports a running core that is not where p wants it (in
// the Helper or in-process), as after a Helper reinstall: an unchanged
// profile must still reload to move it.
func (s *Service) placementStale(p *profile.Profile) bool {
	sw, ok := s.core.(switcher)
	return ok && s.core.Running() && sw.Remoted() != s.wantRemote(p)
}

// mobile reports whether the daemon runs inside a phone app.
func (s *Service) mobile() bool { return compile.Mobile(s.platform) }

// switcher is a core that can run in the Linker Helper (core/dual).
type switcher interface {
	UseRemote(on bool) error
	Remoted() bool
	HelperReady(ctx context.Context) bool
}

// pickCore runs the next start in the Linker Helper when p asks for
// enhanced mode, in-process otherwise. Callers hold s.mu.
func (s *Service) pickCore(p *profile.Profile) error {
	sw, ok := s.core.(switcher)
	if !ok {
		if p.TUN && !s.mobile() {
			return errorf(api.CodeUnsupported, "enhanced mode needs the desktop app or `linker daemon run` with the Linker Helper", "enhanced mode is not available here")
		}
		return nil
	}
	was := sw.Remoted()
	remote := s.wantRemote(p)
	if remote && len(p.DNS.Servers) > 0 {
		if err := s.checkNamedDNSHelper(); err != nil {
			return err
		}
	}
	if remote && p.Tailscale != nil && !s.mobile() {
		if err := s.checkTailnetHelper(); err != nil {
			return err
		}
	}
	if remote && s.allowULA(p) {
		if err := s.checkIPv6ULAHelper(); err != nil {
			return err
		}
	}
	if err := sw.UseRemote(remote); err != nil {
		if errors.Is(err, dual.ErrNoHelper) {
			return actFirst(errorf(api.CodeUnavailable, "install the Linker Helper: the app asks for the administrator password once (or run `sudo linker helper install`)", "enhanced mode needs the Linker Helper, which is not running"))
		}
		return errorf(api.CodeInternal, "", "switching cores: %v", err)
	}
	switch {
	case !was && remote && !p.TUN:
		s.event("start", "the core keeps running in the Linker Helper (taken over after an update)")
	case !was && remote:
		s.event("start", "enhanced mode on: the core runs in the Linker Helper and takes every app's traffic")
	case was && !remote:
		s.event("start", "the core runs inside Linker again")
	case was && remote && !p.TUN:
		s.event("start", "enhanced mode off: apps that use the system proxy go through Linker; the core stays in the Linker Helper until Linker restarts")
	}
	return nil
}

func (s *Service) checkNamedDNSHelper() error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var supported bool
	switch h := s.core.(type) {
	case interface {
		HelperSupportsNamedDNSContext(context.Context) (bool, error)
	}:
		var err error
		supported, err = h.HelperSupportsNamedDNSContext(ctx)
		if err != nil {
			if remote.Unreachable(err) {
				return &helperStateUnknown{errorf(api.CodeUnavailable, "check that the Linker Helper is running, then try again", "the Linker Helper did not answer whether it supports named DNS resolvers")}
			}
			supported = false // an answer that is an error is not support
		}
	case interface{ HelperSupportsNamedDNS(context.Context) bool }:
		supported = h.HelperSupportsNamedDNS(ctx)
	default:
		return nil // only the daemon's dual core talks to the installed Helper
	}
	if !supported {
		return actFirst(errorf(api.CodeUnavailable, "start or update the Linker Helper before using named DNS resolvers in enhanced mode", "the Linker Helper does not advertise named DNS resolver support"))
	}
	return nil
}

// allowULA reports whether p runs the ipv6_allow_ula mode on this platform.
// As in the compiler, enhanced mode and the gateway need IPv6 on the system.
func (s *Service) allowULA(p *profile.Profile) bool {
	return !s.mobile() && p.IPv6AllowULA && p.IPv6Off() && (hasIPv6() || !p.TUN && !p.GatewayOn())
}

// checkULAChange refuses p before it is saved when a running core would
// have to reload into a Linker Helper that cannot filter public IPv6 (or
// does not say): once saved, every later reload would fail too. A stopped
// core is checked when it starts (pickCore). A Helper that does not say
// whether its core runs is not a stopped one, unless the core was stopped on
// purpose: p would be saved but never loaded. Turning ipv6_allow_ula or
// enhanced mode off is still saved then, or a dead Helper could never be
// left; so are downloaded nodes and rules (p is s.prof), whose files are
// replaced already. The reload waits for its answer. Callers hold s.mu.
func (s *Service) checkULAChange(p *profile.Profile) (c ulaChange, err error) {
	if !s.allowULA(p) && !s.runULA {
		return c, nil
	}
	c.involved = true
	c.running, err = s.coreRunningForDNSChange()
	if err != nil {
		off := !s.allowULA(p) || s.prof.TUN && !p.TUN
		if !s.st.Running || off || p == s.prof {
			c.later = s.st.Running
			return c, nil
		}
		return c, err
	}
	if c.running && s.allowULA(p) && s.wantRemote(p) {
		err = s.checkIPv6ULAHelper()
		if p == s.prof && isHelperStateUnknown(err) {
			c.running, c.later, err = false, true, nil
		}
	}
	return c, err
}

// ulaChange is what checkULAChange learned.
type ulaChange struct {
	// involved: ipv6_allow_ula is in the new profile or the running core.
	// Only then does running say whether the core runs.
	involved, running bool
	// later: the change is saved, and loaded once the Helper answers.
	later bool
}

// checkIPv6ULAHelper refuses enhanced mode with ipv6_allow_ula when the
// Linker Helper's core cannot filter public IPv6 DNS answers. An older
// Helper would accept the compiled config without filtering, so DIRECT
// could reach public IPv6.
func (s *Service) checkIPv6ULAHelper() error {
	h, ok := s.core.(interface {
		HelperSupportsIPv6ULAContext(context.Context) (bool, error)
	})
	if !ok {
		return nil // only the daemon's dual core talks to the installed Helper
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	supported, err := h.HelperSupportsIPv6ULAContext(ctx)
	if err != nil && remote.Unreachable(err) {
		return &helperStateUnknown{errorf(api.CodeUnavailable, "check that the Linker Helper is running, then try again", "the Linker Helper did not answer whether it filters public IPv6")}
	}
	if err != nil || !supported {
		return actFirst(errorf(api.CodeUnavailable, "install or update the Linker Helper (the app offers to), or turn ipv6_allow_ula off", "the Linker Helper is too old to filter public IPv6 in enhanced mode"))
	}
	return nil
}

// helperStateUnknown marks a failure to learn the Helper's state (it could
// not be reached or did not answer in time), as opposed to a configuration
// it rejected. A reload that fails this way keeps the running core.
type helperStateUnknown struct{ err *api.Error }

func (e *helperStateUnknown) Error() string { return e.err.Error() }
func (e *helperStateUnknown) Unwrap() error { return e.err }

func isHelperStateUnknown(err error) bool {
	var u *helperStateUnknown
	return errors.As(err, &u)
}

// wantRemote reports whether p's core runs in the Linker Helper: in
// enhanced mode, and also after enhanced mode is turned off while the
// helper's core runs. Moving the core back into Linker then would mean
// waiting for the proxy port: on macOS a port another user (root) used
// stays closed to Linker while its connections linger in TIME_WAIT,
// about 30 seconds. With ipv6_allow_ula already in use and a Helper that
// says it cannot filter public IPv6 it moves back all the same: that core
// cannot be reloaded where it is, and would keep enhanced mode on. (Turning
// the setting on is refused instead, see checkULAChange.) Callers hold s.mu.
func (s *Service) wantRemote(p *profile.Profile) bool {
	if p.TUN {
		return true
	}
	sw, ok := s.core.(switcher)
	if !ok {
		return false
	}
	if !s.handing && sw.Remoted() && s.allowULA(p) && (s.runULA || s.allowULA(s.prof)) {
		if err := s.checkIPv6ULAHelper(); err != nil && !isHelperStateUnknown(err) {
			return false
		}
	}
	if s.handing || (s.st.HelperCore && (s.protectsDNS() || s.helperCoreRunning())) {
		return true // handing it over for an update, or taking it over after one
	}
	if sw.Remoted() && s.protectsDNS() && s.runDNSRevision != "" {
		return true // keep the active Helper even if its status RPC is unavailable
	}
	return sw.Remoted() && s.core.Running()
}

// helperCoreRunning reports whether the Linker Helper runs a core.
func (s *Service) helperCoreRunning() bool {
	h, ok := s.core.(interface{ HelperRunning() bool })
	return ok && h.HelperRunning()
}

// handOffToHelper moves a running core into the Linker Helper before Linker
// quits for an update, and marks it to be taken over by the next daemon.
// Root takes the proxy port at once (another user would wait for its
// closed connections), so only connections open at that moment restart.
// Without a helper nothing changes: the update then interrupts the proxy
// for the few seconds Linker is away.
func (s *Service) handOffToHelper() {
	s.mu.Lock()
	defer s.mu.Unlock()
	sw, ok := s.core.(switcher)
	if !ok || !s.core.Running() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	ready := sw.HelperReady(ctx)
	cancel()
	if !ready {
		return
	}
	if !sw.Remoted() {
		s.captureSelection()
		s.handing = true // build gives it the helper's controller address
		_, _, cfg, err := s.build(s.prof)
		s.handing = false
		if err == nil && len(s.prof.DNS.Servers) > 0 {
			err = s.checkNamedDNSHelper()
		}
		if err == nil && s.allowULA(s.prof) {
			err = s.checkIPv6ULAHelper()
		}
		if err == nil {
			err = sw.UseRemote(true)
		}
		if err == nil {
			err = s.startCore(cfg)
		}
		if err != nil {
			s.event("update", "could not hand the core to the Linker Helper (%v); the proxy pauses during the update", err)
			// Back inside Linker, as before.
			if sw.Remoted() && sw.UseRemote(false) == nil {
				_ = s.startCore(cfg)
			}
			return
		}
		s.reselect()
	}
	s.st.HelperCore = true
	s.saveState()
	s.event("update", "the core runs in the Linker Helper while Linker updates")
}

func hasLinkerGroups(r *profile.Resolved) bool {
	for _, g := range r.Groups {
		if g.Type == profile.GroupLoadBalance || g.Type == profile.GroupFallback || g.Type == profile.GroupSmart {
			return true
		}
	}
	return false
}

// helperState is "ready", "outdated" (answering, but incompatible core
// or RPC protocol), "missing" (enhanced mode
// possible, helper not answering) or "" (not available in this build).
// It reads only the immutable core and helper state, so callers need not
// hold s.mu.
func (s *Service) helperState() string {
	state, _ := s.helperStatus()
	return state
}

// helperStatus is helperState plus whether a ready Helper comes from
// another Linker release: it still works (compatibility follows the core
// and the RPC protocol, not release numbers), but an update is offered so
// Helper-side fixes reach it.
func (s *Service) helperStatus() (state string, update bool) {
	sw, ok := s.core.(switcher)
	if !ok {
		return "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	if h, ok := s.core.(interface {
		HelperCompatibility(context.Context) (bool, string, error)
	}); ok {
		compatible, release, err := h.HelperCompatibility(ctx)
		if err != nil {
			return "missing", false
		}
		if !compatible {
			return "outdated", false
		}
		return "ready", release != "" && release != version.Version
	}
	if h, ok := s.core.(interface {
		HelperCompatible(context.Context) (bool, error)
	}); ok {
		compatible, err := h.HelperCompatible(ctx)
		if err != nil {
			return "missing", false
		}
		if !compatible {
			return "outdated", false
		}
		return "ready", false
	}
	if !sw.HelperReady(ctx) {
		return "missing", false
	}
	if v, ok := s.core.(interface{ HelperVersion() string }); ok {
		// A helper from before versions were reported says nothing: it is
		// older than this Linker too.
		if v.HelperVersion() != version.Version {
			return "outdated", false
		}
	}
	return "ready", false
}

// reselect sets every select group to the member Linker chose for it.
// The core's cache file restores each selector's last member when it
// starts, which can differ (a member picked just before a reload, an
// out-of-date pick): Linker's choice wins. Callers hold s.mu.
func (s *Service) reselect() {
	for g, m := range s.wantSel {
		_ = s.core.Select(g, m)
	}
}

// statusView copies only the parts of the profile that Status and LAN read
// after releasing s.mu (groups, names, gateway, listener). A full Clone
// re-encodes every node, on every poll, under the global lock.
func statusView(p *profile.Profile) *profile.Profile {
	v := &profile.Profile{Listen: p.Listen, AllowLAN: p.AllowLAN, TUN: p.TUN,
		Nicknames: maps.Clone(p.Nicknames), Via: maps.Clone(p.Via), Groups: make([]profile.Group, len(p.Groups))}
	for i, g := range p.Groups {
		g.Proxies, g.Use = slices.Clone(g.Proxies), slices.Clone(g.Use)
		v.Groups[i] = g
	}
	if p.Gateway != nil {
		gw := *p.Gateway
		gw.Interfaces, gw.ExcludeMAC = slices.Clone(gw.Interfaces), slices.Clone(gw.ExcludeMAC)
		v.Gateway = &gw
	}
	return v
}

// Status reports daemon and core state.
func (s *Service) Status() api.Status {
	s.mu.Lock()
	p := statusView(s.prof)
	selected := maps.Clone(s.st.Selected)
	core := s.core
	r, resolveErr := s.resolve(s.prof)
	st := api.Status{
		Version: version.Version,
		Mode:    s.effectiveMode(s.prof), Listen: s.prof.Listen, Home: s.home,
		Features:      api.Features{NetworkAudit: netaudit.Supported && !s.mobile(), Platform: s.platform, AutoBackup: s.autoBackupSupported(), Unlock: !s.mobile(), Tailscale: s.tailnetSupported()},
		NetworkPolicy: s.netOv.policy,
		Revision:      s.rev, LastError: s.lastErr, Warnings: s.warnings, StartIssue: s.currentStartIssue(),
	}
	if issue := portIssue(s.lastErr, s.prof); issue != nil {
		st.LastErrorCode, st.LastErrorArgs = api.ReasonPortBusy, map[string]string{"addr": issue.Listen}
	}
	if resolveErr == nil {
		st.Nodes = len(r.Nodes)
		st.Sources = lineSources(s.prof, r)
		if slices.ContainsFunc(st.Sources, func(x api.LineSource) bool { return x.ID == s.prof.LinesFrom }) {
			st.LinesFrom = s.prof.LinesFrom
		}
	}
	st.Nicknames = p.Nicknames
	st.Via = p.Via
	st.TUN = p.TUN
	st.Accent, st.AccentChosen = s.accentLocked()
	var helperSetup *api.HelperSetup
	if s.installHelper == nil && s.helperSetup.Command != "" {
		hs := s.helperSetup
		helperSetup = &hs
	}
	ownsProxy, endpoint := s.st.SystemProxy, s.st.SystemProxyServer
	if endpoint == "" { // state from before the endpoint was recorded
		if host, port, err := s.listenHostPort(); err == nil {
			endpoint = net.JoinHostPort(host, strconv.Itoa(port))
		}
	}
	s.mu.Unlock()

	st.SystemProxy = s.systemProxyStatus()
	if st.SystemProxy != nil {
		// Owned only while the OS still points at Linker's endpoint: after
		// another app took the proxy over, it is that app's.
		st.SystemProxy.Owned = ownsProxy && st.SystemProxy.Enabled && sameEndpoint(st.SystemProxy.Server, endpoint)
	}
	st.Core = core.Name()
	st.CoreVersion = core.Version()
	st.Running = core.Running()
	if st.Running {
		st.Groups, _ = s.groupsFromCore(core, p)
	} else if resolveErr == nil {
		st.Groups = s.groupsFromResolved(r, selected, p)
	}
	st.Helper, st.HelperUpdate = s.helperStatus()
	if st.Helper != "" && helperSetup != nil {
		st.HelperSetup = helperSetup
	}
	return st
}

// Start starts (or restarts) the core, optionally turning the system proxy on.
func (s *Service) Start(req api.StartRequest) (api.Change, error) {
	return s.start(req, false)
}

func (s *Service) start(req api.StartRequest, restartRecovery bool) (api.Change, error) {
	if !restartRecovery && s.restartInProgress() {
		return api.Change{}, lifecycleBusy()
	}
	s.proxyMu.Lock()
	defer s.proxyMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if !restartRecovery && s.restartInProgress() {
		return api.Change{}, lifecycleBusy()
	}
	if s.quitNet == quitNetPrepared && !req.DryRun {
		return api.Change{}, errorf(api.CodeUnavailable, "reopen Linker before starting the core", "Linker is quitting")
	}
	if s.core.Running() {
		s.captureSelection()
	}
	_, res, cfg, err := s.build(s.prof)
	if err != nil {
		return api.Change{}, err
	}
	if req.DryRun {
		// The config builds and the core accepts it: starting would go on
		// to listen and (with system_proxy) set the OS proxy.
		sm := sum(api.SumCoreStarted, "core started on %s", "listen", s.prof.Listen)
		if req.SystemProxy {
			sm = sum(api.SumCoreStartedProxy, "core started on %s; system proxy on", "listen", s.prof.Listen)
		}
		return sm.change(api.Change{DryRun: true, Revision: s.rev, Warnings: res.Warnings}), nil
	}
	s.st.ResumeSystemProxy = false
	s.quitNet = quitNetLive
	if err := s.pickCore(s.prof); err != nil {
		return api.Change{}, err
	}
	if err := s.startCore(cfg); err != nil {
		s.lastErr = err.Error()
		s.startIssue = nil
		hint := "check that remote rule sets can be downloaded"
		e := errorf(api.CodeUnavailable, hint, "%v", err)
		if issue := portIssue(err.Error(), s.prof); issue != nil {
			// Another program holds the port: it stays busy until it quits
			// or Linker moves.
			actFirst(e)
			s.startIssue = issue
			free := issue.FreeListen
			if free == "" {
				free = "<free address>"
			}
			switch issue.Setting {
			case "listen":
				e.Suggestion = "another program uses " + issue.Listen + "; quit it, or `linker settings set --listen " + free + "`, then start again"
			case "browser_listen":
				e.Suggestion = "another program uses " + issue.Listen + "; quit it, or set browser_listen to " + free + " (PUT /v1/settings or the Profile page), then start again"
			case "socks_listen", "http_listen":
				flag := strings.ReplaceAll(issue.Setting, "_", "-")
				e.Suggestion = "another program uses " + issue.Listen + "; quit it, move this port to " + free + " (`linker settings set --" + flag + " " + free + "`) or turn it off in Settings, then start again"
			default:
				e.Suggestion = "another program uses " + issue.Listen + "; quit it and start again"
			}
			e.StartIssue = issue
			reason(e, api.ReasonPortBusy, "addr", issue.Listen)
			e.Details = []string{"reason: " + issue.Reason, "busy: " + issue.Listen}
			if issue.Setting != "" {
				e.Details = append(e.Details, "setting: "+issue.Setting)
			}
			if issue.FreeListen != "" {
				e.Details = append(e.Details, "free: "+issue.FreeListen)
			}
		}
		return api.Change{}, e
	}
	s.lastErr = ""
	s.st.HelperCore = false // this daemon owns the running core now
	s.startIssue = nil
	s.warnings = res.Warnings
	s.reselect()
	s.st.Running = true
	s.speed.markDirty()
	s.event("start", "Linker started on %s (mode %s)", s.prof.Listen, s.prof.Mode)
	s.locateInBackground()
	ch := sum(api.SumCoreStarted, "core started on %s", "listen", s.prof.Listen).change(api.Change{Applied: true, Revision: s.rev, Warnings: res.Warnings})
	if req.SystemProxy {
		listen := s.prof.Listen
		s.mu.Unlock()
		proxyErr := s.enableSystemProxy()
		s.mu.Lock()
		if proxyErr != nil {
			if restartRecovery {
				return ch, errorf(api.CodeUnavailable, "retry restoring the system proxy", "restart cancellation restored the core but not the system proxy: %v", proxyErr)
			}
			ch.Warnings = append(ch.Warnings, "system proxy: "+proxyErr.Error())
		} else {
			sum(api.SumCoreStartedProxy, "core started on %s; system proxy on", "listen", listen).set(&ch)
		}
	}
	s.saveState()
	return ch, nil
}

// currentStartIssue is the last start's known problem while it still
// applies: once the busy setting was changed, the advice is stale.
func (s *Service) currentStartIssue() *api.StartIssue {
	i := s.startIssue
	if i == nil || s.core.Running() {
		return nil
	}
	for _, l := range listenSettings(s.prof) {
		if i.Setting == l[0] && l[1] != i.Listen {
			return nil
		}
	}
	return i
}

// StopPreview says what Stop would do, changing nothing.
func (s *Service) StopPreview() api.Change {
	s.mu.Lock()
	defer s.mu.Unlock()
	sm := sum(api.SumCoreStopped, "core stopped")
	if s.st.SystemProxy {
		sm = sum(api.SumCoreStoppedProxy, "core stopped; system proxy off")
	}
	ch := sm.change(api.Change{DryRun: true, Revision: s.rev})
	ch.Changed = s.core.Running() || s.st.SystemProxy || s.st.HelperCore || s.dnsReloadSuspended
	return ch
}

// Stop stops the core and restores the system proxy if Linker set it. A
// network it cannot restore keeps the core running (retry, or ForceStop).
func (s *Service) Stop() (api.Change, error) { return s.stop(false) }

// ForceStop stops the core even when the system proxy or DNS cannot be
// restored first, and reports what was left behind.
func (s *Service) ForceStop() (api.Change, error) { return s.stop(true) }

func (s *Service) stop(force bool) (api.Change, error) {
	// A forced stop (a quit anyway, the session ending) must not wait for
	// a restart's preparation: it is the way out of one.
	if !force && s.restartInProgress() {
		return api.Change{}, lifecycleBusy()
	}
	// A service check needs the core: stop it first, so its lines do not
	// come back as failed (and cached so) because the core went away.
	s.stopUnlockRun()
	s.proxyMu.Lock()
	defer s.proxyMu.Unlock()
	if !force && s.restartInProgress() {
		return api.Change{}, lifecycleBusy()
	}
	return s.stopLocked(force)
}

// stopLocked is serialized with starts, proxy edits and quit preparation.
// Callers hold proxyMu; this function takes the profile lock itself.
// Without force, a system proxy that cannot be restored keeps the core
// running (the proxy still points at it); with force the core stops anyway.
func (s *Service) stopLocked(force bool) (api.Change, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !force && s.quitNet == quitNetPrepared {
		// The network is already recovered for the quit; a stop now would
		// only lose the next launch's intent (st.Running).
		return api.Change{}, errorf(api.CodeUnavailable, "reopen Linker", "Linker is quitting")
	}
	ch := sum(api.SumCoreStopped, "core stopped").change(api.Change{Applied: true, Revision: s.rev})
	ch.Changed = s.core.Running() || s.st.SystemProxy
	// An explicit stop: a reload waiting for the Helper must not start
	// the core again later.
	s.clearReloadPendingLocked()
	var proxyErr error
	proxyOff := false
	if s.st.SystemProxy {
		s.mu.Unlock()
		proxyErr = s.disableSystemProxy()
		s.mu.Lock()
		if proxyErr != nil {
			s.lastErr = "system proxy recovery: " + proxyErr.Error()
			if !force {
				s.event("network", "system proxy recovery incomplete; the core keeps running")
				s.saveState()
				return ch, errorf(api.CodeUnavailable, "retry stopping Linker after restoring the system proxy, or stop it with --force", "%s; the core was kept running", s.lastErr)
			}
			s.event("network", "system proxy recovery incomplete; stopping the core anyway")
		} else {
			proxyOff = true
			sum(api.SumCoreStoppedProxy, "core stopped; system proxy off").set(&ch)
		}
	}
	if s.core.Running() {
		s.captureSelection()
	}
	var err error
	if fs, ok := s.core.(core.ForceStopper); ok && force {
		err = fs.ForceStop()
	} else {
		err = s.core.Stop()
	}
	if s.st.HelperCore {
		if sw, ok := s.core.(switcher); ok && !sw.Remoted() {
			err = errors.Join(err, s.stopHandedOffHelper())
		}
	}
	if err == nil {
		s.event("stop", "Linker stopped")
		s.st.HelperCore = false
		s.runNamedDNS, s.runULA, s.dnsReloadSuspended = false, false, false
		s.runDNSRevision = ""
		s.runDNSGeneration++
	}
	s.recordNetworkRecovery()
	s.st.Running = err != nil && s.core.Running()
	if err != nil && proxyOff && !force && s.core.Running() {
		// The proxy is off but the core keeps running: point the proxy
		// back at it, so the person's traffic does not stop with neither.
		s.mu.Unlock()
		reErr := s.enableSystemProxy()
		s.mu.Lock()
		if reErr != nil {
			err = errors.Join(err, fmt.Errorf("turn the system proxy back on: %w", reErr))
		}
	}
	s.saveState()
	if err != nil {
		s.lastErr = err.Error()
		s.event("network", "stop or DNS recovery incomplete; inspect the network audit")
		return ch, errorf(api.CodeInternal, "inspect `linker net audit`; retry stop to recover pending DNS", "stop: %v", err)
	}
	if proxyErr != nil {
		return ch, errorf(api.CodeUnavailable, "turn the system proxy off in the system settings", "%s; the core was stopped anyway", s.lastErr)
	}
	return ch, nil
}

// PrepareQuit restores the network before the application actually quits.
// Preserve next-launch intent while reporting errors to the quit caller.
func (s *Service) PrepareQuit() error {
	if _, err := s.enterLifecycle(lifeQuitting, lifeRunning, lifeQuitReady); err != nil {
		return err
	}
	err := s.prepareQuitNetwork()
	if err == nil {
		s.setLifecycle(lifeQuitReady)
	} else {
		s.setLifecycle(lifeRunning)
	}
	return err
}

func (s *Service) prepareQuitNetwork() error {
	s.stopUnlockRun()
	s.proxyMu.Lock()
	defer s.proxyMu.Unlock()
	s.mu.Lock()
	switch s.quitNet {
	case quitNetPrepared:
		s.mu.Unlock()
		return nil
	case quitNetRecovered:
		err := s.writeStateLocked()
		if err == nil {
			s.quitNet = quitNetPrepared
		}
		s.mu.Unlock()
		return err
	}
	running, proxy := s.st.Running, s.st.SystemProxy || s.st.ResumeSystemProxy
	s.mu.Unlock()
	// Only a core running in the Helper needs it for DNS recovery; a
	// stopped one leaves nothing to recover there.
	if sw, ok := s.core.(switcher); ok && sw.Remoted() && s.core.Running() && s.helperState() != "ready" {
		return errorf(api.CodeUnavailable, "update the Helper in Settings and retry quitting", "the Helper cannot confirm safe DNS recovery")
	}
	_, err := s.stopLocked(false)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.st.ResumeSystemProxy = running && proxy
	if err == nil {
		s.st.Running = running
		s.quitNet = quitNetRecovered
		if saveErr := s.writeStateLocked(); saveErr != nil {
			return errorf(api.CodeInternal, "fix the state folder and retry quitting", "save quit state: %v", saveErr)
		}
		s.quitNet = quitNetPrepared
		return nil
	}
	s.saveState()
	return err
}

// Shutdown stops background work and restores the network, preserving the
// next-launch intent. A normal app quit prepares recovery before this hook.
func (s *Service) Shutdown() error {
	// First the background work, so nothing writes into the home folder
	// after Shutdown returns.
	s.stopBackground()
	s.mu.Lock()
	running, proxy := s.st.Running, s.st.SystemProxy || s.st.ResumeSystemProxy
	handoff, prepared := s.st.HelperCore, s.quitNet == quitNetPrepared
	s.mu.Unlock()
	s.sampleUsage(time.Now()) // count the last bytes before the core stops
	s.usage.save()
	if s.mobile() {
		// The VPN outlives the phone app: the system VPN keeps running
		// when the app is closed, so only the app's own files are saved.
		s.mu.Lock()
		s.saveState()
		s.mu.Unlock()
		return nil
	}
	if handoff {
		// Quitting for an update: the core keeps running in the Linker
		// Helper, and the system proxy keeps pointing at it.
		s.mu.Lock()
		s.event("stop", "Linker quits for an update; the core keeps running in the Linker Helper")
		s.saveState()
		s.mu.Unlock()
		return nil
	}
	if prepared {
		return nil
	}
	// A logout or "Quit Anyway": nothing waits for a retry, so the core
	// stops even if the network cannot be restored (the error is logged).
	_, err := s.ForceStop()
	s.mu.Lock()
	// A forced stop can report what it left behind (the proxy) and still
	// have stopped the core: the next launch starts it again.
	if err == nil || !s.core.Running() {
		s.st.Running = running
	}
	s.st.ResumeSystemProxy = running && proxy
	s.saveState()
	s.mu.Unlock()
	return err
}

// Resume starts the core if it was running when the daemon last stopped.
func (s *Service) Resume() error {
	return s.resume(false)
}

func (s *Service) resume(restartRecovery bool) error {
	s.mu.Lock()
	want, proxy := s.st.Running, s.st.ResumeSystemProxy
	s.st.ResumeSystemProxy = false
	s.mu.Unlock()
	if !want {
		return nil
	}
	_, err := s.start(api.StartRequest{SystemProxy: proxy}, restartRecovery)
	s.mu.Lock()
	if err != nil && s.st.HelperCore && s.protectsDNS() && !s.dnsReloadSuspended {
		err = s.failDNSReload(err, true)
		s.lastErr = err.Error()
	}
	if s.st.HelperCore && (err == nil || !s.protectsDNS()) {
		s.st.HelperCore = false // keep failed named-DNS handoffs recoverable
		s.saveState()
	}
	s.mu.Unlock()
	return err
}

func (s *Service) stopHandedOffHelper() error {
	h, ok := s.core.(interface{ StopHelper() error })
	if !ok {
		return errors.New("the previous Helper could not be stopped by this core")
	}
	err := h.StopHelper()
	if err != nil && (errors.Is(err, dual.ErrNoHelper) || remote.HelperAbsent(err)) {
		// No Helper endpoint at all: nothing still serves the previous DNS
		// policy. Any other failure (refused, a timeout, a Helper that
		// answers with an error) may mean DNS is still held: keep it.
		s.event("stop", "the previous Linker Helper is not running; its handoff is cleared")
		return nil
	}
	return err
}

func (s *Service) listenHostPort() (string, int, error) {
	host, portStr, err := net.SplitHostPort(s.prof.Listen)
	if err != nil {
		return "", 0, err
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return "", 0, err
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return host, port, nil
}

func (s *Service) systemProxyStatus() *sysproxy.Status {
	s.spMu.Lock()
	defer s.spMu.Unlock()
	if s.spCache != nil && time.Since(s.spAt) < 5*time.Second {
		c := *s.spCache
		return &c
	}
	sp, err := s.sys.Get()
	if err != nil {
		return nil
	}
	s.spCache, s.spAt = &sp, time.Now()
	c := sp
	return &c
}

// forgetSystemProxy drops the cached OS proxy reading after a change.
func (s *Service) forgetSystemProxy() {
	s.spMu.Lock()
	s.spCache = nil
	s.spMu.Unlock()
}

// enableSystemProxy points the OS proxy at the current listener. Callers
// hold s.proxyMu and must not hold s.mu.
func (s *Service) enableSystemProxy() error {
	s.mu.Lock()
	host, port, err := s.listenHostPort()
	previous, wasOwned := s.st.SystemProxyServer, s.st.SystemProxy
	s.mu.Unlock()
	if err != nil {
		return err
	}
	target := net.JoinHostPort(host, strconv.Itoa(port))
	if wasOwned && previous != "" && previous != target {
		if owned, ok := s.sys.(interface{ DisableOwned(string, int) error }); ok {
			oldHost, oldPortText, parseErr := net.SplitHostPort(previous)
			if parseErr != nil {
				return parseErr
			}
			oldPort, parseErr := strconv.Atoi(oldPortText)
			if parseErr != nil {
				return parseErr
			}
			if err := owned.DisableOwned(oldHost, oldPort); err != nil {
				return fmt.Errorf("restore previous proxy before retargeting: %w", err)
			}
		}
	}
	s.mu.Lock()
	// Persist the new ownership atomically before any OS write. A failed
	// retarget retains the old journal; partial new writes retain the new one.
	s.st.SystemProxy, s.st.SystemProxyServer = true, target
	if err = s.writeStateLocked(); err != nil {
		s.st.SystemProxy, s.st.SystemProxyServer = wasOwned, previous
		s.mu.Unlock()
		return fmt.Errorf("save system proxy ownership: %w", err)
	}
	s.mu.Unlock()
	defer s.forgetSystemProxy()
	if err := s.sys.Enable(host, port); err != nil {
		// Without DisableOwned a later Disable clears whatever is set,
		// the person's own proxy too: claim nothing that was not set.
		if _, ok := s.sys.(interface{ DisableOwned(string, int) error }); !ok {
			s.mu.Lock()
			s.st.SystemProxy, s.st.SystemProxyServer = wasOwned, previous
			if saveErr := s.writeStateLocked(); saveErr != nil {
				log.Printf("linkerd: save runtime state: %v", saveErr)
			}
			s.mu.Unlock()
		}
		return err
	}
	s.mu.Lock()
	s.st.SystemProxy = true
	s.mu.Unlock()
	return nil
}

// disableSystemProxy turns the OS proxy off. Callers hold s.proxyMu and
// must not hold s.mu.
func (s *Service) disableSystemProxy() error {
	// Also after the write: a status poll during the slow OS calls would
	// otherwise cache the old reading.
	s.forgetSystemProxy()
	defer s.forgetSystemProxy()
	var err error
	if owned, ok := s.sys.(interface{ DisableOwned(string, int) error }); ok {
		s.mu.Lock()
		endpoint := s.st.SystemProxyServer
		if endpoint == "" {
			var host string
			var port int
			host, port, err = s.listenHostPort()
			if err == nil {
				endpoint = net.JoinHostPort(host, strconv.Itoa(port))
			}
		}
		s.mu.Unlock()
		var host, portText string
		var port int
		if err == nil {
			host, portText, err = net.SplitHostPort(endpoint)
		}
		if err == nil {
			port, err = strconv.Atoi(portText)
		}
		if err == nil {
			err = owned.DisableOwned(host, port)
		}
	} else {
		err = s.sys.Disable()
	}
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.st.SystemProxy = false
	s.st.SystemProxyServer = ""
	s.mu.Unlock()
	return nil
}

// SetSystemProxy turns the OS proxy on or off.
func (s *Service) SetSystemProxy(req api.SystemProxyRequest) (api.Change, error) {
	if s.restartInProgress() {
		return api.Change{}, lifecycleBusy()
	}
	s.proxyMu.Lock()
	defer s.proxyMu.Unlock()
	running := s.core.Running()
	s.mu.Lock()
	if s.restartInProgress() {
		s.mu.Unlock()
		return api.Change{}, lifecycleBusy()
	}
	if s.quitNet == quitNetPrepared && !req.DryRun {
		s.mu.Unlock()
		return api.Change{}, errorf(api.CodeUnavailable, "reopen Linker before changing the system proxy", "Linker is quitting")
	}
	ch := api.Change{DryRun: req.DryRun, Revision: s.rev, Changed: s.st.SystemProxy != req.Enabled}
	if req.Enabled {
		host, port, err := s.listenHostPort()
		if err != nil {
			s.mu.Unlock()
			return ch, errorf(api.CodeInvalid, "", "listen address: %v", err)
		}
		sum(api.SumSysProxyOn, "system proxy -> %s", "addr", fmt.Sprintf("%s:%d", host, port)).set(&ch)
		if !running {
			ch.Warnings = append(ch.Warnings, "the core is not running; traffic will fail until `linker core start`")
		}
		s.mu.Unlock()
		if req.DryRun {
			return ch, nil
		}
		if err := s.enableSystemProxy(); err != nil {
			return ch, sysErr(err)
		}
	} else {
		sum(api.SumSysProxyOff, "system proxy off").set(&ch)
		s.mu.Unlock()
		if req.DryRun {
			return ch, nil
		}
		if err := s.disableSystemProxy(); err != nil {
			return ch, sysErr(err)
		}
	}
	s.mu.Lock()
	ch.Applied = true
	s.st.ResumeSystemProxy = false
	s.quitNet = quitNetLive
	s.saveState()
	s.mu.Unlock()
	return ch, nil
}

func sysErr(err error) error {
	if errors.Is(err, sysproxy.ErrUnsupported) {
		return reason(errorf(api.CodeUnsupported, "set your apps or browser to use the local proxy address manually, or turn on enhanced mode", "%v", err), api.ReasonSysProxyNA)
	}
	return errorf(api.CodeInternal, "", "system proxy: %v", err)
}

// GetProfile returns the profile YAML and its revision.
// Unless secrets, node secrets and subscription URLs are placeholders
// (maskedProfile); the revision is the saved profile's either way.
func (s *Service) GetProfile(secrets bool) api.Profile {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.prof
	if !secrets {
		p = maskedProfile(p)
	}
	b, _ := p.Marshal()
	return api.Profile{YAML: string(b), Revision: s.rev, SecretsHidden: !secrets}
}

// PutProfile replaces the profile. A non-empty revision must match the
// current one (optimistic locking).
func (s *Service) PutProfile(req api.Profile) (api.Change, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if req.Revision != "" && req.Revision != s.rev {
		return api.Change{}, reason(actFirst(errorf(api.CodeConflict, "fetch the profile again and reapply your edit", "profile changed: revision is %s, you sent %s", s.rev, req.Revision)), api.ReasonProfileConflict)
	}
	p, err := profile.Parse([]byte(req.YAML))
	if err != nil {
		return api.Change{}, errorf(api.CodeInvalid, "", "%v", err)
	}
	kept, err := mergeSecrets(p, s.prof)
	if err != nil {
		return api.Change{}, err
	}
	if err := s.keepSecrets(p, kept); err != nil {
		return api.Change{}, err
	}
	return s.applyConfig(p, req.DryRun, sum(api.SumProfileReplaced, "profile replaced"), "before profile replacement")
}

// CheckProfile validates the current profile (or the given YAML).
func (s *Service) CheckProfile(yamlText string) (api.Change, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.prof
	if yamlText != "" {
		var err error
		if p, err = profile.Parse([]byte(yamlText)); err != nil {
			return api.Change{}, errorf(api.CodeInvalid, "", "%v", err)
		}
		kept, err := mergeSecrets(p, s.prof)
		if err != nil {
			return api.Change{}, err
		}
		if err := s.keepSecrets(p, kept); err != nil {
			return api.Change{}, err
		}
	}
	_, res, _, err := s.build(p)
	if err != nil {
		return api.Change{}, err
	}
	ch := sum(api.SumProfileValid, "profile is valid").change(api.Change{DryRun: true, Revision: revision(p), Warnings: res.Warnings})
	ch.Changed = ch.Revision != s.rev
	return ch, nil
}

// Compiled returns the core config the current profile compiles to.
func (s *Service) Compiled() (json.RawMessage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, _, cfg, err := s.build(s.prof)
	if err != nil {
		return nil, err
	}
	return maskTailnetKey(cfg), nil
}

// ImportClash replaces the profile's nodes, groups and rules with a
// converted Clash config, keeping subscriptions and the settings of this
// computer (profile.ImportLocal) unless req.Override names them.
func (s *Service) ImportClash(req api.ClashImport) (api.ClashImportResult, error) {
	if err := profile.CheckLocalKeys(req.Override); err != nil {
		return api.ClashImportResult{}, errorf(api.CodeBadRequest, "override takes "+strings.Join(profile.LocalKeys, ", "), "%v", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	imported, warns, err := profile.ClashForImport([]byte(req.YAML))
	if err != nil {
		return api.ClashImportResult{}, errorf(api.CodeInvalid, "pass a Clash or mihomo config with proxies and proxy-groups", "%v", err)
	}
	p, settings := profile.ImportLocal(s.prof, imported, req.Override)
	p.Subscriptions = s.prof.Clone().Subscriptions
	// The groups that used the kept subscriptions are gone: their lines
	// join the new main group, so they stay selectable.
	var joined []string
	if main := mainGroupOf(p); main != "" {
		for _, sub := range p.Subscriptions {
			used := slices.ContainsFunc(p.Groups, func(g profile.Group) bool { return slices.Contains(g.Use, sub.Name) })
			if !used {
				joined = append(joined, sub.Name)
			}
		}
		for i := range p.Groups {
			if p.Groups[i].Name == main {
				p.Groups[i].Use = append(p.Groups[i].Use, joined...)
			}
		}
	}
	off := s.fitOverrides(p)
	before := s.prof
	ch, err := s.applyConfig(p, req.DryRun, sum(api.SumProfileClash, "profile replaced from Clash config"), "before Clash import")
	if err != nil {
		return api.ClashImportResult{}, err
	}
	if ch.Applied {
		if sel := s.autoPick(before, "Clash config imported"); sel != nil {
			ch.Selected = sel
			ch.Summary += fmt.Sprintf("; %s now uses %s", sel.Group, sel.Member)
		}
	}
	res := api.ClashImportResult{Change: ch, Proxies: len(p.Proxies), Groups: len(p.Groups), Rules: len(p.Rules), Dropped: warns, SubscriptionsJoin: joined, MainGroup: mainGroupOf(p), Settings: settings,
		Replaces: api.ClashReplaced{Proxies: len(before.Proxies), Groups: len(before.Groups), Rules: len(before.Rules)}}
	for _, e := range p.Proxies {
		if n, err := e.Resolve(); err == nil {
			res.ProxyNames = append(res.ProxyNames, n.Name)
		}
	}
	for _, g := range p.Groups {
		res.GroupNames = append(res.GroupNames, g.Name)
	}
	res.Overrides = s.keptOverrides(p, off)
	return res, nil
}

// fitOverrides switches off, in p, the overrides that no longer fit its
// routing after an import, so the import is not refused for an override
// the person may not remember: a rule naming a group the configuration
// does not have, a group name it now uses. Each is tried on top of the
// ones before it, in order. It returns why each was switched off. When the
// imported routing fails without any override, nothing is switched off:
// that error is the configuration's. Callers hold s.mu.
func (s *Service) fitOverrides(p *profile.Profile) map[string]string {
	fits := func(q *profile.Profile) error {
		if errs := q.CheckOverrides(); len(errs) > 0 {
			return errors.Join(errs...)
		}
		applied, owner, _ := q.WithOverrideRoutes()
		if len(owner.Clashes) > 0 {
			return errors.New(owner.Clashes[0].Text)
		}
		_, err := s.resolve(applied)
		return err
	}
	var on []int
	for i, o := range p.Overrides {
		if o.On() {
			on = append(on, i)
		}
	}
	if len(on) == 0 || fits(p) == nil {
		return nil
	}
	f := false
	trial := p.Clone()
	for _, i := range on {
		trial.Overrides[i].Enabled = &f
	}
	if fits(trial) != nil {
		return nil
	}
	off := map[string]string{}
	t := true
	for _, i := range on {
		trial.Overrides[i].Enabled = &t
		if err := fits(trial); err != nil {
			trial.Overrides[i].Enabled = &f
			p.Overrides[i].Enabled = &f
			off[p.Overrides[i].Name] = strings.TrimSpace(err.Error())
		}
	}
	return off
}

// keptOverrides lists p's overrides, which an import keeps, each with the
// warnings resolving p gives it (operations that no longer match the
// imported routing) and, for those fitOverrides switched off, why.
// Callers hold s.mu.
func (s *Service) keptOverrides(p *profile.Profile, off map[string]string) []api.KeptOverride {
	if len(p.Overrides) == 0 {
		return nil
	}
	applied, owner, warns := p.WithOverrideRoutes()
	for _, c := range owner.Clashes {
		warns = append(warns, c)
	}
	// The import was applied (or previewed) with p, so p resolves; an
	// error here would have refused the import before.
	if r, err := s.resolve(applied); err == nil {
		warns = append(warns, r.OverrideWarnings...)
	}
	var out []api.KeptOverride
	for _, o := range p.Overrides {
		k := api.KeptOverride{Name: o.Name, Scope: o.Scope, Enabled: o.On()}
		if why, ok := off[o.Name]; ok {
			k.SwitchedOff = true
			k.Warnings = append(k.Warnings, "switched off: it no longer fits the imported routing: "+why)
		}
		for _, w := range warns {
			if w.Override != o.Name {
				continue
			}
			text := w.Text
			if w.Node != "" {
				text = fmt.Sprintf("node %q: %s", w.Node, w.Text)
			}
			if !slices.Contains(k.Warnings, text) {
				k.Warnings = append(k.Warnings, text)
			}
		}
		out = append(out, k)
	}
	return out
}

// SetMode switches rule / global / direct.
func (s *Service) SetMode(req api.ModeRequest) (api.Change, error) {
	if !slices.Contains([]string{profile.ModeRule, profile.ModeGlobal, profile.ModeDirect}, req.Mode) {
		return api.Change{}, errorf(api.CodeBadRequest, "mode is rule, global or direct", "mode %q: want rule, global or direct", req.Mode)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.prof.Clone()
	p.Mode = req.Mode
	sm := sum(api.SumModeSet, "mode -> %s", "mode", req.Mode)
	if req.DryRun {
		return s.apply(p, true, sm)
	}
	// Chosen by hand: it wins over the network policy until the network
	// changes.
	running := s.effectiveMode(s.prof)
	s.netOv.mode = ""
	if p.Mode == s.prof.Mode && running != p.Mode {
		// The profile already says this mode, but the core runs the
		// policy's: the YAML is unchanged, so reload explicitly (apply
		// reloads when given s.prof itself).
		return s.apply(s.prof, false, sm)
	}
	return s.apply(p, false, sm)
}

// Nodes lists every node with secrets masked unless secrets is true.
func (s *Service) Nodes(secrets bool) (api.NodeList, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.resolve(s.prof)
	if err != nil {
		return api.NodeList{}, errorf(api.CodeInvalid, "", "%v", err)
	}
	out := api.NodeList{Nodes: []api.NodeInfo{}}
	for _, n := range r.Nodes {
		// The resolver knows where each node came from, also a node an
		// override added or one renamed <subscription>/<name>.
		src := "profile"
		if from := r.Sources[n.Name]; from != profile.LinesFromProfile && from != "" {
			src = from
		}
		if !secrets {
			n = n.Redacted()
		}
		mark := r.NodeMarks[n.Name]
		out.Nodes = append(out.Nodes, api.NodeInfo{Node: n, Source: src, Via: r.Chains[n.Name], AddedBy: mark.Added, ChangedBy: mark.Changed})
	}
	return out, nil
}

// ImportNodes adds nodes from share links, base64 or Clash YAML to the
// profile and to the first select group.
func (s *Service) ImportNodes(req api.ImportRequest) (api.ImportResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	parsed, err := node.ParseSubscription([]byte(req.Text))
	if err != nil {
		return api.ImportResult{}, errorf(api.CodeBadRequest, "pass share links (vless://, vmess://, ss://, trojan://, hy2://, tuic://), base64 of them, or Clash YAML", "%v", err)
	}
	p := s.prof.Clone()
	taken := map[string]bool{profile.PolicyDirect: true, profile.PolicyReject: true}
	if r, err := s.resolve(p); err == nil {
		for _, n := range r.Nodes {
			taken[n.Name] = true
		}
	}
	for _, g := range p.Groups {
		taken[g.Name] = true
	}
	// A node the profile already has (the same server, port, protocol and
	// credentials, whatever its name) is skipped, so importing twice adds
	// nothing.
	have := map[string]string{}
	for _, e := range p.Proxies {
		if n, err := e.Resolve(); err == nil {
			have[nodeKey(n)] = n.Name
		}
	}
	res := api.ImportResult{Format: parsed.Format, Skipped: parsed.Skipped, Imported: []string{}}
	var fresh []node.Node
	for _, n := range parsed.Nodes {
		// A node restored without credentials is filled in by the same
		// node (name and destination) with them: its place in groups and
		// rules stays.
		if i := slices.IndexFunc(p.Proxies, func(e profile.ProxyEntry) bool {
			return e.URI == "" && e.Node.MissingCredentials && e.Node.Name == n.Name && node.SameDestination(e.Node, n)
		}); i >= 0 && n.Supplies(fillFields(p.Proxies[i].Node, n)) {
			n.MissingCredentials, n.MissingFields = false, nil
			p.Proxies[i] = profile.ProxyEntry{Node: n}
			res.Filled = append(res.Filled, n.Name)
			continue
		}
		k := nodeKey(n)
		if name, ok := have[k]; ok {
			res.Skipped = append(res.Skipped, node.SkippedItem{Item: n.Name, Reason: fmt.Sprintf("already in the profile as %q", name)})
			continue
		}
		have[k] = n.Name
		fresh = append(fresh, n)
	}
	nodes := node.Dedupe(fresh, taken)
	for _, n := range nodes {
		p.Proxies = append(p.Proxies, profile.ProxyEntry{Node: n})
		res.Imported = append(res.Imported, n.Name)
	}
	if len(nodes) == 0 && len(res.Filled) == 0 {
		if len(parsed.Nodes) > 0 {
			// Every node is there already: nothing to do, not an error.
			res.Change = unchanged(sum(api.SumNodesImported, "imported %d node(s)", "count", 0).change(api.Change{DryRun: req.DryRun, Applied: !req.DryRun, Revision: s.rev}))
			return res, nil
		}
		return res, errorf(api.CodeBadRequest, "", "nothing to import (%d skipped)", len(parsed.Skipped))
	}
	// Make the new nodes selectable right away.
	for i := range p.Groups {
		if p.Groups[i].Type == profile.GroupSelect {
			p.Groups[i].Proxies = append(p.Groups[i].Proxies, res.Imported...)
			break
		}
	}
	before := s.prof
	ch, err := s.apply(p, req.DryRun, sum(api.SumNodesImported, "imported %d node(s)", "count", len(nodes)+len(res.Filled)))
	if err == nil && ch.Applied {
		if sel := s.autoPick(before, "lines imported"); sel != nil {
			ch.Selected = sel
			ch.Summary += fmt.Sprintf("; %s now uses %s", sel.Group, sel.Member)
		}
	}
	res.Change = ch
	return res, err
}

// nodeKey identifies a node by everything but its name.
func nodeKey(n node.Node) string {
	n.Name = ""
	b, _ := json.Marshal(n)
	return string(b)
}

// RemoveNodes deletes profile nodes and their group memberships.
func (s *Service) RemoveNodes(req api.NamesRequest) (api.Change, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.prof.Clone()
	drop := map[string]bool{}
	for _, n := range req.Names {
		drop[n] = true
	}
	kept := p.Proxies[:0]
	removed := 0
	for _, e := range p.Proxies {
		n, err := e.Resolve()
		if err == nil && drop[n.Name] {
			removed++
			continue
		}
		kept = append(kept, e)
	}
	if removed == 0 {
		return api.Change{}, reason(errorf(api.CodeNotFound, "`linker node list` shows names; subscription nodes are removed with their subscription", "no profile node named %s", strings.Join(req.Names, ", ")), api.ReasonNodeNotFound, "name", strings.Join(req.Names, ", "))
	}
	p.Proxies = kept
	for i := range p.Groups {
		var ms []string
		for _, m := range p.Groups[i].Proxies {
			if !drop[m] {
				ms = append(ms, m)
			}
		}
		p.Groups[i].Proxies = ms
	}
	var rules []string
	for _, line := range p.Rules {
		if r, err := profile.ParseRule(line); err == nil && drop[r.Policy] {
			continue
		}
		rules = append(rules, line)
	}
	p.Rules = rules
	s.noSourceLeft(p)
	ch, err := s.apply(p, req.DryRun, sum(api.SumNodesRemoved, "removed %d node(s)", "count", removed))
	if err == nil && !req.DryRun {
		if sel := s.keepMainLine(); sel != nil {
			ch.Selected = sel
			ch.Summary += fmt.Sprintf("; %s now uses %s", sel.Group, sel.Member)
		}
	}
	return ch, err
}

func (s *Service) groupsLocked() ([]core.GroupState, error) {
	if s.core.Running() {
		return s.groupsFromCore(s.core, s.prof)
	}
	r, err := s.resolve(s.prof)
	if err != nil {
		return nil, err
	}
	return s.groupsFromResolved(r, s.st.Selected, s.prof), nil
}

// groupsFromCore returns live groups with the profile's metadata.
func (s *Service) groupsFromCore(core core.Core, p *profile.Profile) ([]core.GroupState, error) {
	live, err := core.Groups()
	if err != nil {
		return nil, err
	}
	// With an old Linker Helper the core runs fallback and smart
	// groups as url-test; say what the profile says.
	for i := range live {
		for _, g := range p.Groups {
			if g.Name == live[i].Name && (g.Type == profile.GroupFallback || g.Type == profile.GroupSmart) {
				live[i].Type = g.Type
			}
		}
	}
	s.describeGroups(p, live)
	return live, nil
}

// groupsFromResolved builds the offline group list from a resolved profile
// and the saved selections.
func (s *Service) groupsFromResolved(r *profile.Resolved, selected map[string]string, p *profile.Profile) []core.GroupState {
	var out []core.GroupState
	for _, g := range r.Groups {
		gs := core.GroupState{Name: g.Name, Type: g.Type, Members: g.Members}
		if g.Type == profile.GroupLoadBalance {
			gs.Strategy = g.Strategy
			if gs.Strategy == "" {
				gs.Strategy = profile.StrategyRoundRobin
			}
		}
		gs.Selected = selected[g.Name]
		if gs.Selected == "" || !contains(g.Members, gs.Selected) {
			gs.Selected = g.Members[0]
		}
		out = append(out, gs)
	}
	s.describeGroups(p, out)
	return out
}

// describeGroups adds what the profile says of each group: its country
// and whether its members are listed by hand.
func (s *Service) describeGroups(p *profile.Profile, gs []core.GroupState) {
	for i := range gs {
		for _, g := range p.Groups {
			if g.Name == gs[i].Name {
				gs[i].Country = g.Country
				// Picked: members listed by hand and nothing else set, so a
				// client can rewrite it as {name, type, proxies} losing nothing.
				gs[i].Picked = g.Country == "" && !g.IncludeAll && len(g.Use) == 0 && g.Filter == "" &&
					g.Pick == "" && g.Strategy == "" && g.URL == "" && g.Interval == "" && g.Tolerance == 0 && g.Timeout == 0
				if gs[i].Picked {
					gs[i].Proxies = slices.Clone(g.Proxies)
				}
				break
			}
		}
	}
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// Groups lists policy groups (live when the core runs).
func (s *Service) Groups() ([]core.GroupState, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, err := s.groupsLocked()
	if err != nil {
		return nil, errorf(api.CodeInvalid, "", "%v", err)
	}
	if g == nil {
		g = []core.GroupState{}
	}
	return g, nil
}

// Select switches a select group, live and persistently.
func (s *Service) Select(req api.SelectRequest) (api.Change, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.resolve(s.prof)
	if err != nil {
		return api.Change{}, errorf(api.CodeInvalid, "", "%v", err)
	}
	g, ok := r.Group(req.Group)
	if !ok {
		return api.Change{}, reason(errorf(api.CodeNotFound, "`linker group list` shows groups", "no group %q", req.Group), api.ReasonGroupNotFound, "name", req.Group)
	}
	if g.Type != profile.GroupSelect {
		return api.Change{}, errorf(api.CodeInvalid, "url-test groups pick automatically", "group %q is %s", req.Group, g.Type)
	}
	if !contains(g.Members, req.Member) {
		return api.Change{}, errorf(api.CodeNotFound, "members: "+strings.Join(g.Members, ", "), "group %q has no member %q", req.Group, req.Member)
	}
	// What the group uses now: a network policy's pick wins over the saved one.
	prev, overlaid := s.netOv.sel[req.Group]
	if !overlaid {
		prev = s.st.Selected[req.Group]
	}
	if req.DryRun {
		ch := sum(api.SumGroupSelected, "%s -> %s", "group", req.Group, "member", req.Member).change(api.Change{DryRun: true, Revision: s.rev})
		ch.Changed = prev != req.Member
		return ch, nil
	}
	var running bool
	if s.protectsDNS() || s.protectedHelperLocked() {
		running, err = s.coreRunningForDNSChange()
		if err != nil {
			return api.Change{}, err
		}
	} else {
		running = s.core.Running()
	}
	if running {
		if err := s.core.Select(req.Group, req.Member); err != nil {
			return api.Change{}, errorf(api.CodeInternal, "", "%v", err)
		}
		if s.protectsDNS() {
			s.runDNSGeneration++ // invalidate in-flight diagnostic answers
		}
		// Move what is open now, too, not only new connections.
		n := s.closeConns(func(c core.Connection) bool {
			return through(req.Group)(c) && !slices.Contains(c.Chain, req.Member)
		})
		s.event("select", "%s → %s (chosen by hand); moved %d open connections", req.Group, req.Member, n)
	}
	if _, ok := s.netOv.sel[req.Group]; ok {
		// Chosen by hand: it wins over the network policy until the
		// network changes.
		s.netOv.sel = maps.Clone(s.netOv.sel)
		delete(s.netOv.sel, req.Group)
	}
	if s.st.Selected == nil {
		s.st.Selected = map[string]string{}
	}
	s.st.Selected[req.Group] = req.Member
	s.saveState()
	ch := sum(api.SumGroupSelected, "%s -> %s", "group", req.Group, "member", req.Member).change(api.Change{Applied: true, Revision: s.rev})
	ch.Changed = prev != req.Member
	return ch, nil
}

// Test measures latency through nodes or groups; fastest first, failures last.
func (s *Service) Test(ctx context.Context, req api.TestRequest) (api.TestResult, error) {
	s.mu.Lock()
	r, err := s.resolve(s.prof)
	testURL := s.prof.TestURL
	s.mu.Unlock()
	if err != nil {
		return api.TestResult{}, errorf(api.CodeInvalid, "", "%v", err)
	}
	if !s.core.Running() {
		return api.TestResult{}, actFirst(errorf(api.CodeUnavailable, "run `linker core start` first", "core is not running"))
	}
	names := req.Names
	if req.Group != "" {
		g, ok := r.Group(req.Group)
		if !ok {
			return api.TestResult{}, errorf(api.CodeNotFound, "", "no group %q", req.Group)
		}
		names = append(names, g.Members...)
	}
	if len(names) == 0 {
		for _, n := range r.Nodes {
			names = append(names, n.Name)
		}
	}
	if req.URL != "" {
		testURL = req.URL
	}
	timeout := 5 * time.Second
	if req.TimeoutMS > 0 {
		timeout = time.Duration(req.TimeoutMS) * time.Millisecond
	}
	delays, err := s.core.Test(ctx, names, testURL, timeout)
	if err != nil {
		return api.TestResult{}, errorf(api.CodeUnavailable, "", "%v", err)
	}
	for i := range delays {
		if delays[i].Error != "" {
			delays[i].ErrorCode = delayReason(delays[i].Error)
		}
	}
	sort.SliceStable(delays, func(i, j int) bool {
		a, b := delays[i], delays[j]
		if (a.Error == "") != (b.Error == "") {
			return a.Error == ""
		}
		return a.MS < b.MS
	})
	known := map[string]bool{"DIRECT": true, "REJECT": true}
	for _, n := range r.Nodes {
		known[n.Name] = true
	}
	for _, g := range r.Groups {
		known[g.Name] = true
	}
	s.delays.record(delays, time.Now(), known)
	return api.TestResult{URL: testURL, Results: delays}, nil
}

// ProbeGroup times reaching a destination through every member of a
// smart group (linker group probe). It records nothing.
func (s *Service) ProbeGroup(ctx context.Context, req api.GroupProbeRequest) (api.GroupProbe, error) {
	s.mu.Lock()
	r, err := s.resolve(s.prof)
	s.mu.Unlock()
	if err != nil {
		return api.GroupProbe{}, errorf(api.CodeInvalid, "", "%v", err)
	}
	g, ok := r.Group(req.Group)
	if !ok {
		return api.GroupProbe{}, errorf(api.CodeNotFound, "linker group list", "no group %q", req.Group)
	}
	if g.Type != profile.GroupSmart {
		return api.GroupProbe{}, errorf(api.CodeBadRequest, "pick a smart (Auto) group: linker group list", "group %q is %s, not smart", req.Group, g.Type)
	}
	host, port, err := net.SplitHostPort(strings.TrimSpace(req.Dest))
	if n, perr := strconv.Atoi(port); err != nil || host == "" || perr != nil || n < 1 || n > 65535 {
		return api.GroupProbe{}, errorf(api.CodeBadRequest, "e.g. --dest example.com:443", "dest %q: want host:port", req.Dest)
	}
	if !s.core.Running() {
		return api.GroupProbe{}, actFirst(errorf(api.CodeUnavailable, "run `linker core start` first", "core is not running"))
	}
	p, ok := s.core.(core.GroupProber)
	if !ok {
		return api.GroupProbe{}, errorf(api.CodeUnsupported, "", "this core cannot probe groups")
	}
	out, err := p.ProbeGroup(ctx, req.Group, net.JoinHostPort(host, port), req.DryRun)
	if err != nil {
		return api.GroupProbe{}, errorf(api.CodeUnavailable, "", "%v", err)
	}
	return out, nil
}

// AddRule inserts a rule. Fields it does not know are named in a warning.
func (s *Service) AddRule(req api.RuleAdd) (api.Change, error) {
	ch, err := s.addRule(req)
	if err == nil && len(req.Ignored) > 0 {
		ch.Warnings = append(ch.Warnings, "ignored unknown field(s): "+strings.Join(req.Ignored, ", "))
	}
	return ch, err
}

func (s *Service) addRule(req api.RuleAdd) (api.Change, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rule, e := s.checkRule(s.prof, req.Rule, nil)
	if e != nil {
		return api.Change{}, e
	}
	if req.Wanted() {
		switch {
		case rule.Type == profile.RuleMatch:
			return api.Change{}, tempSubjectErr("the final MATCH rule")
		case isDeviceRule(rule):
			return api.Change{}, tempSubjectErr("a device rule")
		}
		m := matchOf(rule)
		l := layer{Subject: "rule:" + m, Matches: []string{m}, Via: rule.Policy}
		if rule.Type == profile.RuleDomain || rule.Type == profile.RuleDomainSuffix {
			l.Hosts = []string{rule.Value}
		}
		return s.addTemp(l, sum(api.SumRuleAddedTemp, "rule %q added before your rules", "rule", rule.Line), req.Temporary, req.DryRun)
	}
	p := s.prof.Clone()
	pos, replaced := upsertRule(p, rule, req.Position)
	if slices.Equal(p.Rules, s.prof.Rules) {
		return unchanged(sum(api.SumRuleUnchanged, "rule %d unchanged", "index", pos).change(api.Change{DryRun: req.DryRun, Revision: s.rev})), nil
	}
	sm := sum(api.SumRuleAdded, "rule %q added at %d", "rule", rule.Line, "pos", pos)
	if len(replaced) > 0 {
		sm = sum(api.SumRuleAddedReplacing, "rule %q added at %d, replacing %s", "rule", rule.Line, "pos", pos, "replaced", strings.Join(replaced, "; "))
	}
	return s.apply(p, req.DryRun, sm)
}

// MoveRule reorders rules; order decides which rule wins.
func (s *Service) MoveRule(req api.RuleMove) (api.Change, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.prof.Clone()
	if err := moveRuleInProfile(p, req); err != nil {
		return api.Change{}, err
	}
	line := p.Rules[req.To]
	if slices.Equal(p.Rules, s.prof.Rules) {
		return unchanged(sum(api.SumRuleUnchanged, "rule %d unchanged", "index", req.From).change(api.Change{DryRun: req.DryRun, Revision: s.rev})), nil
	}
	return s.apply(p, req.DryRun, sum(api.SumRuleMoved, "rule %q moved to %d", "rule", line, "to", req.To))
}

// RemoveRule deletes a rule by line or index.
func (s *Service) RemoveRule(req api.RuleRemove) (api.Change, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.prof.Clone()
	idx := -1
	if req.Index != nil {
		idx = *req.Index
	} else {
		for i, l := range p.Rules {
			if strings.EqualFold(strings.ReplaceAll(l, " ", ""), strings.ReplaceAll(req.Rule, " ", "")) {
				idx = i
				break
			}
		}
	}
	if idx < 0 || idx >= len(p.Rules) {
		return api.Change{}, errorf(api.CodeNotFound, "`linker rule list` shows rules and indexes", "rule not found")
	}
	line := p.Rules[idx]
	p.Rules = append(p.Rules[:idx], p.Rules[idx+1:]...)
	return s.apply(p, req.DryRun, sum(api.SumRuleRemoved, "rule %q removed", "rule", line))
}

// coreAddresses is what the core keeps of a name's addresses with IPv6 off:
// IPv4 only, or with ipv6_allow_ula also non-public IPv6. dropMixed leaves
// that out when the name has a public IPv4 address (the compiler's
// dropMixedULA). A fake IPv4 (the OS resolver asks Linker in enhanced mode)
// is no address of the name.
func coreAddresses(ips []string, allowULA, dropMixed bool) []string {
	var v4, v6 []string
	public4 := false
	for _, s := range ips {
		ip, err := netip.ParseAddr(s)
		if err != nil {
			continue
		}
		switch ip = ip.Unmap(); {
		case isFakeIP(ip.String(), true):
		case ip.Is4():
			v4 = append(v4, s)
			public4 = public4 || profile.IsPublicIPv4(ip)
		case !profile.IsPublicIPv6(ip):
			v6 = append(v6, s)
		}
	}
	if !allowULA || dropMixed && public4 {
		return v4
	}
	return append(v4, v6...)
}

// Explain reports which rule and node a request would use.
func (s *Service) Explain(ctx context.Context, req api.ExplainRequest) (*route.Explanation, error) {
	var lookupGeneration uint64
	var lookupRevision string
	lookup := req.Resolve && len(req.IPs) == 0 && net.ParseIP(req.Host) == nil
	var named bool
	if lookup {
		rctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		defer cancel()
		s.mu.Lock()
		named = s.protectsDNS()
		lookupGeneration, lookupRevision = s.runDNSGeneration, s.rev
		lookupCore := s.core
		s.mu.Unlock()
		if named {
			// The OS resolver can bypass the configured detour. For a profile
			// with named servers, only use DNS answers from the running core.
			for _, typ := range []string{"A", "AAAA"} {
				answer, err := s.DNSQuery(rctx, api.DNSQuery{Name: req.Host, Type: typ})
				if err != nil {
					return nil, err
				}
				if !answer.Live {
					if len(req.IPs) > 0 {
						continue // the other family already answered
					}
					stopped, err := coreStopped(rctx, lookupCore)
					if err != nil {
						// Unknown is not stopped: do not explain offline.
						return nil, errorf(api.CodeUnavailable, "check the Linker Helper, or omit --resolve to explain without IP addresses", "could not determine whether the core is running: %s", redactDNSURLs(err.Error(), s.prof))
					}
					if stopped {
						// The core is stopped: explain offline without
						// addresses, as without --resolve. The OS resolver
						// is never used here.
						break
					}
					// A running core whose DNS policy is out of date (or
					// cannot answer) must not yield a misleading route.
					return nil, errorf(api.CodeUnavailable, "inspect with `linker dns query`, or omit --resolve to explain without IP addresses", "cannot resolve %s with the running DNS policy: %s", req.Host, answer.LiveError)
				}
				if answer.Rcode != "NOERROR" {
					if len(req.IPs) > 0 {
						continue // the other family already answered
					}
					detail := answer.Rcode
					if detail == "" {
						detail = answer.LiveError
					}
					return nil, errorf(api.CodeUnavailable, "inspect with `linker dns query`, or omit --resolve to explain without IP addresses", "cannot resolve %s with the running DNS policy: %s", req.Host, detail)
				}
				if !answer.FakeIP {
					for _, rr := range answer.Answers {
						if rr.Type == typ {
							req.IPs = append(req.IPs, rr.Data)
						}
					}
				}
			}
		} else if addrs, err := net.DefaultResolver.LookupHost(rctx, req.Host); err == nil {
			req.IPs = addrs
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if lookup && (named || s.protectsDNS()) && (lookupGeneration != s.runDNSGeneration || lookupRevision != s.rev) {
		return nil, errorf(api.CodeConflict, "retry `linker route explain --resolve`", "the DNS policy changed while resolving the route")
	}
	r, err := s.resolve(s.withOverlay(s.prof))
	if err != nil {
		return nil, errorf(api.CodeInvalid, "", "%v", err)
	}
	groups, _ := s.groupsLocked()
	sel := func(g string) string {
		for _, gs := range groups {
			if gs.Name == g {
				return gs.Selected
			}
		}
		return ""
	}
	if lookup && !s.mobile() && r.IPv6Off() {
		// With Fake IP the app connects to the address it was given; the
		// core looks up only names from dns.hosts and named resolvers.
		_, host := profile.LookupHost(r.Hosts, strings.ToLower(strings.TrimSuffix(req.Host, ".")))
		req.IPs = coreAddresses(req.IPs, s.allowULA(s.prof), !r.UsesFakeIP() || named || host)
	}
	req.ASNPrefixes = s.asnPrefixes(s.prof)
	req.NetworkSnapshot = s.buildNetwork()
	req.TailnetSuffix = s.tn.suffix
	ex, err := route.Explain(r, req.Request, sel, req.Verbose)
	if err != nil {
		return nil, errorf(api.CodeBadRequest, "", "%v", err)
	}
	// Rule indexes are the person's rules; a temporary rule's, a module's
	// or an override's line says which layer it is instead.
	if ex.RuleIndex != nil {
		id, i := s.layers.layerOf(*ex.RuleIndex, s.ovr.owner)
		if id != "" {
			ex.RuleIndex, ex.Layer = nil, id
		} else {
			ex.RuleIndex = &i
		}
	}
	return ex, nil
}

// now is the service's clock.
func (s *Service) now() time.Time {
	if s.clock != nil {
		return s.clock()
	}
	return time.Now()
}

// Subscriptions lists subscriptions with cache info.
// Subscriptions lists subscriptions; their URLs are masked (they carry a
// token) unless secrets.
func (s *Service) Subscriptions(secrets bool) []api.SubscriptionInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []api.SubscriptionInfo{}
	for _, sub := range s.prof.Subscriptions {
		c := s.loadSub(sub.Name)
		if !secrets {
			sub.URL = MaskURL(sub.URL)
		}
		info := api.SubscriptionInfo{Subscription: sub, Nodes: len(c.Nodes), LastError: c.LastError, LastErrorCode: c.LastErrorCode, LastErrorArgs: c.LastErrorArgs, Failures: c.Failures}
		if !c.UpdatedAt.IsZero() {
			info.UpdatedAt = c.UpdatedAt.Format(time.RFC3339)
		}
		if !c.LastAttempt.IsZero() {
			info.LastAttempt = c.LastAttempt.Format(time.RFC3339)
		}
		info.Usage = usageInfo(c.Usage, time.Now())
		info.SuggestedInterval = c.Suggested
		out = append(out, info)
	}
	return out
}

// AddSubscription adds a subscription, optionally fetching it right away.
func (s *Service) AddSubscription(ctx context.Context, req api.SubscriptionAdd) (api.Change, error) {
	if req.Name == "" || req.URL == "" {
		return api.Change{}, errorf(api.CodeBadRequest, "", "name and url are required")
	}
	if u, err := url.Parse(req.URL); err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return api.Change{}, errorf(api.CodeBadRequest, "", "url must be http or https")
	}
	explicit := req.Interval != ""
	if explicit {
		iv, err := normInterval(req.Interval)
		if err != nil {
			return api.Change{}, err
		}
		req.Interval = iv
	}
	s.mu.Lock()
	for _, sub := range s.prof.Subscriptions {
		if sub.Name == req.Name {
			s.mu.Unlock()
			return api.Change{}, reason(errorf(api.CodeInvalid, "remove it first or pick another name", "subscription %q exists", req.Name), api.ReasonSubExists, "name", req.Name)
		}
	}
	s.mu.Unlock()
	var fetched *subCache
	if req.Update && !req.DryRun {
		c, err := s.fetch(ctx, req.Subscription)
		if err != nil {
			return api.Change{}, subReason(errorf(api.CodeUnavailable, "check the URL; the subscription was not added", "fetch: %v", err), err)
		}
		fetched = c
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if fetched != nil {
		if err := s.saveSub(req.Name, fetched); err != nil {
			return api.Change{}, errorf(api.CodeInternal, "", "%v", err)
		}
	}
	if !explicit {
		// Not given: the provider's suggestion, else a day.
		req.Interval = defaultSubInterval
		if fetched != nil && fetched.Suggested != "" {
			req.Interval = fetched.Suggested
		}
	}
	p := s.prof.Clone()
	p.Subscriptions = append(p.Subscriptions, req.Subscription)
	if req.Group != "" {
		found := false
		for i := range p.Groups {
			if p.Groups[i].Name == req.Group {
				p.Groups[i].Use = append(p.Groups[i].Use, req.Name)
				found = true
			}
		}
		if !found {
			p.Groups = append(p.Groups, profile.Group{Name: req.Group, Type: profile.GroupSelect, Use: []string{req.Name}})
		}
	}
	sm := sum(api.SumSubAdded, "subscription %s added", "name", req.Name)
	if fetched != nil {
		sm = sum(api.SumSubAddedNodes, "subscription %s added with %d node(s)", "name", req.Name, "count", len(fetched.Nodes))
	}
	before := s.prof
	ch, err := s.apply(p, req.DryRun, sm)
	if err == nil && ch.Applied {
		if sel := s.autoPick(before, "subscription added"); sel != nil {
			ch.Selected = sel
			ch.Summary += fmt.Sprintf("; %s now uses %s", sel.Group, sel.Member)
		}
	}
	return ch, err
}

// RemoveSubscription deletes subscriptions and their group references.
func (s *Service) RemoveSubscription(req api.NamesRequest) (api.Change, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	drop := map[string]bool{}
	for _, n := range req.Names {
		drop[n] = true
	}
	p := s.prof.Clone()
	var kept []profile.Subscription
	for _, sub := range p.Subscriptions {
		if !drop[sub.Name] {
			kept = append(kept, sub)
		}
	}
	if len(kept) == len(p.Subscriptions) {
		return api.Change{}, errorf(api.CodeNotFound, "", "no subscription named %s", strings.Join(req.Names, ", "))
	}
	p.Subscriptions = kept
	if drop[strings.TrimPrefix(p.LinesFrom, profile.LinesFromSubscription)] && strings.HasPrefix(p.LinesFrom, profile.LinesFromSubscription) {
		p.LinesFrom = "" // the current subscription is gone: every line again
	}
	p.LinesOff = slices.DeleteFunc(p.LinesOff, func(src string) bool {
		return strings.HasPrefix(src, profile.LinesFromSubscription) && drop[strings.TrimPrefix(src, profile.LinesFromSubscription)]
	})
	for i := range p.Groups {
		var use []string
		for _, u := range p.Groups[i].Use {
			if !drop[u] {
				use = append(use, u)
			}
		}
		p.Groups[i].Use = use
	}
	s.noSourceLeft(p) // after the groups stop using the subscriptions
	ch, err := s.apply(p, req.DryRun, sum(api.SumSubsRemoved, "removed subscription(s) %s", "names", strings.Join(req.Names, ", ")))
	if err == nil && !req.DryRun {
		for n := range drop {
			_ = os.Remove(s.subPath(n))
			delete(s.subs, n)
		}
		if sel := s.keepMainLine(); sel != nil {
			ch.Selected = sel
			ch.Summary += fmt.Sprintf("; %s now uses %s", sel.Group, sel.Member)
		}
	}
	return ch, err
}

// subscriptionUA asks providers for Clash YAML, which carries the most detail.
var subscriptionUA = "Linker/" + version.Version + " clash.meta"

func (s *Service) fetch(ctx context.Context, sub profile.Subscription) (*subCache, error) {
	body, hdr, err := s.downloadHeader(ctx, sub.URL, s.http)
	if err != nil && s.core.Running() {
		// Retry through Linker's own proxy, for providers blocked locally.
		if host, port, perr := s.listenHostPort(); perr == nil {
			pu := &url.URL{Scheme: "http", Host: net.JoinHostPort(host, strconv.Itoa(port))}
			via := &http.Client{Timeout: s.http.Timeout, Transport: &http.Transport{Proxy: http.ProxyURL(pu)}}
			body, hdr, err = s.downloadHeader(ctx, sub.URL, via)
		}
	}
	if err != nil {
		// Never pass on the URL: it carries the provider's token.
		var st httpStatusError
		if errors.As(err, &st) {
			return nil, &fetchError{subError(err, sub.URL), api.ReasonSubHTTP, map[string]string{"status": strconv.Itoa(st.code)}}
		}
		return nil, &fetchError{subError(err, sub.URL), api.ReasonSubNetwork, nil}
	}
	parsed, err := node.ParseSubscription(body)
	if err != nil {
		return nil, &fetchError{subError(err, sub.URL), api.ReasonSubFormat, nil}
	}
	now := time.Now().UTC()
	c := &subCache{Nodes: node.Dedupe(parsed.Nodes, nil), Format: parsed.Format, UpdatedAt: now, LastAttempt: now, Skipped: parsed.Skipped,
		Suggested: parseUpdateInterval(hdr.Get("Profile-Update-Interval"))}
	if u, ok := parseUserinfo(hdr.Get("Subscription-Userinfo")); ok {
		c.Usage = &u
	}
	return c, nil
}

func (s *Service) download(ctx context.Context, u string, client *http.Client) ([]byte, error) {
	b, _, err := s.downloadHeader(ctx, u, client)
	return b, err
}

// downloadHeader is download that also returns the response headers.
func (s *Service) downloadHeader(ctx context.Context, u string, client *http.Client) ([]byte, http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", subscriptionUA)
	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, httpStatusError{resp.StatusCode, resp.Status}
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	return b, resp.Header, err
}

// UpdateSubscriptions fetches the named subscriptions (all when empty) and
// reloads the core if anything changed.
func (s *Service) UpdateSubscriptions(ctx context.Context, names []string) ([]api.SubscriptionUpdateResult, error) {
	s.mu.Lock()
	var todo []profile.Subscription
	for _, sub := range s.prof.Subscriptions {
		if len(names) == 0 || contains(names, sub.Name) {
			todo = append(todo, sub)
		}
	}
	s.mu.Unlock()
	if len(todo) == 0 {
		return nil, errorf(api.CodeNotFound, "`linker sub list` shows subscriptions", "no matching subscription")
	}
	results := make([]api.SubscriptionUpdateResult, 0, len(todo))
	fetched := map[string]*subCache{}
	for _, sub := range todo {
		c, err := s.fetch(ctx, sub)
		res := api.SubscriptionUpdateResult{Name: sub.Name}
		if err != nil {
			res.Error = err.Error()
			res.ErrorCode, res.ErrorArgs = fetchReason(err)
		} else {
			res.Format, res.Nodes, res.Skipped = c.Format, len(c.Nodes), c.Skipped
			fetched[sub.Name] = c
		}
		results = append(results, res)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	protected := s.protectsDNS()
	if protected && len(fetched) > 0 {
		// Validate automatic updates with staged, in-memory caches before
		// replacing files. For example, a resolver can name a subscription
		// node that the new subscription no longer contains.
		err := s.withStagedSubsLocked(fetched, func() error {
			_, err := s.resolve(s.withOverlay(s.prof))
			return err
		})
		if err != nil {
			return results, errorf(api.CodeInvalid, "review the named DNS outbounds; the previous subscriptions were kept", "subscription update would invalidate the DNS configuration: %s", scrubURLs(err.Error()))
		}
		// Do not replace any dependency of the old core if we cannot
		// determine whether the Helper will need a reload.
		if _, err := s.coreRunningForDNSChange(); err != nil {
			return results, err
		}
	}
	for _, res := range results {
		if c, ok := fetched[res.Name]; ok {
			c.Alerted = s.loadSub(res.Name).Alerted
			if c.Usage != nil {
				if a := subAlert(*c.Usage, time.Now()); a != c.Alerted {
					if a != "" {
						s.eventCode("subscription", subAlertEvent(res.Name, a, *c.Usage))
					}
					c.Alerted = a
				}
			}
			if err := s.saveSub(res.Name, c); err != nil {
				if protected && !s.dnsReloadSuspended {
					return results, s.failDNSReload(err, true)
				}
				return results, errorf(api.CodeInternal, "", "%v", err)
			}
		} else {
			// Keep the cached nodes; remember the failure for backing off.
			old := s.loadSub(res.Name)
			old.LastError, old.LastErrorCode, old.LastErrorArgs = res.Error, res.ErrorCode, res.ErrorArgs
			old.LastAttempt = time.Now().UTC()
			old.Failures++
			_ = s.saveSub(res.Name, old)
			s.event("subscription", "%s: update failed (%s); still using its %d cached node(s)", res.Name, res.Error, len(old.Nodes))
		}
	}
	if len(fetched) > 0 {
		if _, err := s.apply(s.prof, false, sum(api.SumSubsUpdated, "subscriptions updated")); err != nil {
			if protected && !s.dnsReloadSuspended {
				err = s.failDNSReload(err, true)
				s.lastErr = err.Error()
			}
			return results, err
		}
	}
	return results, nil
}

// AutoUpdate refreshes subscriptions whose interval has elapsed. Call it
// periodically.
func (s *Service) AutoUpdate(ctx context.Context) {
	s.mu.Lock()
	var due []string
	now := time.Now()
	for _, sub := range s.prof.Subscriptions {
		iv, err := time.ParseDuration(sub.Interval)
		if err != nil || iv <= 0 {
			continue
		}
		c := s.loadSub(sub.Name)
		last := c.UpdatedAt
		if c.Failures > 0 && c.LastAttempt.After(last) {
			// Failing: retry 5 min after the last attempt, doubling, at
			// most the interval, instead of every minute.
			last = c.LastAttempt
		}
		if now.Sub(last) >= subRetryAfter(c.Failures, iv) {
			due = append(due, sub.Name)
		}
	}
	s.mu.Unlock()
	if len(due) > 0 {
		_, _ = s.UpdateSubscriptions(ctx, due)
	}
	if due := s.dueRuleSets(); len(due) > 0 {
		_, _ = s.updateRuleSets(ctx, due, false, false)
	}
}

// fillFields is what an imported node must have to fill the marked node
// m: the fields m is missing, or for a mark without that list, whatever
// credentials the imported node has (none: it fills nothing).
func fillFields(m, n node.Node) []string {
	if len(m.MissingFields) > 0 {
		return m.MissingFields
	}
	return n.CredentialFields()
}

// clearRestoredMarks drops node.MissingCredentials from nodes that have
// their credentials again (given by hand after a restore).
func clearRestoredMarks(p *profile.Profile) {
	for i := range p.Proxies {
		if n := &p.Proxies[i].Node; n.MissingCredentials && n.Supplies(n.MissingFields) {
			n.MissingCredentials, n.MissingFields = false, nil
		}
	}
}

// sameEndpoint compares two host:port proxy endpoints, treating equal IP
// addresses (127.0.0.1 and ::ffff:127.0.0.1) and host name case alike.
func sameEndpoint(a, b string) bool {
	ah, ap, aerr := net.SplitHostPort(a)
	bh, bp, berr := net.SplitHostPort(b)
	if aerr != nil || berr != nil || ap != bp {
		return false
	}
	if x, err := netip.ParseAddr(ah); err == nil {
		y, err := netip.ParseAddr(bh)
		return err == nil && x.Unmap() == y.Unmap()
	}
	return strings.EqualFold(strings.TrimSuffix(ah, "."), strings.TrimSuffix(bh, "."))
}
