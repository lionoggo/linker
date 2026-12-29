// Package daemon is linkerd: it owns the profile, drives the proxy core,
// manages subscriptions and the system proxy, and serves the local API.
package daemon

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"mime"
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
	"github.com/chenhg5/linker/internal/appblock"
	"github.com/chenhg5/linker/internal/appicon"
	"github.com/chenhg5/linker/internal/assistant"
	"github.com/chenhg5/linker/internal/compile"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/core/dual"
	"github.com/chenhg5/linker/internal/core/remote"
	"github.com/chenhg5/linker/internal/elevation"
	"github.com/chenhg5/linker/internal/helperrev"
	"github.com/chenhg5/linker/internal/lanforward"
	"github.com/chenhg5/linker/internal/migration"
	"github.com/chenhg5/linker/internal/netaudit"
	"github.com/chenhg5/linker/internal/netinfo"
	"github.com/chenhg5/linker/internal/node"
	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/region"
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
	// Region names the country whose sites a new profile sends directly
	// (region.System on computers). It is asked only when there is no
	// profile yet; nil: China. An existing profile never changes.
	Region func() string
	// Secrets keeps the WebDAV password and backup passphrase; nil: the
	// platform's (secretstore.Open), or the file store with
	// LINKER_SECRETS=file. Tests pass a file store.
	Secrets secretstore.Store
	// ClaudeCode is the claude command the assistant hands chats to;
	// empty: looked up on this computer. Tests pass a stand-in.
	ClaudeCode string
	// LinkerCLI is the linker command Claude Code starts as its MCP server
	// (linker mcp --propose); empty: found next to this program.
	LinkerCLI string
	// MigrationSources overrides the source locations for isolated tests.
	// It is independent of Home, which holds Linker's own configuration.
	MigrationSources *migration.Detector
	// NetworkAudit replaces host observations in isolated tests.
	NetworkAudit func(context.Context, []string) netaudit.Report
	Home         string
	Core         core.Core
	SystemProxy  SystemProxy // nil: the real OS settings
	// SystemProxies reads the proxy the system gives apps, for
	// subscriptions that update through it (tests); nil: the real one
	// with the real OS settings, else what SystemProxy reports.
	SystemProxies func() (sysproxy.Proxies, error)
	HTTPClient    *http.Client
	// AppExe is the desktop app's executable; set by the app to enable
	// launch at login.
	AppExe string
	// TraceURL overrides DefaultTraceURL (tests).
	TraceURL string
	// InstallHelper installs or upgrades the Linker Helper for enhanced
	// mode (the app sets it; it asks for the administrator password).
	InstallHelper func() error
	// HelperRegistration is the bundled Linker Helper's SMAppService state
	// (macOS app; status helper_registration), and OpenHelperApproval opens
	// System Settings where it is allowed. nil elsewhere.
	HelperRegistration func() string
	OpenHelperApproval func() error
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
	// UpdateSums overrides the release-manifest fallback (tests/staging).
	UpdateSums string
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
	// AppBlock is the firewall that blocks apps when Linker is off; nil:
	// the system's (Windows), none on other systems and phones. The
	// Windows app passes one that asks for administrator rights.
	AppBlock appblock.Firewall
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
	// HideDockIcon: on macOS, closing the window hides the Dock icon too.
	HideDockIcon bool `json:"hide_dock_icon,omitempty"`
	// NoUpdateReminders: the person turned off looking for and announcing
	// new releases (settings update_reminders). UpdateDismissed is the
	// release they chose not to be reminded of. Preferences of this
	// computer, so not in the profile.
	NoUpdateReminders bool `json:"no_update_reminders,omitempty"`
	// LANGateway: LAN devices may use this computer as their gateway
	// (desktop gateway, in enhanced mode). A setting of this computer.
	GatewayKeepAwake    bool   `json:"gateway_keep_awake,omitempty"`
	GatewayKeepLidAwake bool   `json:"gateway_keep_lid_awake,omitempty"`
	LANGateway          bool   `json:"lan_gateway,omitempty"`
	UpdateDismissed     string `json:"update_dismissed,omitempty"`
	// QuickLinksTrusted are the kinds of linker:// action the person chose
	// not to be asked about again (an app preference; see quickaction).
	QuickLinksTrusted []string `json:"quick_links_trusted,omitempty"`
	// GlobalHotkeys are desktop-only, local preferences, never profile data.
	GlobalHotkeys map[string]string `json:"global_hotkeys,omitempty"`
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
	// FoundUA is the User-Agent that got the subscription when Linker's
	// did not (subscriptionFallbackUAs): saved as the subscription's own.
	// Not stored in the cache.
	FoundUA   string      `yaml:"-"`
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
	// ViaNote: the subscription is set to update through the system
	// proxy, and its last update went automatically instead, for this
	// reason (viaNoteLinker, …).
	ViaNote string `yaml:"via_note,omitempty"`
}

// Service implements the daemon's operations. It is safe for concurrent use.
type Service struct {
	cpu  cpuMeter  // GET /v1/performance
	perf perfWatch // memory samples and alert, core starts
	// modeRun lets one SetMode apply at a time, outside mu; modeSeq
	// numbers the requests, so one replaced while waiting is skipped.
	modeRun sync.Mutex
	modeSeq atomic.Uint64
	// coreStarts counts the core's successful starts (reloads included),
	// so a download through Linker cut by a reload is told apart.
	coreStarts          atomic.Uint64
	builtDeviceFallback map[string][]string // last build; nil with native MAC capture
	runDeviceFallback   map[string][]string // only committed after a successful start
	builtDeviceNetwork  string
	runDeviceNetwork    string
	// runInput is the coreInput the running core started with, "" when not
	// known (runningcore.go). Guarded by mu.
	runInput         string
	deviceFallbackAt time.Time // successful start or fallback refresh, guarded by mu
	readNeighbors    func() (map[netip.Addr]string, error)
	// listLAN lists this computer's addresses on its networks (nil: the
	// real interfaces, lanInterfaceAddrs); tests set their own.
	listLAN func() ([]api.LANAddress, error)
	// lanBound are the LAN addresses the last build gave the password-
	// protected proxy inbounds (lan_auth), to reload when they change.
	lanBound []netip.Addr
	// listPrefixes lists the on-link prefixes of this computer's
	// networks (nil: the real interfaces, lanInterfacePrefixes); tests
	// set their own.
	listPrefixes func() []netip.Prefix
	// lanSources are the on-link prefixes the last build let use the
	// proxy ports allow_lan opens without a password, to reload when
	// they change.
	lanSources []netip.Prefix
	logs       *logRing // the latest log lines (logs.go)
	logState   logState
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
	helperReg     func() string
	helperApprove func() error
	// appShow shows the desktop app's window for a second launch (SetAppShow).
	appShow func(args []string)
	// dockHook tells the app the Dock icon setting changed (SetDockHook).
	dockHook      func(hide bool)
	helperSetup   api.HelperSetup
	installUpdate func(path string) error
	// gatewayOn mirrors prof.GatewayOn() for readers that do not hold mu
	// (usage sampling): LAN devices then arrive through the TUN inbound.
	gatewayOn atomic.Bool
	// lanGatewayOn: the running core serves the desktop gateway, so TUN
	// connections from LAN addresses are devices (like router mode).
	lanGatewayOn atomic.Bool
	noUpdates    string
	server       bool // runs as a server's service (Config.Server)
	// webLinks are the one-time sign-in codes for the LAN web UI (web.go).
	webLinks webLinks
	// webServing is where the web UI is served now (web.go).
	webServing           webServing
	updateAPI            string
	updateSums           string
	updateAttemptTimeout time.Duration // zero uses the production check budget
	update               updateState
	core                 core.Core
	sys                  SystemProxy
	sysProxies           func() (sysproxy.Proxies, error)
	// dnsHealth: the core's last DNSHealth, read at dnsAt (directDNS).
	dnsMu     sync.Mutex
	dnsHealth core.DNSHealth
	dnsAt     time.Time
	// connSpeed: each open connection's live speed (sampleUsage feeds it).
	connSpeed connSpeed
	// proxyReapplied: when checkSystemProxy turned the OS proxy back on.
	proxyReapplied []time.Time
	http           *http.Client

	// ctrl and secret address the core's private stats API.
	ctrl, secret string
	// ctrlTUN is the controller address of the core in the Linker Helper:
	// its own, because macOS keeps a port that root's closed connections
	// were using from being taken by another user for about 30 seconds.
	ctrlTUN string
	// fetchPort and fetchPortTUN are the core's port for Linker's own
	// retries (compile.Options.Fetch), with its password fetchPass:
	// fetchPortTUN for the core in the Linker Helper, as ctrlTUN.
	// fetchVia is the one the running config has, "" when it has none.
	fetchPort, fetchPortTUN, fetchPass string
	fetchVia                           atomic.Pointer[string]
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
	magpies      magpieWatch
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
	// lanGW is the desktop gateway as the last build planned it and the
	// last start left it.
	lanGW lanGatewayRun
	// App block (appblock.go): the firewall, and test seams.
	abFW          appblock.Firewall
	abSilent      func() bool
	abScan        func(folder string) ([]string, error)
	abExists      func(path string) bool
	abPermitIface string
	ab            appBlockRun
	gatewayPower  gatewayPowerRun
	// forwardSys turns IP forwarding on and off when the core runs in this
	// (privileged) process; tests replace it.
	forwardSys lanforward.Backend
	regions    regionCache
	unlock     unlockState
	icons      *appicon.Cache
	speed      speedState
	events     eventLog
	notes      noteStore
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

	// builtRuleLines and runRuleLines map a route rule's text to the
	// profile rule line it routes for (ruleLines), like the layers.
	sitechk        siteCheckState
	builtRuleLines map[string]string
	runRuleLines   atomic.Pointer[map[string]string]
	layerSkipped   map[string]bool
	// mods is each module's content (read once), modView how the last
	// build used it, modPreviews modules waiting to be added (modules.go).
	mods    map[string]*profile.Module
	modView map[string]modView
	// fixedFor is layerKey when the last withLayers was layerFixupIfStale's
	// fixup, else "".
	fixedFor    string
	modPreviews map[string]*modPreview
	// clock is time.Now, or a test's clock.
	clock func() time.Time
	// secrets keeps the WebDAV password and backup passphrase
	// (secretsStore opens it on first use).
	secrets     secretstore.Store
	secretsOnce sync.Once
	// assistant is the built-in AI assistant (assistant.go); assistantBase
	// overrides the Anthropic API address (tests).
	assistant     *assistant.Engine
	assistantOnce sync.Once
	assistantBase string
	// Claude Code for the assistant (assistant.go), looked up once a
	// minute; claudeOverride replaces the lookup (tests).
	claudeMu       sync.Mutex
	claudeAt       time.Time
	claudeFound    string
	claudeOverride func() string
	linkerCLI      string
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
	hrec            helperRecovery // reconnecting after the Linker Helper restarted
	cw              coreWatch      // the core watchdog (WatchCore)
	// wantSel is the member each select group should start on, from the
	// last build; reselect applies it after the core starts.
	wantSel map[string]string
	// builtFiles are the rule list files from the last successful build;
	// compiledFiles are those loaded by the running core.
	builtFiles    map[string]compile.LocalRuleSet
	compiledFiles map[string]compile.LocalRuleSet
	// runSetFiles are the rule set files (by path) as the running core
	// last loaded them; see staleSets and deliverRuleSets.
	runSetFiles map[string]runSetFile
	// geoTried are the geo data files (by path) that the running core
	// cannot take, so the background does not try them again.
	geoTried map[string]os.FileInfo
	// geoUsed are the geo rule sets the last build used (rulesets.go).
	geoMu   sync.Mutex
	geoUsed []compile.GeoSet
	// explainCache: rule-set copies read for route explain.
	explainCache setCache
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
	// builtFetch is the fetch port of the latest build, "" for none;
	// fetchVia is set to it when the core loads that build.
	builtFetch string
	// builtPending are the rule sets the latest build stands in for (no
	// copy yet); runPending those of the config the core runs.
	builtPending, runPending []string
	// ruleKick asks the background loop to fetch what is due now: pending
	// rule data, subscriptions never fetched (kickUpdates).
	ruleKick chan struct{}
	// ruleBusy is set while rule data downloads.
	ruleBusy atomic.Bool
	// updMu lets one rule set or rule list update run at a time.
	updMu sync.Mutex
	// storeMu guards writing a rule set copy and its metadata.
	storeMu  sync.Mutex
	traceURL atomic.Value // string

	// spCache holds the last OS proxy reading (nil: it failed), spAt when
	// it was taken; see systemProxyTTL.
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
	// tunNoIPv6: the system would not give the enhanced-mode interface
	// an IPv6 address (Windows with IPv6 switched off or unbound from
	// adapters, #372); builds leave it out until Linker restarts.
	tunNoIPv6 bool
}

// systemHasIPv6 is hasIPv6, replaced in tests so they do not depend on
// the machine's IPv6.
var systemHasIPv6 = hasIPv6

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

// AppStartState reads, before the app is created, what its start needs
// from home's state: launch silently and hide the Dock icon (macOS).
func AppStartState(home string) (silent, hideDock bool) {
	var st state
	if b, err := os.ReadFile(filepath.Join(home, "state.json")); err == nil {
		_ = json.Unmarshal(b, &st)
	}
	return !st.ShowAtLogin, dockOS && st.HideDockIcon
}

func (s *Service) statePath() string { return filepath.Join(s.home, "state.json") }
func (s *Service) cachePath() string { return filepath.Join(s.home, "cache.db") }
func (s *Service) subPath(name string) string {
	return filepath.Join(s.home, "subscriptions", safeName(name)+".yaml")
}

var unsafeChars = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

func safeName(name string) string {
	h := sha256.Sum256([]byte(name))
	return unsafeChars.ReplaceAllString(name, "_") + "-" + hex.EncodeToString(h[:4])
}

// DefaultHome is the per-user data directory (LINKER_HOME overrides it).
// BuiltinHome is the data folder this build uses when neither --home nor
// LINKER_HOME says another: set at build time for routers, whose service
// keeps its data in /etc/linker, so that `linker web password` over SSH
// reaches the service's folder (#235). Empty: the user's config folder.
var BuiltinHome string

func DefaultHome() (string, error) {
	if h := os.Getenv("LINKER_HOME"); h != "" {
		return h, nil
	}
	if BuiltinHome != "" {
		return BuiltinHome, nil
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
	s := &Service{collectNetwork: cfg.NetworkAudit, home: cfg.Home, appExe: cfg.AppExe, installHelper: cfg.InstallHelper, helperReg: cfg.HelperRegistration, helperApprove: cfg.OpenHelperApproval, helperSetup: cfg.HelperSetup, installUpdate: cfg.InstallUpdate,
		noUpdates: cfg.NoUpdates, server: cfg.Server, updateAPI: cfg.UpdateAPI, core: cfg.Core, sys: cfg.SystemProxy, http: cfg.HTTPClient, subs: map[string]*subCache{}, logs: newLogRing(),
		secrets: cfg.Secrets}
	if cfg.ClaudeCode != "" {
		path := cfg.ClaudeCode
		s.claudeOverride = func() string { return path }
	}
	s.linkerCLI = cfg.LinkerCLI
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
	s.updateSums = cfg.UpdateSums
	if s.updateSums == "" {
		s.updateSums = update.DefaultSums
	}
	s.ctrl, s.secret = privateAddr(), NewToken()
	s.ctrlTUN = privateAddr()
	for s.ctrlTUN == s.ctrl {
		s.ctrlTUN = privateAddr()
	}
	s.fetchPass = NewToken()
	for taken := map[string]bool{s.ctrl: true, s.ctrlTUN: true}; s.fetchPort == "" || taken[s.fetchPort]; {
		s.fetchPort = privateAddr()
	}
	for taken := map[string]bool{s.ctrl: true, s.ctrlTUN: true, s.fetchPort: true}; s.fetchPortTUN == "" || taken[s.fetchPortTUN]; {
		s.fetchPortTUN = privateAddr()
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
	s.sysProxies = cfg.SystemProxies
	if _, real := s.sys.(osProxy); real && s.sysProxies == nil {
		s.sysProxies = sysproxy.Effective
	}
	if s.http == nil {
		// A server that never answers (a blocked host) is given up on
		// after 20 seconds, so a download moves on to Linker's own proxy.
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.ResponseHeaderTimeout, tr.TLSHandshakeTimeout = 20*time.Second, 15*time.Second
		s.http = &http.Client{Timeout: 30 * time.Second, Transport: tr}
	}
	s.ruleKick = make(chan struct{}, 1)
	if err := os.MkdirAll(s.home, 0o700); err != nil {
		return nil, err
	}
	p, err := profile.Load(s.profilePath())
	switch {
	case errors.Is(err, os.ErrNotExist):
		id := region.China
		if cfg.Region != nil {
			id = cfg.Region()
		}
		p = profile.DefaultFor(id)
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
	s.compactStoredRuleSets(p)
	s.noteStoredRuleListSources(p)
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
	// IP forwarding this process turned on for the desktop gateway and did
	// not put back (a crash, a power cut) goes back now; the Helper does
	// its own.
	if err := lanforward.Restore(cfg.Home, s.forwarding()); err != nil {
		log.Printf("desktop gateway: pending IP forwarding recovery: %v", err)
	}
	s.abFW = cfg.AppBlock
	if s.abFW == nil && !s.mobile() && !s.server && appblock.Supported() {
		s.abFW = appblock.System(appblock.FlavorOfficial)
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
	// Windows: enhanced mode is saved but this launch is not elevated. Start
	// in normal mode rather than fail or prompt at login; the app offers
	// "Restart as administrator". The profile keeps its TUN intent.
	p = s.effectiveProfile(p)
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
	var deviceFallback map[string][]string
	deviceNetwork := s.deviceNetworkKey()
	if _, remote := s.core.(switcher); remote && !s.mobile() && s.wantRemote(p) && hasDeviceMACRules(r) {
		if !s.helperHas(core.FeatureDeviceMAC) {
			deviceFallback = s.deviceFallbackAddresses(deviceMACs(r), deviceNetwork)
		}
	}
	s.builtDeviceFallback = deviceFallback
	s.builtDeviceNetwork = deviceNetwork
	sel := s.startSelections(r)
	s.overlaySelections(r, sel)
	s.wantSel = sel
	files := s.ruleSetFiles(p)
	for key, f := range s.ruleFileOverride {
		files[key] = f
	}
	ctrl, fetch := s.ctrl, s.fetchPort
	remote := s.wantRemote(p)
	if remote {
		ctrl, fetch = s.ctrlTUN, s.fetchPortTUN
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
	s.lanGW.plan = s.lanGatewayPlanFor(p)
	s.lanBound = s.lanAuthAddrs(p)
	s.lanSources = s.lanSourcePrefixes(p)
	res, err := compile.SingBox(r, compile.Options{Platform: platform, Tailnet: tn, SelfUID: s.selfUID(), LANAddrs: s.lanBound, LANSources: s.lanSources, LANGateway: lanGatewayOptions(s.lanGW.plan), TUNName: s.appBlockTUNName(p), Network: s.buildNetwork(), Selected: sel, CacheFile: s.cachePath(), Controller: ctrl, Secret: s.secret, RuleSetFiles: files, TUNIPv4Only: !s.mobile() && (!systemHasIPv6() || s.tunNoIPv6), TUNDNS: tunDNSListen,
		// LINKER_CORE_LOG (e.g. debug) raises the core's log level for
		// troubleshooting; in enhanced mode the log is the helper's.
		LogLevel: os.Getenv("LINKER_CORE_LOG"), DeviceMACFallback: deviceFallback,
		// A Helper of another version may not know Linker's
		// load-balance and fallback outbounds; url-test stands in until
		// it is updated.
		NoLinkerGroups: noLinkerGroups,
		// A Helper that does not read speed limits would refuse them:
		// they wait, with a warning, until it is updated.
		NoLimits: !s.mobile() && hasLimits(p) && remote && !s.helperHas(core.FeatureLimits),
		// With IPv6 off, Linker's own downloads are not refused (V2EX #210).
		Self: selfPaths(s.apps.self),
		// Subscriptions the direct download could not reach are asked
		// for again through the line chosen on Home (V2EX #327).
		Fetch: &compile.FetchPort{Listen: fetch, Password: s.fetchPass},
		// A Helper that does not take an unbound line would refuse it.
		NoUnboundDial: !s.mobile() && remote && !s.helperHas(core.FeatureUnboundDial),
		// Nor one that does not know the system resolver's stand-in.
		NoSystemDNS: !s.mobile() && remote && !s.helperHas(core.FeatureSystemDNS),
		// Nor XHTTP lines, from a Helper without them.
		NoXHTTP: !s.mobile() && remote && !s.helperHas(core.FeatureXHTTP),
		// Nor AnyTLS lines that pin a certificate.
		NoCertificatePin: !s.mobile() && remote && !s.helperHas(core.FeatureCertificatePin)})
	if err != nil {
		return nil, nil, nil, errorf(api.CodeInvalid, "", "compile: %v", err)
	}
	res.Warnings = append(res.Warnings, tnWarnings...)
	s.builtGeo = res.GeoSets // recorded when this build is loaded (startCore)
	s.builtFetch = ""
	if res.Fetch {
		s.builtFetch = fetch
	}
	s.builtPending = res.Pending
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
	// Places naming a line a subscription dropped: they work meanwhile
	// (Resolved.Gone), but the person should know.
	res.Warnings = append(res.Warnings, goneWarnings(r.Gone)...)
	for _, k := range slices.Sorted(maps.Keys(p.Extra)) {
		if k == "global-ua" || k == "global_ua" {
			// Clash's; Linker keeps a User-Agent per subscription.
			res.Warnings = append(res.Warnings, fmt.Sprintf("unknown profile key %q: ignored; set user_agent on the subscription instead (linker sub set --name <name> --user-agent ...)", k))
			continue
		}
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
	s.builtRuleLines = ruleLines(names, res.RuleOrigin, r.Rules, r.Mode == profile.ModeRule)
	s.builtRules = ruleLayers(names, res.RuleOrigin, res.RuleLayer, func(i int) string {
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
	return s.applyKeeping(p, dry, sm, backupReason, false)
}

// applyKeeping is applyConfig. With keepCurrent, a running core that a
// reload would not change (coreIsCurrentLocked) is left running, with its
// open connections; everything else a reload brings about still happens.
func (s *Service) applyKeeping(p *profile.Profile, dry bool, sm summary, backupReason string, keepCurrent bool) (api.Change, error) {
	clearRestoredMarks(p)
	// The new profile may bring other network policies: build with the
	// overlay it gives, and keep that only if the change is applied.
	prevOv := s.netOv
	n, known := s.Network()
	s.netOv = overlayFor(p, n, known, prevOv)
	safe := !dry && safeOff(s.prof, p)
	r, res, cfg, err := s.build(p)
	if err == nil {
		err = s.newlyGone(r)
	}
	if err != nil {
		s.netOv = prevOv
		if safe {
			return s.applyUnbuilt(p, sm, err)
		}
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
		info, backupErr := s.saveBackupBeforeLocked(backupReason, nextChange(sm.code, sm.args))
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
		built := err == nil
		if built && keepCurrent && s.coreIsCurrentLocked(p, cfg) {
			s.kickPendingRuleData()
			s.locateInBackground() // nodes without a recent result
			return ch, nil
		}
		if built {
			err = s.pickCore(p)
		}
		if err != nil {
			if built && !named && ula.involved && isHelperStateUnknown(err) && s.protectedHelperLocked() {
				// It answered before saving and stopped since: the running
				// core stays as it is until it answers again.
				s.markReloadPendingLocked(sm.text, err, nil)
				ch.Warnings = append(ch.Warnings, warnReloadLater)
				return ch, nil
			}
			if named {
				// Even a change that turns something off: a core that
				// carries named DNS stops without letting its queries out.
				err = s.failDNSReload(err, len(p.DNS.Servers) > 0, prevProfile)
				err = s.savedDNSReloadError(ch, err, prevProfile)
				s.lastErr = err.Error()
				return ch, err
			}
			if safe {
				return s.stopUnbuilt(ch, err, true, prevProfile)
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
			if safe {
				return s.stopUnbuilt(ch, err, true, prevProfile)
			}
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

// safeOff reports whether p only turns things off that old has on:
// enhanced mode, IPv6, other devices' access to the proxy (allow_lan).
// Such a change goes back to a safe state, so a profile that does not
// build (edited by hand, a rule set gone, a core that rejects an option)
// must not block it: see applyUnbuilt.
func safeOff(old, p *profile.Profile) bool {
	c := p.Clone()
	off := false
	if old.TUN && !p.TUN {
		c.TUN, off = true, true
	}
	if !old.IPv6Off() && p.IPv6Off() {
		c.IPv6, off = old.IPv6, true
	}
	if old.AllowLAN && !p.AllowLAN {
		c.AllowLAN, off = true, true
	}
	return off && revision(c) == revision(old)
}

// applyUnbuilt saves a safeOff change whose profile does not build, and
// stops a running core (system proxy off, DNS put back, as core stop
// does): the core cannot be reloaded without the setting just turned
// off, and leaving it on would lock the person out. Starting again
// checks the profile as usual. Callers hold s.mu.
func (s *Service) applyUnbuilt(p *profile.Profile, sm summary, cause error) (api.Change, error) {
	if err := p.Save(s.profilePath()); err != nil {
		return api.Change{}, errorf(api.CodeInternal, "", "save profile: %v", err)
	}
	ch := sm.change(api.Change{Applied: true, Revision: revision(p), Changes: profileChanges(s.prof, p)})
	ch.Changed = ch.Revision != s.rev
	// The profile's warnings were the old profile's; this one did not
	// build, so what is known about it is that it does not.
	prev := s.prof
	s.prof, s.rev, s.warnings = p, ch.Revision, []string{unbuiltWarning(cause)}
	s.updateLogSecrets()
	s.gatewayOn.Store(p.GatewayOn())
	return s.stopUnbuilt(ch, cause, false, prev)
}

// stopUnbuilt finishes a saved safeOff change that the core cannot load:
// a running core is stopped rather than left with the old setting.
// ran: the core ran before this change (a failed reload may have ended it).
func (s *Service) stopUnbuilt(ch api.Change, cause error, ran bool, prev *profile.Profile) (api.Change, error) {
	ch.Warnings = append(ch.Warnings, unbuiltWarning(cause))
	if !ran && !s.core.Running() {
		// Nothing ran: like any change to a stopped core, no event.
		return ch, nil
	}
	s.event("stop", "%s, although the profile does not build (%v): the core was stopped", ch.Summary, cause)
	if s.protectsDNS() && !(prev.TUN && !s.prof.TUN) {
		// Named DNS: stopped without letting its queries out another way.
		// Only turning enhanced mode off gives the computer its DNS back.
		err := s.savedDNSReloadError(ch, s.failDNSReload(cause, true, prev), prev)
		s.lastErr = err.Error()
		return ch, err
	}
	s.lastErr = redactDNSURLs(cause.Error(), prev, s.prof)
	proxyOff, perr, err := s.stopCoreLocked()
	ch.Warnings = append(ch.Warnings, "the core was stopped")
	if proxyOff {
		ch.Warnings = append(ch.Warnings, "the system proxy was turned off")
	}
	if perr != nil {
		ch.Warnings = append(ch.Warnings, "system proxy: "+perr.Error())
	}
	if err != nil {
		ch.Warnings = append(ch.Warnings, "stop: "+err.Error())
	}
	return ch, nil
}

func unbuiltWarning(cause error) string {
	return fmt.Sprintf("saved, but the profile does not build (%v); fix it, then start Linker again (`linker profile check` shows every problem)", cause)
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
	p = s.effectiveProfile(p)
	if !p.TUN {
		s.releaseGatewayPowerLocked()
	}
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
			hint := "install the Linker Helper: the app asks for the administrator password once (or run `sudo linker helper install`)"
			if elevation.Supported() {
				hint = "turn on enhanced mode in the Linker app: Windows asks for administrator rights once; if Linker started at login, use Restart as administrator"
			}
			return actFirst(errorf(api.CodeUnavailable, hint, "enhanced mode needs administrator rights, which this Linker does not have"))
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

// tunNeedsAdmin: the Windows app runs the core in this process, so only an
// elevated process can create the interface. macOS and Linux use a Helper
// instead, which reports "missing" rather than downgrading silently.
func tunNeedsAdminFor(p *profile.Profile, supported, elevated bool) bool {
	return p != nil && p.TUN && supported && !elevated
}

func (s *Service) tunNeedsAdmin(p *profile.Profile) bool {
	return tunNeedsAdminFor(p, elevation.Supported(), elevation.IsElevated())
}

// effectiveProfile is p with TUN off when this launch cannot create the
// interface. The caller still saves the original profile, so the person's
// choice survives; the app shows "Restart as administrator".
func (s *Service) effectiveProfile(p *profile.Profile) *profile.Profile {
	if !s.tunNeedsAdmin(p) {
		return p
	}
	c := p.Clone()
	c.TUN = false
	return c
}

// hasLimits says whether a listener of p has a speed limit.
func hasLimits(p *profile.Profile) bool {
	return slices.ContainsFunc(p.Listeners, func(l profile.Listener) bool { return l.Limit.Any() })
}

// helperHas says whether the Linker Helper can do feature
// (core.HelperFeatures). It asks the Helper, not its revision: a Helper
// changed in other ways keeps a feature it has.
func (s *Service) helperHas(feature string) bool {
	v, ok := s.core.(interface{ HelperFeatures() []string })
	return ok && slices.Contains(v.HelperFeatures(), feature)
}

// helperState is "ready" (it answers and can run this Linker's core),
// "outdated" (it answers, but its core or RPC protocol cannot be used:
// installing again upgrades it), "missing" (enhanced mode
// possible, helper not answering) or "" (not available in this build).
// It reads only the immutable core and helper state, so callers need not
// hold s.mu.
func (s *Service) helperState() string {
	state, _ := s.helperStatus()
	return state
}

// helperStatus is helperState plus whether an update of the Helper is due:
// its revision (internal/helperrev) is not this Linker's, or it cannot be
// used at all. A Helper of another revision that speaks the same protocol
// and runs the same core stays "ready": it keeps working until the person
// updates it, and what a newer one adds is asked for by feature
// (helperHas). A Linker release that leaves the Helper's code alone does
// not make it outdated.
func (s *Service) helperStatus() (state string, update bool) {
	sw, ok := s.core.(switcher)
	if !ok {
		return "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 400*time.Millisecond)
	defer cancel()
	if h, ok := s.core.(interface {
		HelperStatus(context.Context) (core.HelperStatus, error)
	}); ok {
		st, err := h.HelperStatus(ctx)
		switch {
		case err != nil:
			return "missing", false
		case !st.Compatible:
			return "outdated", true
		}
		return "ready", st.Outdated
	}
	if !sw.HelperReady(ctx) {
		return "missing", false
	}
	if v, ok := s.core.(interface{ HelperRevision() string }); ok {
		// Nothing says whether another revision (helperrev) can run this
		// core: do not count on it.
		if v.HelperRevision() != helperrev.Revision {
			return "outdated", true
		}
	}
	return "ready", false
}

// SetAppShow sets what POST /v1/app/show does: the desktop app shows its
// window and handles the arguments of a second launch.
func (s *Service) SetAppShow(fn func(args []string)) {
	s.mu.Lock()
	s.appShow = fn
	s.mu.Unlock()
}

// SetDockHook sets what the app does when the "hide the Dock icon when
// the window is closed" setting changes. It runs on its own goroutine,
// with no lock held.
func (s *Service) SetDockHook(fn func(hide bool)) {
	s.mu.Lock()
	s.dockHook = fn
	s.mu.Unlock()
}

// ShowApp runs the app's show hook; false without an app (the CLI daemon).
func (s *Service) ShowApp(args []string) bool {
	s.mu.Lock()
	fn := s.appShow
	s.mu.Unlock()
	if fn == nil {
		return false
	}
	fn(args)
	return true
}

// helperStale: the core runs in a Linker Helper that an update is due for
// (helperStatus), so this version's changes to it are not active.
func helperStale(tun, running, update bool) bool {
	return tun && running && update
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

// statusView copies only the parts of the profile that LAN reads after
// releasing s.mu (groups, names, gateway, listener). A full Clone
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
	// Ask the core and Linker Helper first, without s.mu: in enhanced mode
	// each question is a call to the helper (up to 30 s when it stalls),
	// and the tray and the window ask for the status every second or two.
	// Asking under s.mu held up every other request meanwhile.
	running := s.core.Running()
	coreName, coreVersion := s.core.Name(), s.core.Version()
	helper, helperUpdate := s.helperStatus()
	live, liveErr := s.liveGroups(running)
	sp := s.systemProxyStatus()
	directDNS := s.directDNS(running)
	s.mu.Lock()
	r, resolveErr := s.resolve(s.prof)
	st := api.Status{
		Version: version.Version, Core: coreName, CoreVersion: coreVersion,
		Running: running, Mode: s.effectiveMode(s.prof), Listen: s.prof.Listen, Home: s.home,
		Features:      api.Features{NetworkAudit: netaudit.Supported && !s.mobile(), Platform: s.platform, AutoBackup: s.autoBackupSupported(), Unlock: !s.mobile(), Tailscale: s.tailnetSupported()},
		NetworkPolicy: s.netOv.policy,
		Revision:      s.rev, LastError: s.lastErr, Warnings: s.warnings, StartIssue: s.currentStartIssue(running),
	}
	st.RuleData = s.ruleDataState(running)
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
	st.SystemProxy = sp
	st.Groups, _ = s.groupsFrom(running, live, liveErr)
	st.Nicknames = maps.Clone(s.prof.Nicknames)
	st.RouteGroups = routeGroups(s.prof)
	st.Via = maps.Clone(s.prof.Via)
	st.TUN = s.prof.TUN
	if s.appBlockOn() {
		st.AppsBlocked = len(s.prof.AppBlock)
	}
	st.Capture = s.captureLocked(running, sp)
	st.DirectDNS = directDNS
	st.TUNNeedsAdmin = s.tunNeedsAdmin(s.prof)
	if elevation.Supported() {
		st.AdminSupported = true
		st.Admin = elevation.IsElevated()
	}
	st.Helper, st.HelperUpdate = helper, helperUpdate
	st.HelperStale = helperStale(st.TUN, st.Running, helperUpdate)
	st.HelperRecovery = s.hrec.status(running)
	st.Accent, st.AccentChosen = s.accentLocked()
	if s.helperReg != nil && st.Helper != "" {
		st.HelperRegistration = s.helperReg()
	}
	if st.Helper != "" && s.installHelper == nil && s.helperSetup.Command != "" {
		hs := s.helperSetup
		st.HelperSetup = &hs
	}
	if sp != nil {
		// Owned only while the OS still points at Linker's endpoint: after
		// another app took the proxy over, it is that app's.
		endpoint := s.st.SystemProxyServer
		if endpoint == "" { // state from before the endpoint was recorded
			if host, port, err := s.listenHostPort(); err == nil {
				endpoint = net.JoinHostPort(host, strconv.Itoa(port))
			}
		}
		sp.Owned = s.st.SystemProxy && sp.Enabled && sameEndpoint(sp.Server, endpoint)
	}
	s.mu.Unlock()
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
	return s.startLocked(req, restartRecovery)
}

// startLocked is Start. Callers hold s.mu, and proxyMu too for a request
// with SystemProxy: s.mu is released while the OS proxy changes.
func (s *Service) startLocked(req api.StartRequest, restartRecovery bool) (api.Change, error) {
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
			s.namePortHolder(issue)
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
	s.hrec = helperRecovery{seenUp: true} // started: a later loss is news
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
			ch.SystemProxyReason = proxyReason(proxyErr)
		} else {
			sum(api.SumCoreStartedProxy, "core started on %s; system proxy on", "listen", listen).set(&ch)
		}
	}
	s.saveState()
	return ch, nil
}

// currentStartIssue is the last start's known problem while it still
// applies: once the busy setting was changed, the advice is stale.
func (s *Service) currentStartIssue(running bool) *api.StartIssue {
	i := s.startIssue
	if i == nil || running {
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
	err := s.haltCoreLocked(force)
	if err == nil {
		s.event("stop", "Linker stopped")
	}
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

// stopCoreLocked stops a core that must not go on, whatever the system
// proxy does: it turns the proxy off (proxyOff when it was on and now is
// not; perr when the OS refused), stops the core and puts the network back,
// and remembers that the core should not run. Callers hold s.mu, and proxyMu
// where a system proxy change may run at the same time.
func (s *Service) stopCoreLocked() (proxyOff bool, perr, err error) {
	s.clearReloadPendingLocked()
	if s.st.SystemProxy {
		if perr = s.disableSystemProxyLocked(); perr == nil {
			proxyOff = true
		}
	}
	err = s.haltCoreLocked(false)
	s.saveState()
	return proxyOff, perr, err
}

// haltCoreLocked stops the core (and one a previous daemon handed to the
// Linker Helper), puts the network back and forgets what described the
// running core. Callers hold s.mu and save the state.
func (s *Service) haltCoreLocked(force bool) error {
	if !force && s.core.Running() {
		s.captureSelection()
	}
	s.releaseGatewayPowerLocked()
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
	s.st.Running = err != nil && s.core.Running()
	if err == nil {
		s.st.HelperCore = false
		s.runNamedDNS, s.runULA, s.dnsReloadSuspended = false, false, false
		s.runDNSRevision = ""
		s.runDNSGeneration++
	}
	if s.st.Running {
		s.syncGatewayPowerLocked() // it keeps running: so do its devices
	} else {
		s.coreDownLocked()
	}
	s.recordNetworkRecovery()
	return err
}

// coreDownLocked forgets what only a running core provides, after it was
// stopped on purpose: Linker's own fetch port, the desktop gateway's
// forwarding, the way out for blocked apps, and that the Helper ran it, so
// WatchHelper does not take the stop for a loss. Callers hold s.mu.
func (s *Service) coreDownLocked() {
	s.fetchVia.Store(nil)
	s.stopLocalForwarding()
	s.refreshAppBlockPermitLocked() // the core is down: no TUN to let apps through
	s.hrec = helperRecovery{}
}

// Shutdown stops background work and restores the network, preserving the
// next-launch intent. A normal app quit prepares recovery before this hook.
func (s *Service) Shutdown() error {
	// First the background work, so nothing writes into the home folder
	// after Shutdown returns.
	s.stopBackground()
	s.mu.Lock()
	s.releaseGatewayPowerLocked()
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
	// SystemProxy too: a Linker the system ended without a clean quit
	// (Windows at sign-out or shutdown, a crash) never set
	// ResumeSystemProxy, and came back on with nothing sending it traffic.
	want, proxy := s.st.Running, s.st.ResumeSystemProxy || s.st.SystemProxy
	s.st.ResumeSystemProxy = false
	s.mu.Unlock()
	var err error
	if want {
		_, err = s.start(api.StartRequest{SystemProxy: proxy}, restartRecovery)
	}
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
	s.repairDeadProxy()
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

// repairDeadProxy: a Linker that was killed (or crashed) while the system
// proxy was on leaves the OS pointing at its port. When the core is not
// running now (it was off, or could not start), nothing serves there and
// every app is offline: turn the system proxy off, and say so. Not while
// named DNS holds traffic back on purpose (failDNSReload), nor while Linker
// quits or restarts.
func (s *Service) repairDeadProxy() {
	if s.mobile() {
		return
	}
	s.proxyMu.Lock()
	defer s.proxyMu.Unlock()
	if s.core.Running() {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.dnsReloadSuspended || s.quitNet != quitNetLive {
		return
	}
	host, port, err := s.listenHostPort()
	if err != nil {
		return
	}
	sp, err := s.sys.Get()
	if err != nil || !sp.Enabled || !sameProxyServer(sp.Server, host, port) {
		return
	}
	if err := s.disableSystemProxyLocked(); err != nil {
		log.Printf("linkerd: the system proxy points at %s, which is not serving, and could not be turned off: %v", sp.Server, err)
		return
	}
	s.saveState()
	s.event("start", "the system proxy still pointed at Linker's port %s, which is not serving: turned it off so this computer stays online", sp.Server)
}

// sameProxyServer: the OS proxy server is Linker's listen address.
func sameProxyServer(server, host string, port int) bool {
	h, p, err := net.SplitHostPort(server)
	if err != nil || p != strconv.Itoa(port) {
		return false
	}
	loop := func(x string) bool { return x == "127.0.0.1" || x == "localhost" || x == "::1" }
	return h == host || (loop(h) && loop(host))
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
	if s.spAt.IsZero() || time.Since(s.spAt) >= systemProxyTTL {
		s.spCache, s.spAt = nil, time.Now()
		if sp, err := s.sys.Get(); err == nil {
			s.spCache = &sp
		}
	}
	if s.spCache == nil {
		return nil
	}
	c := *s.spCache
	return &c
}

// systemProxyTTL is how long a reading of the OS proxy settings is used, a
// failed one too. On macOS a reading starts a networksetup process for each
// network service, and the tray asks for the status every second. Linker's
// own changes drop the reading (forgetSystemProxy) and, while it owns the
// proxy, checkSystemProxy refreshes it, so only another program's change
// shows this much later.
const systemProxyTTL = 30 * time.Second

// rememberSystemProxy keeps a reading taken elsewhere for Status.
func (s *Service) rememberSystemProxy(sp sysproxy.Status) {
	s.spMu.Lock()
	s.spCache, s.spAt = &sp, time.Now()
	s.spMu.Unlock()
}

// forgetSystemProxy drops the cached OS proxy reading after a change.
func (s *Service) forgetSystemProxy() {
	s.spMu.Lock()
	s.spCache, s.spAt = nil, time.Time{}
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
	if err := proxyAdmin(s.sys.Enable(host, port)); err != nil {
		// Without DisableOwned a later Disable clears whatever is set,
		// the person's own proxy too: claim nothing that was not set. Nor
		// was anything set where the system wants an administrator.
		if _, ok := s.sys.(interface{ DisableOwned(string, int) error }); !ok || proxyReason(err) != "" {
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
	s.mu.Lock()
	off := s.systemProxyOff()
	s.mu.Unlock()
	if err := off(); err != nil {
		return err
	}
	s.mu.Lock()
	s.st.SystemProxy, s.st.SystemProxyServer = false, ""
	s.mu.Unlock()
	return nil
}

// disableSystemProxyLocked is disableSystemProxy for callers that hold
// s.mu and must not let go of it.
func (s *Service) disableSystemProxyLocked() error {
	if err := s.systemProxyOff()(); err != nil {
		return err
	}
	s.st.SystemProxy, s.st.SystemProxyServer = false, ""
	return nil
}

// systemProxyOff returns the call that turns the OS proxy off, only where
// it still points at the endpoint Linker set when the system can tell.
// Callers hold s.mu; the call itself needs no lock.
func (s *Service) systemProxyOff() func() error {
	off := s.sys.Disable
	if owned, ok := s.sys.(interface{ DisableOwned(string, int) error }); ok {
		endpoint := s.st.SystemProxyServer
		listenHost, listenPort, lerr := s.listenHostPort()
		off = func() error {
			host, port, err := listenHost, listenPort, lerr
			if endpoint != "" {
				var portText string
				if host, portText, err = net.SplitHostPort(endpoint); err == nil {
					port, err = strconv.Atoi(portText)
				}
			}
			if err != nil {
				return err
			}
			return owned.DisableOwned(host, port)
		}
	}
	return func() error {
		// Also after the write: a status poll during the slow OS calls
		// would otherwise cache the old reading.
		s.forgetSystemProxy()
		defer s.forgetSystemProxy()
		return proxyAdmin(off())
	}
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
	var admin *proxyAdminError
	if errors.As(err, &admin) {
		return admin.api()
	}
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
	// proxyMu: a change that only turns things off may stop the core and the
	// system proxy (stopUnbuilt).
	s.proxyMu.Lock()
	defer s.proxyMu.Unlock()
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
	r, res, _, err := s.build(p)
	if err == nil && yamlText != "" {
		err = s.newlyGone(r)
	}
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

// keepTailnet keeps the built-in tailnet of this computer in p, a profile
// about to replace cur by an import: no other app's configuration has one,
// and without its block this computer would leave the tailnet.
func keepTailnet(p, cur *profile.Profile) { p.Tailscale = cur.Clone().Tailscale }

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
	keepTailnet(p, s.prof)
	// The person's subscriptions stay; the config's providers join them.
	added := mergeImportedSubs(p, s.prof.Clone().Subscriptions, imported.Subscriptions)
	// The groups that used the kept subscriptions are gone: their lines,
	// and those of providers no group takes, join the new main group, so
	// they stay selectable.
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
	// Lines a subscription serves are not copied: a provider's config
	// carries them inline, and the copy would be listed twice.
	folded, _, _ := s.foldDuplicates(p, nil)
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
	if ch.Applied && len(added) > 0 {
		s.kickUpdates() // fetch the new subscriptions now, not at the next tick
	}
	res := api.ClashImportResult{Change: ch, Proxies: len(p.Proxies), Groups: len(p.Groups), Rules: len(p.Rules), Dropped: warns, SubscriptionsJoin: joined, SubscriptionsAdded: added, InSubscription: folded, MainGroup: mainGroupOf(p), Settings: settings,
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
	var on []int
	for i, o := range p.Overrides {
		if o.On() {
			on = append(on, i)
		}
	}
	f := false
	trial := p.Clone()
	for _, i := range on {
		trial.Overrides[i].Enabled = &f
	}
	// Lines the import itself names but no subscription has now are gone
	// lines (they work meanwhile); a name only an override brings in that
	// does not exist does not fit.
	base := map[string]bool{}
	if r, err := s.resolve(trial); err == nil {
		for _, g := range r.Gone {
			base[g.GoneKey()] = true
		}
	}
	fits := func(q *profile.Profile) error {
		if errs := q.CheckOverrides(); len(errs) > 0 {
			return errors.Join(errs...)
		}
		applied, owner, _ := q.WithOverrideRoutes()
		if len(owner.Clashes) > 0 {
			return errors.New(owner.Clashes[0].Text)
		}
		r, err := s.resolve(applied)
		if err != nil {
			return err
		}
		for _, g := range r.Gone {
			if !base[g.GoneKey()] {
				return errors.New(g.Unknown())
			}
		}
		return nil
	}
	if len(on) == 0 || fits(p) == nil {
		return nil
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
	sm := sum(api.SumModeSet, "mode -> %s", "mode", req.Mode)
	if !req.DryRun {
		// Quick clicks (#88): a reload holds s.mu for as long as the core
		// takes to start (seconds in enhanced mode), and every request,
		// the status too, waits behind it. Mode changes wait their turn
		// here instead, outside s.mu, and one that a newer choice has
		// replaced by then is not applied: at most the running reload and
		// the last choice.
		seq := s.modeSeq.Add(1)
		s.modeRun.Lock()
		defer s.modeRun.Unlock()
		if s.modeSeq.Load() != seq {
			s.mu.Lock()
			rev := s.rev
			s.mu.Unlock()
			sm.text += " (replaced by a newer choice)"
			return unchanged(sm.change(api.Change{Revision: rev})), nil
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !req.DryRun && s.prof.Mode == req.Mode && s.netOv.mode == "" && s.reloadPending == nil {
		// Already in effect: nothing to reload.
		return unchanged(sm.change(api.Change{Applied: true, Revision: s.rev})), nil
	}
	p := s.prof.Clone()
	p.Mode = req.Mode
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
	twin := map[string]dupLine{}
	for _, d := range duplicateLines(r) {
		twin[d.name] = d
	}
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
		d := twin[n.Name]
		out.Nodes = append(out.Nodes, api.NodeInfo{Node: n, Source: src, Via: r.Chains[n.Name], AddedBy: mark.Added, ChangedBy: mark.Changed, SameAs: d.twin, SameAsSubscription: d.sub})
	}
	return out, nil
}

// ImportNodes adds nodes from share links, base64, Clash YAML or sing-box JSON to the
// profile and to the first select group.
func (s *Service) ImportNodes(req api.ImportRequest) (api.ImportResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	parsed, err := node.ParseSubscription([]byte(req.Text))
	if err != nil {
		return api.ImportResult{}, errorf(api.CodeBadRequest, "pass share links (vless://, vmess://, ss://, trojan://, hy2://, tuic://), base64 of them, Clash YAML, sing-box JSON or a WireGuard .conf", "%v", err)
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
	twins := s.subscriptionTwins(p)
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
		// A subscription that serves the very same line keeps it up to
		// date; a copy would be listed twice and go stale.
		if sub, ok := sameAsSubscription(twins, n); ok {
			if res.InSubscription == nil {
				res.InSubscription = map[string]string{}
			}
			res.InSubscription[n.Name] = sub
			res.Skipped = append(res.Skipped, node.SkippedItem{Item: n.Name, Reason: fmt.Sprintf("already in subscription %q", sub)})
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
		if req.DryRun && len(res.Skipped) > 0 {
			// A preview says why each one was skipped (an XHTTP line, an
			// AmneziaWG configuration): not an error with a bare count.
			res.Change = unchanged(sum(api.SumNodesImported, "imported %d node(s)", "count", 0).change(api.Change{DryRun: true, Revision: s.rev}))
			return res, nil
		}
		e := errorf(api.CodeBadRequest, "", "nothing to import (%d skipped)", len(res.Skipped))
		for _, sk := range res.Skipped {
			e.Details = append(e.Details, sk.Item+": "+sk.Reason)
		}
		if len(res.Skipped) > 0 {
			first := res.Skipped[0]
			e.Message = "nothing to import: " + first.Item + ": " + first.Reason
			if len(res.Skipped) > 1 {
				e.Message += fmt.Sprintf(" (and %d more skipped)", len(res.Skipped)-1)
			}
		}
		return res, e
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
	// A recovery point first, as for a deleted group: the lines may have
	// no other copy.
	ch, err := s.applyConfig(p, req.DryRun, sum(api.SumNodesRemoved, "removed %d node(s)", "count", removed), "before removing lines")
	if err == nil && !req.DryRun {
		if sel := s.keepMainLine(); sel != nil {
			ch.Selected = sel
			ch.Summary += fmt.Sprintf("; %s now uses %s", sel.Group, sel.Member)
		}
	}
	return ch, err
}

func (s *Service) groupsLocked() ([]core.GroupState, error) {
	running := s.core.Running()
	live, err := s.liveGroups(running)
	return s.groupsFrom(running, live, err)
}

// liveGroups are the running core's groups (nil when it is stopped). It
// needs no lock: call it before taking s.mu, as it can be a call to Linker
// Helper.
func (s *Service) liveGroups(running bool) ([]core.GroupState, error) {
	if !running {
		return nil, nil
	}
	return s.core.Groups()
}

// groupsFrom is groupsLocked with the core already asked (liveGroups).
// Callers hold s.mu.
func (s *Service) groupsFrom(running bool, live []core.GroupState, liveErr error) ([]core.GroupState, error) {
	if running {
		if liveErr != nil {
			return nil, liveErr
		}
		// With an old Linker Helper the core runs fallback and smart
		// groups as url-test; say what the profile says.
		for i := range live {
			for _, g := range s.prof.Groups {
				if g.Name == live[i].Name && (g.Type == profile.GroupFallback || g.Type == profile.GroupSmart) {
					live[i].Type = g.Type
				}
			}
		}
		s.describeGroups(s.prof, live)
		return live, nil
	}
	r, err := s.resolve(s.prof)
	if err != nil {
		return nil, err
	}
	return s.groupsFromResolved(r, s.st.Selected, s.prof), nil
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
	running := s.core.Running() // the core first, without s.mu (see Status)
	live, liveErr := s.liveGroups(running)
	s.mu.Lock()
	defer s.mu.Unlock()
	g, err := s.groupsFrom(running, live, liveErr)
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
	// A test the user asked for: automatic groups move to its fastest line.
	delays, err := s.core.Test(core.UserTest(ctx), names, testURL, timeout)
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
	ov := s.withOverlay(s.prof)
	r, err := s.resolve(ov)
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
	req.RuleSets = s.explainSets(ov)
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
		if viaSystemProxy(sub) {
			info.UpdateViaNote = c.ViaNote
		}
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
	via, err := checkUpdateVia(req.UpdateVia)
	if err != nil {
		return api.Change{}, err
	}
	req.UpdateVia = via
	ua, err := checkUA(req.UserAgent)
	if err != nil {
		return api.Change{}, err
	}
	req.UserAgent = ua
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
		if c.FoundUA != "" {
			// The User-Agent that got it, for its updates.
			req.UserAgent = c.FoundUA
		}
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
	// A recovery point first, as for deleted lines: the address may have no
	// other copy.
	ch, err := s.applyConfig(p, req.DryRun, sum(api.SumSubsRemoved, "removed subscription(s) %s", "names", strings.Join(req.Names, ", ")), "before removing a subscription")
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

// subUA is the User-Agent a subscription is downloaded with: its own, else
// Linker's.
func subUA(sub profile.Subscription) string {
	if sub.UserAgent != "" {
		return sub.UserAgent
	}
	return subscriptionUA
}

// oneOffIdle closes the idle connections of a client made for one request
// or one job: without it they stay until the server closes them.
const oneOffIdle = 90 * time.Second

// subscriptionFallbackUAs are the User-Agents tried, in order, when a
// subscription without one of its own answers Linker's with something
// that is not a subscription: providers' panels (v2board, xboard, …) pick
// the answer by client, and some send others an HTML or JSON notice. The
// first that gets a subscription is kept as the subscription's own.
var subscriptionFallbackUAs = []string{"clash-verge/v2.0.0", "mihomo/1.19", "ClashMetaForAndroid/2.11", "v2rayN/7.0"}

func (s *Service) fetch(ctx context.Context, sub profile.Subscription) (*subCache, error) {
	ua := subUA(sub)
	client := s.http
	via, note := (*url.URL)(nil), ""
	if viaSystemProxy(sub) {
		// Through the system proxy, when it is another program's; else
		// automatically, saying why.
		if via, note = s.systemProxyFor(sub.URL); via != nil {
			client = &http.Client{Timeout: s.http.Timeout, Transport: &http.Transport{Proxy: http.ProxyURL(via), IdleConnTimeout: oneOffIdle}}
		} else {
			s.event("subscription", "%s: set to update through the system proxy, but %s; updating automatically", sub.Name, viaNoteText[note])
		}
	}
	body, hdr, err := s.downloadHeader(ctx, sub.URL, ua, client)
	if err != nil && via == nil && s.core.Running() {
		// Retry through Linker, for providers blocked locally.
		if pu := s.retryProxy(); pu != nil {
			client = &http.Client{Timeout: s.http.Timeout, Transport: &http.Transport{Proxy: http.ProxyURL(pu), IdleConnTimeout: oneOffIdle}}
			body, hdr, err = s.downloadHeader(ctx, sub.URL, ua, client)
		}
	}
	if err != nil {
		// Never pass on the URL: it carries the provider's token.
		msg := subError(err, sub.URL)
		if via != nil {
			msg = "through the system proxy " + via.Host + ": " + msg
		}
		var st httpStatusError
		if errors.As(err, &st) {
			return nil, &fetchError{msg, api.ReasonSubHTTP, map[string]string{"status": strconv.Itoa(st.code)}}
		}
		return nil, &fetchError{msg, api.ReasonSubNetwork, nil}
	}
	parsed, err := node.ParseSubscription(body)
	found := ""
	if err != nil && sub.UserAgent == "" {
		// Not a subscription for Linker's User-Agent: ask as other
		// clients do, the same way (direct or through the proxy). An
		// HTTP or network error was not about the client: no retry then.
		tried := []string{"Linker: " + describeAnswer(body, hdr).text}
		for _, alt := range subscriptionFallbackUAs {
			b, h, aerr := s.downloadHeader(ctx, sub.URL, alt, client)
			if aerr != nil {
				tried = append(tried, alt+": "+answerError(aerr))
				continue
			}
			if p, perr := node.ParseSubscription(b); perr == nil {
				parsed, err, body, hdr, found = p, nil, b, h, alt
				break
			}
			tried = append(tried, alt+": "+describeAnswer(b, h).text)
		}
		if found != "" {
			s.event("subscription", "%s: Linker's User-Agent got no subscription, %s got one; it is kept for this subscription's updates", sub.Name, found)
		} else {
			first := describeAnswer(body, hdr)
			return nil, &fetchError{"not a subscription (" + strings.Join(tried, "; ") + ")", first.code, first.args}
		}
	}
	if err != nil {
		a := describeAnswer(body, hdr)
		return nil, &fetchError{"not a subscription: " + a.text, a.code, a.args}
	}
	now := time.Now().UTC()
	c := &subCache{FoundUA: found, Nodes: node.Dedupe(parsed.Nodes, nil), Format: parsed.Format, UpdatedAt: now, LastAttempt: now, Skipped: parsed.Skipped,
		Suggested: parseUpdateInterval(hdr.Get("Profile-Update-Interval")), ViaNote: note}
	if u, ok := parseUserinfo(hdr.Get("Subscription-Userinfo")); ok {
		c.Usage = &u
	}
	return c, nil
}

// retryProxy is where a subscription the direct download could not reach
// is asked for again: the core's fetch port, which goes through the line
// chosen on Home whatever the rules say (V2EX #327: the proxy port's
// rules can send the address DIRECT, where it fails again), or the proxy
// port when the config has no fetch port (that line is DIRECT, a phone).
// nil when there is neither.
func (s *Service) retryProxy() *url.URL {
	if p := s.fetchVia.Load(); p != nil && *p != "" {
		return &url.URL{Scheme: "http", Host: *p, User: url.UserPassword(compile.FetchUser, s.fetchPass)}
	}
	host, port, err := s.listenHostPort()
	if err != nil {
		return nil
	}
	return &url.URL{Scheme: "http", Host: net.JoinHostPort(host, strconv.Itoa(port))}
}

// answer says what a download that is not a subscription was, with no
// part of it (it can name the account): a reason code and, in English,
// the kind, the HTTP status and the content type.
type answer struct {
	text string
	code string
	args map[string]string
}

func describeAnswer(body []byte, hdr http.Header) answer {
	ct := ""
	if hdr != nil {
		ct = hdr.Get("Content-Type")
	}
	media, _, _ := mime.ParseMediaType(ct)
	media = strings.ToLower(media)
	shown := cmp.Or(media, "no content type")
	trimmed := bytes.TrimSpace(bytes.TrimPrefix(body, []byte("\xef\xbb\xbf")))
	head := strings.ToLower(string(trimmed[:min(len(trimmed), 64)]))
	switch {
	case len(trimmed) == 0:
		return answer{"empty (HTTP 200)", api.ReasonSubFormatEmpty, nil}
	case media == "text/html" || media == "application/xhtml+xml" || strings.HasPrefix(head, "<!doctype html") || strings.HasPrefix(head, "<html"):
		return answer{"an HTML page (HTTP 200, " + shown + ")", api.ReasonSubFormatHTML, nil}
	case media == "application/json" || strings.HasSuffix(media, "+json") || ((trimmed[0] == '{' || trimmed[0] == '[') && json.Valid(trimmed)):
		return answer{"JSON (HTTP 200, " + shown + ")", api.ReasonSubFormatJSON, nil}
	}
	return answer{"content Linker does not read (HTTP 200, " + shown + ")", api.ReasonSubFormat, nil}
}

// answerError is a fallback download's failure, without the URL.
func answerError(err error) string {
	var st httpStatusError
	if errors.As(err, &st) {
		return "HTTP " + strconv.Itoa(st.code)
	}
	return "no answer"
}

// download fetches u with Linker's User-Agent.
func (s *Service) download(ctx context.Context, u string, client *http.Client) ([]byte, error) {
	b, _, err := s.downloadHeader(ctx, u, subscriptionUA, client)
	return b, err
}

// downloadHeader fetches u with the User-Agent ua and also returns the
// response headers.
func (s *Service) downloadHeader(ctx context.Context, u, ua string, client *http.Client) ([]byte, http.Header, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", ua)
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
// reloads the core if that changes what it runs with, or a change waits for
// a reload.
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
	// What was gone before, and each subscription's lines before, to tell
	// which places this update leaves without their line.
	goneBefore := map[string]bool{}
	if r, err := s.resolve(s.prof); err == nil {
		for _, g := range r.Gone {
			goneBefore[g.GoneKey()] = true
		}
	}
	linesBefore := map[string][]string{}
	for name := range fetched {
		for _, n := range s.loadSub(name).Nodes {
			linesBefore[name] = append(linesBefore[name], n.Name, name+"/"+n.Name)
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
		// A subscription that answered only another client's User-Agent
		// keeps that one for its next updates.
		p := s.prof
		for name, c := range fetched {
			if c.FoundUA == "" {
				continue
			}
			if p == s.prof {
				p = s.prof.Clone()
			}
			for i := range p.Subscriptions {
				if p.Subscriptions[i].Name == name && p.Subscriptions[i].UserAgent == "" {
					p.Subscriptions[i].UserAgent = c.FoundUA
				}
			}
		}
		if _, err := s.applyKeeping(p, false, sum(api.SumSubsUpdated, "subscriptions updated"), "", true); err != nil {
			if protected && !s.dnsReloadSuspended {
				err = s.failDNSReload(err, true)
				s.lastErr = err.Error()
			}
			return results, err
		}
		if r, err := s.resolve(s.prof); err == nil {
			var fresh []profile.GoneRef
			for _, g := range r.Gone {
				if !goneBefore[g.GoneKey()] {
					fresh = append(fresh, g)
				}
			}
			for i := range results {
				if ws := droppedBy(linesBefore[results[i].Name], fresh); len(ws) > 0 {
					results[i].Warnings = ws
					s.event("subscription", "%s: dropped %d line(s) the profile names; they use the main group (or reject) until they are back: %s", results[i].Name, len(ws), strings.Join(ws, "; "))
				}
			}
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
	s.fetchDueRuleSets(ctx)
}

// fetchDueRuleSets downloads the rule sets that are due (see dueRuleSets).
func (s *Service) fetchDueRuleSets(ctx context.Context) {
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

// selfPaths is Linker's own executable for the core's process rules, none
// when it is not known.
func selfPaths(exe string) []string {
	if exe == "" {
		return nil
	}
	return []string{exe}
}
