// Package api is the JSON contract between linkerd (the daemon) and its
// clients: the CLI, the desktop app and agents. All endpoints live under
// /v1 on the daemon's loopback address and need the bearer token stored in
// the daemon file.
package api

import (
	"time"

	"github.com/chenhg5/linker/internal/backup"
	"github.com/chenhg5/linker/internal/core"
	"github.com/chenhg5/linker/internal/migration"
	"github.com/chenhg5/linker/internal/netaudit"
	"github.com/chenhg5/linker/internal/netinfo"
	"github.com/chenhg5/linker/internal/node"
	"github.com/chenhg5/linker/internal/profile"
	"github.com/chenhg5/linker/internal/route"
	"github.com/chenhg5/linker/internal/sysproxy"
)

// VersionHeader carries the answering Linker's version on every API
// response, so a client can tell it is older than the daemon.
const VersionHeader = "Linker-Version"

// Error codes. Each maps to a CLI exit code.
const (
	CodeBadRequest   = "bad_request"  // exit 2
	CodeNotFound     = "not_found"    // exit 3
	CodeUnauthorized = "unauthorized" // exit 4
	CodeInvalid      = "invalid"      // exit 5: config invalid or state conflict
	CodeConflict     = "conflict"     // exit 5: profile changed since revision
	CodeUnavailable  = "unavailable"  // exit 6: daemon or core not reachable
	CodeUnsupported  = "unsupported"  // exit 7
	CodeInternal     = "internal"     // exit 1
)

// Error is the body of every non-2xx response.
type Error struct {
	Code       string `json:"error"`
	Message    string `json:"message"`
	Suggestion string `json:"suggestion,omitempty"`
	Retryable  bool   `json:"retryable"`
	// Details lists specifics, e.g. what still refers to a group that
	// cannot be removed.
	Details []string `json:"details,omitempty"`
	// ReasonCode and ReasonArgs say which known problem this is (codes
	// and value names: Reasons), for apps that translate. Code stays the
	// broad category.
	ReasonCode string            `json:"reason_code,omitempty"`
	ReasonArgs map[string]string `json:"reason_args,omitempty"`
	// StartIssue is set when a start failed on a busy listen address:
	// which setting, and a free address next to it.
	StartIssue *StartIssue `json:"start_issue,omitempty"`
	// AppliedRevision names a profile saved before its core reload failed.
	AppliedRevision string `json:"applied_revision,omitempty"`
}

func (e *Error) Error() string { return e.Message }

// Status is GET /v1/status.
type Status struct {
	Version     string           `json:"version"`
	Core        string           `json:"core"`
	CoreVersion string           `json:"core_version"`
	Running     bool             `json:"running"`
	Mode        string           `json:"mode"`
	Listen      string           `json:"listen"`
	SystemProxy *sysproxy.Status `json:"system_proxy,omitempty"`
	Home        string           `json:"home"`
	Revision    string           `json:"revision"`
	Nodes       int              `json:"nodes"`
	// LinesFrom is the current subscription: the source the main group and
	// its automatic group take lines from ("profile" for the lines added
	// by hand, "subscription:<name>"), empty otherwise. Sources lists the
	// sources and whether each is in use (several can be: see
	// LinesFromRequest.Enabled).
	LinesFrom string            `json:"lines_from,omitempty"`
	Sources   []LineSource      `json:"sources,omitempty"`
	Groups    []core.GroupState `json:"groups,omitempty"`
	// Nicknames are display names for nodes, by node name.
	Nicknames map[string]string `json:"nicknames,omitempty"`
	// RouteGroups are the person's own policy groups, in profile order,
	// that app, site and device routes can name as "group:<name>": every
	// group but the main one (the home page choice, "proxy"), the
	// automatic ones ("auto", a country) and apps' own groups.
	RouteGroups []string `json:"route_groups,omitempty"`
	// Via is the profile's proxy chains: by node name, the node or group
	// it connects through.
	Via       map[string]string `json:"via,omitempty"`
	LastError string            `json:"last_error,omitempty"`
	// LastErrorCode and LastErrorArgs say which known problem LastError is
	// (Reasons), when it is one.
	LastErrorCode string            `json:"last_error_code,omitempty"`
	LastErrorArgs map[string]string `json:"last_error_args,omitempty"`
	Warnings      []string          `json:"warnings,omitempty"`
	// TUN: enhanced mode is on in the profile (a virtual network interface
	// takes every app's traffic).
	TUN bool `json:"tun,omitempty"`
	// AppsBlocked counts the apps blocked when Linker is off
	// (GET /v1/appblock), where this system can block apps.
	AppsBlocked int `json:"apps_blocked,omitempty"`
	// Capture says what sends this computer's traffic to Linker while it
	// runs: CaptureTUN (enhanced mode), CaptureSystemProxy (the OS proxy
	// points at Linker's port) or CaptureNone (neither: only apps set to
	// use Linker's address go through it). Empty when Linker is off, on a
	// server or router, and on phones.
	Capture string `json:"capture,omitempty"`
	// DirectDNS is how the direct DNS server answers when it falls back:
	// in enhanced or gateway mode, "system" asks the network's DNS server
	// (DHCP) with public servers behind it (#290). Absent otherwise.
	DirectDNS *DirectDNS `json:"direct_dns,omitempty"`
	// TUNNeedsAdmin: the profile wants enhanced mode, but this Windows app
	// is not elevated, so the core is running in normal mode. The app shows
	// a "Restart as administrator" action; there is no Helper on Windows.
	TUNNeedsAdmin bool `json:"tun_needs_admin,omitempty"`
	// Admin: this Windows app process is elevated (UAC). False elsewhere.
	Admin bool `json:"admin,omitempty"`
	// AdminSupported: this platform uses the elevated-app enhanced mode
	// (Windows), so turning it on can restart Linker as administrator.
	AdminSupported bool `json:"admin_supported,omitempty"`
	// Helper is the Linker Helper that enhanced mode needs: "ready",
	// "outdated" (it answers, but cannot run this Linker's core: turning
	// enhanced mode on upgrades it), "missing" (not installed or not
	// running), or empty where enhanced mode is not available.
	Helper string `json:"helper,omitempty"`
	// HelperUpdate: an update of the Helper is due, because its code
	// (internal/helperrev) is not what this Linker comes with. A "ready"
	// one keeps working meanwhile; the app offers to update it, and turning
	// enhanced mode on updates it. Always true for an "outdated" one.
	HelperUpdate bool `json:"helper_update,omitempty"`
	// HelperStale: HelperUpdate while enhanced mode is on and the core
	// runs in that Helper, so this version's changes to it are not active. POST
	// /v1/helper/install updates it (the system asks for the
	// administrator password) and connects again in the new one.
	HelperStale bool `json:"helper_stale,omitempty"`
	// HelperRecovery is set while Linker reconnects by itself after the
	// Linker Helper restarted unexpectedly (its core no longer runs), and
	// when it gave up: see HelperRecovery.
	HelperRecovery *HelperRecovery `json:"helper_recovery,omitempty"`
	// HelperRegistration (macOS 13+, the app): the Linker Helper bundled
	// in the app, as SMAppService sees it: "not_registered", "enabled",
	// "requires_approval" (allow it in System Settings › General › Login
	// Items & Extensions; POST /v1/helper/approve opens it) or "not_found".
	// Absent elsewhere.
	HelperRegistration string `json:"helper_registration,omitempty"`
	// HelperSetup is set where enhanced mode is possible but this Linker
	// cannot install the helper itself (the CLI daemon, Linux): what a
	// person runs to start it. Clients ask for it while Helper is not
	// "ready".
	HelperSetup *HelperSetup `json:"helper_setup,omitempty"`
	// StartIssue is why the last start failed, when Linker knows a fix:
	// today a listen port another program uses (with a free one nearby).
	StartIssue *StartIssue `json:"start_issue,omitempty"`
	// NetworkPolicy is the network policy in force on this network (it
	// may set Mode), or empty.
	NetworkPolicy string `json:"network_policy,omitempty"`
	// Features are optional parts of Linker this build and platform
	// offer. Clients hide what is not offered.
	Features Features `json:"features"`
	// Accent is the UI's accent colour (one of Accents), kept by the
	// daemon so the app and the LAN web UI share it; DefaultAccent until
	// someone picks one. AccentChosen: someone picked one (clients that
	// kept their own choice send it once while this is false).
	Accent       string `json:"accent,omitempty"`
	AccentChosen bool   `json:"accent_chosen,omitempty"`
	// RuleData is set while the running config waits for rule data Linker
	// has no copy of yet (GeoIP / GeoSite, rule lists): their rules match
	// nothing until it arrives. Absent when every set has a copy.
	RuleData *RuleDataState `json:"rule_data,omitempty"`
}

// RuleDataState is the rule data the core runs without (Status.RuleData).
type RuleDataState struct {
	// Pending are the rule sets still missing, by the names GET
	// /v1/rulesets shows (geoip-cn, a rule list's name, AS13335).
	Pending []string `json:"pending"`
	// Downloading: a download runs now. Linker tries directly, then
	// through its own proxy, and tries again every minute.
	Downloading bool `json:"downloading,omitempty"`
	// Error is the last failed try's error, if any.
	Error string `json:"error,omitempty"`
}

// Accents are the UI's accent colours; DefaultAccent is used until one is
// chosen (and by daemons older than the setting).
var Accents = []string{"mist", "sage", "mint", "clay", "mono"}

// DefaultAccent is the accent colour nobody picked.
const DefaultAccent = "mist"

// HomeLayout is which cards the UI's home page shows, in order, and how
// wide each one is: a preference of this computer, shared by the app and
// the LAN web UI. The daemon keeps it without knowing the cards (the UI
// owns them and drops ids it does not know), so a newer UI can add cards
// an older daemon stores as they are.
type HomeLayout struct {
	Version int        `json:"version"`
	Cards   []HomeCard `json:"cards"`
}

// HomeCard is one card on the home page. Size is one of HomeCardSizes,
// or empty for the card's default.
type HomeCard struct {
	ID   string `json:"id"`
	Size string `json:"size,omitempty"`
}

// HomeCardSizes are the widths a card can take on the home page's
// three-column grid.
var HomeCardSizes = []string{"third", "twoThirds", "full"}

// HomeLayoutVersion is the layout format this Linker writes.
const HomeLayoutVersion = 1

// MaxHomeCards bounds the cards a layout may name.
const MaxHomeCards = 64

// Features says which optional parts of Linker work here.
type Features struct {
	// NetworkAudit: the tunnel audit (GET /v1/network/audit) inspects this
	// system (macOS for now).
	NetworkAudit bool `json:"network_audit"`
	// Platform is "ios" or "android" when the daemon runs inside a phone
	// app (the core runs in the system VPN; there is no system proxy,
	// Linker Helper, LAN port or update check), and empty on a desktop.
	Platform string `json:"platform,omitempty"`
	// AutoBackup: scheduled backups (GET /v1/backups/schedule) are made
	// here. Not on the phones.
	AutoBackup bool `json:"auto_backup,omitempty"`
	// Unlock: service checks (/v1/unlock) work here. False inside the
	// phone apps, where those endpoints answer unsupported.
	Unlock bool `json:"unlock"`
	// Tailscale: this build can run the embedded tailnet (profile
	// tailscale, GET /v1/tailscale). Desktops only.
	Tailscale bool `json:"tailscale,omitempty"`
}

// Change is the result of a state-changing request.
type Change struct {
	DryRun   bool   `json:"dry_run"`
	Applied  bool   `json:"applied"`
	Revision string `json:"revision"`
	Reloaded bool   `json:"reloaded"`
	// Changed is false when there was nothing to do: the profile, the
	// choice or the state already was so (the revision stays the same).
	// A dry run says whether applying it would change something.
	Changed bool   `json:"changed"`
	Summary string `json:"summary"`
	// SummaryCode and SummaryArgs say the same as Summary for apps that
	// translate (codes and value names: Summaries). Clients that do not
	// know a code show Summary.
	SummaryCode string            `json:"summary_code,omitempty"`
	SummaryArgs map[string]string `json:"summary_args,omitempty"`
	Warnings    []string          `json:"warnings,omitempty"`
	// SystemProxyReason is the reason code (Reasons) of a system proxy
	// that could not be set along with the change (the core started, or its
	// port moved); the warning says it in English.
	SystemProxyReason string `json:"system_proxy_reason,omitempty"`
	// Selected is set when the change picked a line on its own: the first
	// lines arrived while the main group was on DIRECT.
	Selected *Selection `json:"selected,omitempty"`
	// TemporaryRule is set when the change made a temporary rule.
	TemporaryRule *TempRule `json:"temporary,omitempty"`
	// Changes lists, item by item, what a change to the profile adds,
	// removes or updates (a dry run: would). Names only, never values.
	Changes []ChangeItem `json:"changes,omitempty"`
	// ChangesMore counts the items left out of Changes, which keeps the
	// first MaxChangeItems (an import of thousands of lines).
	ChangesMore int `json:"changes_more,omitempty"`
	// BackupID and BackupAt name the recovery point saved just before the
	// change, when it saved one: what an Undo restores.
	BackupID string     `json:"backup_id,omitempty"`
	BackupAt *time.Time `json:"backup_at,omitempty"`
}

// MaxChangeItems bounds Change.Changes.
const MaxChangeItems = 100

// ChangeItem is one item a profile change touches. Action is add, remove,
// update or move (rule order); Kind is node, subscription, group,
// rule_list, rule, network_policy, nickname, via, dns_host, dns_server, dns_policy or
// setting (Name is then its profile key, e.g. mode or dns.remote).
type ChangeItem struct {
	Action string `json:"action"`
	Kind   string `json:"kind"`
	Name   string `json:"name"`
}

// Selection is a group's chosen member.
type Selection struct {
	Group  string `json:"group"`
	Member string `json:"member"`
}

// StartRequest is POST /v1/core/start.
type StartRequest struct {
	SystemProxy bool `json:"system_proxy,omitempty"`
	// DryRun builds and checks the config without starting.
	DryRun bool `json:"dry_run,omitempty"`
}

// StopRequest is POST /v1/core/stop (an empty body stops).
type StopRequest struct {
	DryRun bool `json:"dry_run,omitempty"`
	// Force stops the core even when the system proxy or DNS cannot be
	// restored first; the error then says what was left behind.
	Force bool `json:"force,omitempty"`
}

// SpeedRequest is POST /v1/speed.
type SpeedRequest struct {
	// DryRun measures and says which line each group would take, without
	// moving any.
	DryRun bool `json:"dry_run,omitempty"`
}

// Profile is GET /v1/profile and the body of PUT /v1/profile.
type Profile struct {
	YAML     string `json:"yaml"`
	Revision string `json:"revision"`
	DryRun   bool   `json:"dry_run,omitempty"`
	// SecretsHidden: GET /v1/profile replaced node secrets and subscription
	// URLs with placeholders (*** and scheme://host/…), as it does unless
	// ?secrets=true. PUT puts the saved ones back where placeholders remain.
	SecretsHidden bool `json:"secrets_hidden,omitempty"`
}

// ModeRequest is POST /v1/mode.
type ModeRequest struct {
	Mode   string `json:"mode"`
	DryRun bool   `json:"dry_run,omitempty"`
}

// NodeList is GET /v1/nodes.
type NodeList struct {
	Nodes []NodeInfo `json:"nodes"`
	// Total is how many nodes match ?source= and ?q= (all when neither is
	// given), before ?limit=; Truncated says the limit left some out.
	Total     int  `json:"total"`
	Truncated bool `json:"truncated,omitempty"`
}

// NodeInfo is a node plus where it came from.
type NodeInfo struct {
	node.Node
	Source string `json:"source"` // "profile" or "subscription:<name>"
	// Via is the node or group this node connects through, if any.
	Via string `json:"via,omitempty"`
	// AddedBy is the override that added the node (docs/profile.md,
	// "Overrides"); ChangedBy are the overrides whose patches changed it,
	// each with the fields it changed (names only, never values; "via"
	// when it sends the node via another one).
	AddedBy   string               `json:"added_by,omitempty"`
	ChangedBy []profile.NodeChange `json:"changed_by,omitempty"`
	// SameAs is set on a line of the profile that a subscription also
	// serves (every field but the name, and the chain, the same): that
	// line's name. SameAsSubscription is the subscription.
	SameAs             string `json:"same_as,omitempty"`
	SameAsSubscription string `json:"same_as_subscription,omitempty"`
}

// DuplicateLine is a line of the profile that a subscription also serves.
type DuplicateLine struct {
	Name         string `json:"name"`         // the profile's line
	Subscription string `json:"subscription"` // the subscription that serves it
	// Twin is the subscription's line: as named now in a list, as named
	// once the copy is gone in a removal (usually the plain name again).
	Twin string `json:"twin"`
	// Refs are what named the profile's line (removals only): they now
	// name Twin.
	Refs []string `json:"refs,omitempty"`
}

// DuplicateLines answers GET /v1/nodes/duplicates.
type DuplicateLines struct {
	Lines []DuplicateLine `json:"lines"`
}

// DuplicateRemove asks POST /v1/nodes/duplicates/remove to remove the
// named profile lines (none: every duplicate).
type DuplicateRemove struct {
	Names  []string `json:"names,omitempty"`
	DryRun bool     `json:"dry_run,omitempty"`
}

// DuplicateRemoved is what a removal did, or would do.
type DuplicateRemoved struct {
	Change
	Lines []DuplicateLine `json:"lines"`
}

// NodeShare is GET /v1/nodes/share?name=<node>[&secrets=true]: one
// node's share link. Without secrets=true, secrets are placeholders.
type NodeShare struct {
	Name    string `json:"name"`
	URI     string `json:"uri"`
	Secrets bool   `json:"secrets"`
	Source  string `json:"source"` // "profile" or "subscription:<name>"
	// Warnings list settings the link format cannot carry.
	Warnings []string `json:"warnings,omitempty"`
}

// NodesExport is POST /v1/nodes/export[?secrets=true]: Format clash,
// singbox or links; Names empty means every node. The answer is an
// export.Result.
type NodesExport struct {
	Format string   `json:"format"`
	Names  []string `json:"names,omitempty"`
}

// ImportRequest is POST /v1/nodes/import: share links, base64 or Clash YAML.
type ImportRequest struct {
	Text   string `json:"text"`
	DryRun bool   `json:"dry_run,omitempty"`
}

// ImportResult reports an import.
type ImportResult struct {
	Change
	Format   string             `json:"format"`
	Imported []string           `json:"imported"`
	Skipped  []node.SkippedItem `json:"skipped,omitempty"`
	// Filled are nodes restored without credentials (missing_credentials)
	// that an imported node of the same name and destination filled in.
	Filled []string `json:"filled,omitempty"`
	// InSubscription are nodes not added because a subscription already
	// serves the very same line (every field but the name): name ->
	// subscription.
	InSubscription map[string]string `json:"in_subscription,omitempty"`
}

// NamesRequest names nodes, rules or subscriptions.
type NamesRequest struct {
	Names  []string `json:"names"`
	DryRun bool     `json:"dry_run,omitempty"`
}

// SelectRequest is POST /v1/groups/select.
type SelectRequest struct {
	Group  string `json:"group"`
	Member string `json:"member"`
	DryRun bool   `json:"dry_run,omitempty"`
}

// TestRequest is POST /v1/test. Empty Names tests every node.
type TestRequest struct {
	Names     []string `json:"names,omitempty"`
	Group     string   `json:"group,omitempty"`
	URL       string   `json:"url,omitempty"`
	TimeoutMS int      `json:"timeout_ms,omitempty"`
}

// GroupProbeRequest is POST /v1/groups/probe: time reaching Dest
// (host:port) through every member of smart group Group, next to the
// member the group uses for it now. With DryRun nothing is dialed.
type GroupProbeRequest struct {
	Group  string `json:"group"`
	Dest   string `json:"dest"`
	DryRun bool   `json:"dry_run,omitempty"`
}

// GroupProbe is the answer to POST /v1/groups/probe.
type GroupProbe = core.GroupProbe

// TestResult is the answer to POST /v1/test, fastest first.
type TestResult struct {
	URL     string       `json:"url"`
	Results []core.Delay `json:"results"`
}

// GroupSet is POST /v1/groups/set: add a policy group or replace the one
// with the same name.
type GroupSet struct {
	Group profile.Group `json:"group"`
	// OldName renames a group: the group named OldName becomes Group, and
	// everything that names it (other groups, rules and sub-rule tables,
	// listeners, chains, the global policy, network policies and its saved
	// choice) follows in the same change. Empty, or Group.Name: add the
	// group or replace the one with its name.
	OldName string `json:"old_name,omitempty"`
	DryRun  bool   `json:"dry_run,omitempty"`
}

// GroupConfigList is GET /v1/groups/config: the policy groups as the
// profile defines them (members, subscriptions, filter, test settings),
// for editing one with POST /v1/groups/set. Groups that overrides add and
// Linker's per-app groups ("App: …", made by `linker app route`) are not
// in it. Subscriptions are the names a group can use.
type GroupConfigList struct {
	Groups        []profile.Group `json:"groups"`
	Subscriptions []string        `json:"subscriptions"`
}

// GroupRemove is POST /v1/groups/remove. A group still referred to (by
// another group, a chain, a rule, the global policy or a network policy)
// is not removed: the error's details list the references.
type GroupRemove struct {
	Name   string `json:"name"`
	DryRun bool   `json:"dry_run,omitempty"`
}

// GroupAddAuto is POST /v1/groups/add-auto: an automatic group (url-test,
// "pick the fastest") made of the main group's lines, added to the main
// group as its first member without being chosen. Name defaults to
// "Auto"; a name already taken gets " 2", " 3", ...
type GroupAddAuto struct {
	Name   string `json:"name,omitempty"`
	DryRun bool   `json:"dry_run,omitempty"`
}

// ListenerList is GET /v1/listeners: the listeners, with passwords as ***
// unless ?secrets=true, the sub-rule tables a listener can use, and
// warnings (a listener open to other devices without a password).
type ListenerList struct {
	Listeners []profile.Listener `json:"listeners"`
	SubRules  []string           `json:"sub_rules"`
	Warnings  []string           `json:"warnings,omitempty"`
}

// ListenerSet is POST /v1/listeners/set: add a listener or replace the one
// with its name. A user password of *** keeps that user's saved password.
// A listener without limit keeps its saved speed limit (older clients do
// not know it); limit {} removes it.
type ListenerSet struct {
	Listener profile.Listener `json:"listener"`
	DryRun   bool             `json:"dry_run,omitempty"`
}

// ListenerRemove is POST /v1/listeners/remove. A listener that rules still
// name (IN-NAME) is not removed: the error's details list them.
type ListenerRemove struct {
	Name   string `json:"name"`
	DryRun bool   `json:"dry_run,omitempty"`
}

// SubRuleTable is one sub-rule table: its name and rule lines, and what
// uses it (listeners by name, and how many SUB-RULE rules enter it).
type SubRuleTable struct {
	Name      string   `json:"name"`
	Rules     []string `json:"rules"`
	Listeners []string `json:"listeners,omitempty"`
	SubRules  int      `json:"sub_rules,omitempty"`
}

// SubRuleSet is POST /v1/sub-rules/set: add a sub-rule table or replace
// the rules of the one with this name.
type SubRuleSet struct {
	Name   string   `json:"name"`
	Rules  []string `json:"rules"`
	DryRun bool     `json:"dry_run,omitempty"`
}

// SubRuleRemove is POST /v1/sub-rules/remove. A table a listener or a
// SUB-RULE rule still uses is not removed: the error's details list them.
type SubRuleRemove struct {
	Name   string `json:"name"`
	DryRun bool   `json:"dry_run,omitempty"`
}

// Delays is GET /v1/delays: the last latency test of each node or group
// (POST /v1/test), by name. max_age (seconds, default 600) limits how old;
// 0 returns all. Results are kept in delays.json across restarts.
type Delays struct {
	Delays map[string]NodeDelay `json:"delays"`
}

// NodeDelay is one latency measurement: MS, or Error when it failed.
type NodeDelay struct {
	MS    int    `json:"ms,omitempty"`
	Error string `json:"error,omitempty"`
	// ErrorCode: what kind of failure (Reasons, delay.*).
	ErrorCode string    `json:"error_code,omitempty"`
	At        time.Time `json:"at"`
}

// SubscriptionAdd is POST /v1/subscriptions/add.
type SubscriptionAdd struct {
	profile.Subscription
	// Group, if set, adds the subscription's nodes to this group (created as
	// a select group when missing).
	Group string `json:"group,omitempty"`
	// Update fetches the subscription right away.
	Update bool `json:"update,omitempty"`
	DryRun bool `json:"dry_run,omitempty"`
}

// SubscriptionInstall is a subscription from a one-click import link
// (linker://install-config; not an HTTP route: the app runs it after the
// person allows it). URL carries the provider's token.
type SubscriptionInstall struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

// SubscriptionInfo is one entry of GET /v1/subscriptions.
// Its url is masked (scheme://host/…) unless ?secrets=true: it carries
// the provider's token.
type SubscriptionInfo struct {
	profile.Subscription
	Nodes     int    `json:"nodes"`
	UpdatedAt string `json:"updated_at,omitempty"` // last successful update
	LastError string `json:"last_error,omitempty"` // of the last attempt, if it failed
	// LastErrorCode and LastErrorArgs: which known problem it was (Reasons).
	LastErrorCode string            `json:"last_error_code,omitempty"`
	LastErrorArgs map[string]string `json:"last_error_args,omitempty"`
	// LastAttempt is the last fetch, successful or not; Failures counts
	// failed fetches in a row (retries back off from 5 minutes, doubling,
	// up to the interval). The cached nodes stay in use meanwhile.
	LastAttempt string `json:"last_attempt,omitempty"`
	Failures    int    `json:"failures,omitempty"`
	// Usage is the plan as the provider reports it (subscription-userinfo
	// header), as of the last successful update; nil if it does not.
	Usage *SubscriptionUsage `json:"usage,omitempty"`
	// SuggestedInterval is the provider's update interval
	// (profile-update-interval), e.g. "24h0m0s".
	SuggestedInterval string `json:"suggested_interval,omitempty"`
	// UpdateViaNote: the subscription updates through the system proxy
	// (update_via system_proxy), but its last update went automatically,
	// because the system proxy is Linker itself ("linker"), none is set
	// ("none"), it is only an automatic configuration ("pac"), or the
	// setting could not be read ("unreadable").
	UpdateViaNote string `json:"update_via_note,omitempty"`
}

// SubscriptionSet is POST /v1/subscriptions/set (and, without saving,
// /v1/subscriptions/preview): change one subscription; nil fields stay.
// Interval "0" means update by hand only. Renamed nodes keep their place
// in groups, rules, nicknames, network policies and selections. NewName
// renames the subscription itself: groups that use it, the current
// subscription (lines_from) and overrides scoped to it follow, in the same
// change (a dry run lists them in Changes).
type SubscriptionSet struct {
	Name     string                `json:"name"`
	NewName  *string               `json:"new_name,omitempty"`
	Interval *string               `json:"interval,omitempty"`
	Filter   *string               `json:"filter,omitempty"`
	Exclude  *string               `json:"exclude,omitempty"`
	Rename   *[]profile.RenameRule `json:"rename,omitempty"`
	Flag     *bool                 `json:"flag,omitempty"`
	// UserAgent sent when downloading it; "" goes back to Linker's.
	UserAgent *string `json:"user_agent,omitempty"`
	// UpdateVia: "" (automatic) or "system_proxy" (Subscription.UpdateVia).
	UpdateVia *string `json:"update_via,omitempty"`
	DryRun    bool    `json:"dry_run,omitempty"`
}

// SubscriptionPreview is POST /v1/subscriptions/preview: the cached nodes
// as the edit would name and filter them, the references that would follow
// renamed nodes, and the ones that would lose dropped nodes.
type SubscriptionPreview struct {
	Nodes   []profile.SubscriptionNode `json:"nodes"`
	Total   int                        `json:"total"`
	Kept    int                        `json:"kept"`
	Renamed int                        `json:"renamed"`
	Follow  []NodeRefChange            `json:"follow,omitempty"`
	Lost    []NodeRefChange            `json:"lost,omitempty"`
}

// NodeRefChange is a node the profile refers to (Where) that an edit
// renames (NewName) or drops (NewName empty).
type NodeRefChange struct {
	Name    string   `json:"name"`
	NewName string   `json:"new_name,omitempty"`
	Where   []string `json:"where"`
}

// SubscriptionUsage is a plan's data and expiry. Total 0 means the
// provider gave no limit; Expire is empty without an expiry. Alert is
// expired, exhausted (no data left), expiring (7 days or less), low (90%
// used) or empty.
type SubscriptionUsage struct {
	Upload    int64  `json:"upload"`
	Download  int64  `json:"download"`
	Used      int64  `json:"used"`
	Total     int64  `json:"total"`
	Remaining int64  `json:"remaining"`
	Expire    string `json:"expire,omitempty"`
	DaysLeft  *int   `json:"days_left,omitempty"`
	Alert     string `json:"alert,omitempty"`
}

// SubscriptionUpdateResult is POST /v1/subscriptions/update.
type SubscriptionUpdateResult struct {
	Name    string             `json:"name"`
	Format  string             `json:"format,omitempty"`
	Nodes   int                `json:"nodes"`
	Skipped []node.SkippedItem `json:"skipped,omitempty"`
	// Warnings name the places (rules, the global policy, listeners,
	// groups, via) that named a line this update dropped, and what they
	// use until it is back (see GoneLine).
	Warnings []string `json:"warnings,omitempty"`
	Error    string   `json:"error,omitempty"`
	// ErrorCode and ErrorArgs: which known problem Error is (Reasons).
	ErrorCode string            `json:"error_code,omitempty"`
	ErrorArgs map[string]string `json:"error_args,omitempty"`
}

// HelperRecovery is Linker reconnecting by itself after the Linker Helper
// restarted unexpectedly while enhanced mode was on (macOS: launchd starts
// it again, without a core). State is "reconnecting" (waiting for the
// Helper to answer, or between tries) or "failed" (it gave up after
// several tries; Error says why, and Connect on Home starts again).
type HelperRecovery struct {
	State string    `json:"state"`
	Since time.Time `json:"since"`
	Tries int       `json:"tries,omitempty"`
	Error string    `json:"error,omitempty"`
}

// StartIssue is a start failure with a known fix.
type StartIssue struct {
	Reason     string `json:"reason"`  // port_in_use
	Setting    string `json:"setting"` // listen, browser_listen, socks_listen or http_listen
	Listen     string `json:"listen"`  // the busy address
	FreeListen string `json:"free_listen,omitempty"`
	// HolderPID and HolderName say which program listens on the busy
	// address, where the system tells (lsof, /proc, the TCP table);
	// HolderLinker: it is this Linker's own program, another copy of it
	// that is still running.
	HolderPID    int    `json:"holder_pid,omitempty"`
	HolderName   string `json:"holder_name,omitempty"`
	HolderLinker bool   `json:"holder_linker,omitempty"`
}

// AppShowRequest is POST /v1/app/show: a second launch of the Linker app
// asks the running one to show its window and handle the launch's
// arguments (linker:// links), then exits.
type AppShowRequest struct {
	Args []string `json:"args,omitempty"`
}

// HelperSetup tells a person how to start the Linker Helper themselves.
type HelperSetup struct {
	// Command to run in a terminal, e.g. "sudo linker helper install".
	Command string `json:"command"`
	// Mode is "install" (a system service that keeps running) or "run"
	// (runs in the foreground: keep it running).
	Mode string `json:"mode"`
}

// HelperSetup modes.
const (
	HelperSetupInstall = "install"
	HelperSetupRun     = "run"
)

// RuleList is GET /v1/rules.
type RuleList struct {
	Revision    string          `json:"revision"`
	PreviewBase string          `json:"preview_base"`
	Rules       []RuleInfo      `json:"rules"`
	Effective   []EffectiveRule `json:"effective,omitempty"`
	// Overrides are the rules overrides add, with where they go among
	// Rules: the order in force is device rules, temporary rules and
	// modules, the overrides' prepended rules, the profile's own rules,
	// the overrides' appended rules, then the final MATCH.
	Overrides []OverrideRule `json:"overrides,omitempty"`
}

// Rule sources are inferred from conditions and policies, not persisted authors.
const (
	RuleSourceDevice   = "device"   // Devices page: SRC-IP-CIDR of one host; always first
	RuleSourceApp      = "app"      // process conditions: PROCESS-NAME, PROCESS-PATH
	RuleSourceBrowser  = "browser"  // browser profiles: IN-USER
	RuleSourceSite     = "site"     // website conditions: DOMAIN, DOMAIN-SUFFIX
	RuleSourceCategory = "category" // website conditions: a site category's lines
	RuleSourceList     = "list"     // website conditions: a subscribed rule list (RULE-SET)
	RuleSourceFinal    = "final"    // the final MATCH rule
	RuleSourceManual   = "manual"   // anything else
)

// GoneLine says that the line an entry names is gone now: no subscription
// has it (the provider dropped or renamed it). The entry stays as written
// and uses the line again once it is back; meanwhile its traffic uses
// Using: the main group, or REJECT when the main group has no line left
// (never DIRECT).
type GoneLine struct {
	Line  string `json:"line"`
	Using string `json:"using"`
}

// RuleInfo is one rule of GET /v1/rules: the parsed rule, where it comes
// from, and the parse error of a line Linker cannot read.
type RuleInfo struct {
	profile.Rule
	Source string `json:"source,omitempty"`
	Error  string `json:"error,omitempty"`
	// Gone: the rule's policy is a line that is gone now.
	Gone *GoneLine `json:"gone,omitempty"`
	// RemovedBy is the override that deletes this rule from the rules in
	// force (it stays in the profile; switching the override off brings
	// it back).
	RemovedBy string `json:"removed_by,omitempty"`
}

// OverrideRule is a rule an override adds, in RuleList.Overrides: read
// only here, it is edited in its override. Before is the index in
// RuleList.Rules of the rule it goes before (the length of Rules for
// none); several with the same Before keep their order.
type OverrideRule struct {
	profile.Rule
	Override string `json:"override"`
	Before   int    `json:"before"`
	Error    string `json:"error,omitempty"`
}

// RuleTypes is GET /v1/rules/types: what a rule editor can offer.
type RuleTypes struct {
	Types []profile.RuleTypeInfo `json:"types"`
	// Policies a rule can name: DIRECT, REJECT, the tailnet (when the
	// profile has one), groups, then nodes.
	Policies []string `json:"policies"`
	Groups   []string `json:"groups"`
	// RuleSets are the profile's rule set names, for RULE-SET rules.
	RuleSets   []string       `json:"rule_sets"`
	Categories []RuleCategory `json:"categories,omitempty"`
}

// RuleCheck is POST /v1/rules/check: validate a rule line without saving
// it. Index, when set, checks it as a replacement for that rule.
type RuleCheck struct {
	Rule  string `json:"rule"`
	Index *int   `json:"index,omitempty"`
}

// RuleCheckResult reports whether a rule is valid; Rule is the parsed rule
// (with AND/OR/NOT conditions) when it is.
type RuleCheckResult struct {
	OK         bool          `json:"ok"`
	Rule       *profile.Rule `json:"rule,omitempty"`
	Error      string        `json:"error,omitempty"`
	Suggestion string        `json:"suggestion,omitempty"`
}

// RuleUpdate is POST /v1/rules/update: replace the rule at Index in place.
// The final MATCH rule can only become another MATCH rule.
type RuleUpdate struct {
	Index  int    `json:"index"`
	Rule   string `json:"rule"`
	DryRun bool   `json:"dry_run,omitempty"`
}

// RuleAdd is POST /v1/rules/add. Existing conditions update in place.
// A new condition defaults to before MATCH; explicit 0 inserts after devices.
type RuleAdd struct {
	Rule     string `json:"rule"`
	Position int    `json:"position"`
	DryRun   bool   `json:"dry_run,omitempty"`
	// Temporary rules go before the person's rules (after device rules);
	// Position does not apply.
	Temporary
	// Ignored names request fields the daemon does not know; the reply
	// warns about them. Not sent by clients.
	Ignored []string `json:"-"`
}

// RuleRemove is POST /v1/rules/remove: by exact line or by index.
type RuleRemove struct {
	Rule   string `json:"rule,omitempty"`
	Index  *int   `json:"index,omitempty"`
	DryRun bool   `json:"dry_run,omitempty"`
}

// ExplainRequest is POST /v1/route/explain.
type ExplainRequest struct {
	route.Request
	// Resolve looks the host up with the system resolver for IP rules.
	Resolve bool `json:"resolve,omitempty"`
	Verbose bool `json:"verbose,omitempty"`
}

// DNSQuery is POST /v1/dns/query.
type DNSQuery struct {
	Name string `json:"name"`
	// Type is the query type: A (default), AAAA, or another DNS type.
	Type string `json:"type,omitempty"`
}

// DNSQueryResult says which DNS server Linker uses for a name and, while
// the core runs, what it answers.
type DNSQueryResult struct {
	route.DNSExplanation
	// Live: the running core answered the query (Rcode, Answers).
	Live    bool             `json:"live"`
	Rcode   string           `json:"rcode,omitempty"`
	Answers []core.DNSRecord `json:"answers,omitempty"`
	// LiveError says why the core could not be asked.
	LiveError string `json:"live_error,omitempty"`
}

// SystemProxyRequest is POST /v1/system-proxy.
type SystemProxyRequest struct {
	Enabled bool `json:"enabled"`
	DryRun  bool `json:"dry_run,omitempty"`
}

// ClashImport is POST /v1/profile/import-clash: replace the profile with a
// converted Clash config.
type ClashImport struct {
	YAML   string `json:"yaml"`
	DryRun bool   `json:"dry_run,omitempty"`
	// Override names settings of this computer (profile.LocalKeys: mode,
	// test_url, dns.direct, dns.hosts, dns.policy) to take from the config.
	// Others are kept; see Settings in the result.
	Override []string `json:"override,omitempty"`
}

// ClashImportResult reports a Clash conversion.
type ClashImportResult struct {
	Change
	Proxies int                     `json:"proxies"`
	Groups  int                     `json:"groups"`
	Rules   int                     `json:"rules"`
	Dropped []profile.ImportWarning `json:"dropped,omitempty"`
	// ProxyNames and GroupNames are what the config brings in.
	ProxyNames []string `json:"proxy_names,omitempty"`
	GroupNames []string `json:"group_names,omitempty"`
	// Replaces is what the import takes the place of in the current
	// profile: its nodes, groups and rules. Subscriptions and the settings
	// of this computer (mode, listen, LAN, enhanced mode, test URL, DNS,
	// nicknames, network policies) are kept.
	Replaces ClashReplaced `json:"replaces"`
	// Settings are settings of this computer the config sets differently.
	// They are kept unless named in the request's Override (Overridden).
	Settings []profile.LocalSetting `json:"settings,omitempty"`
	// SubscriptionsJoin are kept subscriptions no imported group used:
	// their lines join MainGroup so they stay selectable.
	SubscriptionsJoin []string `json:"subscriptions_join,omitempty"`
	MainGroup         string   `json:"main_group,omitempty"`
	// SubscriptionsAdded are the config's proxy-providers (with an http or
	// https URL), added as subscriptions under these names: Linker fetches
	// them right after the import. A provider whose URL is already a
	// subscription's uses that subscription instead.
	SubscriptionsAdded []string `json:"subscriptions_added,omitempty"`
	// InSubscription are the config's lines a subscription of the profile
	// already serves (every field but the name, and the chain, the same):
	// not copied into the profile; what named them names the
	// subscription's line (Twin). Proxies and ProxyNames leave them out.
	// Providers the import adds are fetched afterwards, so their lines are
	// not known here: `linker node duplicates` finds those.
	InSubscription []DuplicateLine `json:"in_subscription,omitempty"`
	// Overrides are the profile's overrides: the import keeps them and
	// applies them to the imported routing. Warnings say what of them
	// no longer matches (or no longer fits) the result.
	Overrides []KeptOverride `json:"overrides,omitempty"`
}

// KeptOverride is an override an import keeps.
type KeptOverride struct {
	Name    string `json:"name"`
	Scope   string `json:"scope"`
	Enabled bool   `json:"enabled"`
	// SwitchedOff: the override no longer fits the imported routing (a
	// rule naming a group that is gone, a group name the configuration
	// now has), so the import switched it off; Warnings say why. Its
	// operations are kept: fix and switch it on again.
	SwitchedOff bool     `json:"switched_off,omitempty"`
	Warnings    []string `json:"warnings,omitempty"`
}

// ClashReplaced counts the current profile's own nodes, groups and rules
// that a Clash import replaces.
type ClashReplaced struct {
	Proxies int `json:"proxies"`
	Groups  int `json:"groups"`
	Rules   int `json:"rules"`
}

// Performance is GET /v1/performance: what Linker's own processes use.
// Processes lists this one (role "linker": the app, or the daemon the
// CLI runs) and, while enhanced mode runs the core there, the Linker
// Helper (role "helper"). Memory is the sum of their memory.
//
// Alert says memory looks wrong: "high" (above MemoryHighLimit for half a
// minute) or "growing" (it kept rising over the last half hour with the
// core left alone); absent when nothing looks wrong. History, with
// ?history=true only, is the memory sampled every 10 seconds over the last
// hour, oldest first. CoreStarts are the latest core starts and restarts
// (at most 20), oldest first: how long each took is how long connections
// were cut.
type Performance struct {
	At         time.Time      `json:"at"`
	Memory     uint64         `json:"memory"`
	Processes  []ProcessStats `json:"processes"`
	Alert      *MemoryAlert   `json:"alert,omitempty"`
	History    []MemoryPoint  `json:"history,omitempty"`
	CoreStarts []CoreStart    `json:"core_starts"`
}

// MemoryHighLimit is the memory, all of Linker's processes together,
// above which the performance alert is "high".
const MemoryHighLimit = 1 << 30

// MemoryAlert is a performance alert: Kind "high" or "growing", since
// when, and for "growing" the memory at the start of the half hour it
// looked at (From).
type MemoryAlert struct {
	Kind  string    `json:"kind"`
	Since time.Time `json:"since"`
	From  uint64    `json:"from,omitempty"`
}

// MemoryPoint is Linker's memory at one time.
type MemoryPoint struct {
	At     time.Time `json:"at"`
	Memory uint64    `json:"memory"`
}

// CoreStart is one start of the proxy core: Reload when it replaced a
// running one (open connections ended), Enhanced when the Linker Helper
// runs it, Failed when it did not come up. TookMS is how long it took, in
// milliseconds.
type CoreStart struct {
	At       time.Time `json:"at"`
	TookMS   int64     `json:"took_ms"`
	Reload   bool      `json:"reload,omitempty"`
	Enhanced bool      `json:"enhanced,omitempty"`
	Failed   bool      `json:"failed,omitempty"`
}

// ProcessStats is one process. Memory is the OS's figure (the footprint
// Activity Monitor shows on macOS, the working set on Windows, the
// resident set on Linux; MemorySource "os"), or where the OS does not
// say, what the Go runtime holds ("go"). CPUPercent is the share of one
// processor used since the previous request a second or more before
// (above 100 when several were busy); absent on the first. Unreported: a
// helper too old to measure itself (only Role is set).
type ProcessStats struct {
	Role         string    `json:"role"`
	PID          int       `json:"pid,omitempty"`
	Memory       uint64    `json:"memory,omitempty"`
	MemorySource string    `json:"memory_source,omitempty"`
	GoMemory     uint64    `json:"go_memory,omitempty"`
	GoHeap       uint64    `json:"go_heap,omitempty"`
	Goroutines   int       `json:"goroutines,omitempty"`
	CPUPercent   *float64  `json:"cpu_percent,omitempty"`
	Started      time.Time `json:"started,omitzero"`
	Unreported   bool      `json:"unreported,omitempty"`
}

// Traffic is GET /v1/traffic.
type Traffic struct {
	Running     bool           `json:"running"`
	UpBPS       int64          `json:"up_bps"`
	DownBPS     int64          `json:"down_bps"`
	UpTotal     int64          `json:"up_total"`
	DownTotal   int64          `json:"down_total"`
	Connections int            `json:"connections"`
	History     []TrafficPoint `json:"history"` // one point a second, oldest first
}

// TrafficPoint is one second of traffic.
type TrafficPoint struct {
	Up   int64 `json:"up"`
	Down int64 `json:"down"`
}

// ConnectionList is GET /v1/connections.
type ConnectionList struct {
	Connections []core.Connection `json:"connections"`
}

// Request is one connection in the request history (GET /v1/requests):
// open ones (Active) and recently closed ones.
type Request struct {
	core.Connection
	// App is the display name of Process, e.g. "Google Chrome".
	App string `json:"app,omitempty"`
	// Via is where the connection went: direct, proxy or reject (from the
	// last hop of Chain).
	Via    string `json:"via,omitempty"`
	Active bool   `json:"active,omitempty"`
	// Layer is where the rule the connection matched comes from, as
	// route explain says it: "override:<name>" (an override's rule),
	// "module:<name>", a temporary rule's id; empty for the person's own
	// rules, the final rule, or when not known (the configuration
	// changed since).
	Layer string `json:"layer,omitempty"`
	// The rule reference is captured from the loaded core configuration,
	// never inferred by replaying a historical request against new rules.
	RuleIndex    *int   `json:"rule_index,omitempty"`
	RuleRevision string `json:"rule_revision,omitempty"`
	// UpBps and DownBps are an open connection's live speed in bytes per
	// second: the change in its byte counters between the daemon's
	// samples (every two seconds), smoothed over about three of them.
	// Absent for closed connections and before a first measurement.
	UpBps   int64 `json:"up_bps,omitempty"`
	DownBps int64 `json:"down_bps,omitempty"`
	// Count is how many requests this row stands for with collapse=true:
	// the same target, app, line and outcome one after another (this is
	// the newest). Absent for one.
	Count int `json:"count,omitempty"`
	// Why the connection failed, if it did, comes from core.Connection:
	// error (the node and the kind of failure) and error_code (ReasonConn*).
}

// Values of Request.Via.
const (
	ViaDirect = "direct"
	ViaProxy  = "proxy"
	ViaReject = "reject"
)

// RequestAppList is GET /v1/requests/apps: the request rows summed by
// app, fastest first (sort=total: most bytes first).
type RequestAppList struct {
	Apps []RequestApp `json:"apps"`
}

// RequestApp is one app's share of the request rows. App is its display
// name ("" when unknown); Process its path. Active counts its open
// connections and UpBps / DownBps their live speeds added up; Upload and
// Download are the bytes of all its rows (open, and the last closed
// connections the history keeps); Requests counts those rows.
type RequestApp struct {
	App      string `json:"app,omitempty"`
	Process  string `json:"process,omitempty"`
	Active   int    `json:"active"`
	UpBps    int64  `json:"up_bps"`
	DownBps  int64  `json:"down_bps"`
	Upload   int64  `json:"upload"`
	Download int64  `json:"download"`
	Requests int    `json:"requests"`
}

// RequestList is GET /v1/requests, newest first. Query parameters filter
// it: app (name or path, substring), host (substring), via (direct, proxy
// or reject), state (active, closed or failed), q (search: every word must
// appear in the host, address, app, rule or route; -word must not; "a
// phrase" is one word), collapse (true folds repeats next to each other
// into one row with Count) and limit (default 200, at most 1000). Total
// counts the rows before limit.
type RequestList struct {
	Requests []Request `json:"requests"`
	Total    int       `json:"total"`
}

// Usage is GET /v1/stats?days=N: bytes counted by the daemon per day
// (local time, the last N days, default 30) and per month (every month
// kept; days are kept for 90), oldest first.
type Usage struct {
	Days   []UsageDay `json:"days"`
	Months []UsageDay `json:"months"`
}

// UsageDay is one day (2006-01-02) or month (2006-01): totals, and the
// same bytes by app and by line (a node name, DIRECT or REJECT), largest
// first. Connections without a known program count under app "Other".
type UsageDay struct {
	Date    string      `json:"date"`
	Up      int64       `json:"up"`
	Down    int64       `json:"down"`
	Apps    []UsageItem `json:"apps"`
	Vias    []UsageItem `json:"vias"`
	Devices []UsageItem `json:"devices"`
}

// UsageSeries is GET /v1/stats/series: data used over time by app, line
// or device, for today (hourly), the last 7 or 30 days (daily). Items are
// the largest first, each with its own curve; the rest are one item
// "Other" (Other true), always last.
type UsageSeries struct {
	By    string `json:"by"`    // app, line or device
	Range string `json:"range"` // today, 7d or 30d
	// Buckets are local hours (2006-01-02T15) for today, dates otherwise.
	Buckets []string          `json:"buckets"`
	Total   []UsagePoint      `json:"total"` // per bucket
	Up      int64             `json:"up"`
	Down    int64             `json:"down"`
	Items   []UsageSeriesItem `json:"items"`
}

// UsagePoint is the bytes of one bucket.
type UsagePoint struct {
	Up   int64 `json:"up"`
	Down int64 `json:"down"`
}

// UsageSeriesItem is one app, line or device: its total and its curve
// (one point per bucket). Label is a device's name as the Devices page
// shows it.
type UsageSeriesItem struct {
	Name   string       `json:"name"`
	Label  string       `json:"label,omitempty"`
	Up     int64        `json:"up"`
	Down   int64        `json:"down"`
	Series []UsagePoint `json:"series"`
	Other  bool         `json:"other,omitempty"`
}

// UsageItem is the bytes one app or line moved.
type UsageItem struct {
	Name string `json:"name"`
	Up   int64  `json:"up"`
	Down int64  `json:"down"`
}

// Network is GET /v1/network: the network this computer is on, the
// network policies, and what the matching one sets on top of the person's
// own settings (it is never saved to the profile).
type Network struct {
	Network netinfo.Snapshot `json:"network"`
	Known   bool             `json:"known"` // the network has been read
	// Policy is the matching policy; Mode and Select are what it still
	// sets (a choice made by hand on this network removes it).
	Policy   string                  `json:"policy,omitempty"`
	Mode     string                  `json:"mode,omitempty"`
	Select   map[string]string       `json:"select,omitempty"`
	Policies []profile.NetworkPolicy `json:"policies"`
}

// NetworkPolicyRequest is POST /v1/network/policies: add or replace
// Policy (by name), or delete the policy named Remove. Here adds the
// current network's router (its MAC, else the gateway IP) to the match.
type NetworkPolicyRequest struct {
	Policy profile.NetworkPolicy `json:"policy"`
	Here   bool                  `json:"here,omitempty"`
	Remove string                `json:"remove,omitempty"`
	DryRun bool                  `json:"dry_run,omitempty"`
}

// CloseRequest is POST /v1/connections/close.
type CloseRequest struct {
	ID     string `json:"id,omitempty"`
	All    bool   `json:"all,omitempty"`
	DryRun bool   `json:"dry_run,omitempty"`
}

// Settings is GET/PUT /v1/settings: the everyday options, so a person
// never has to edit the profile YAML for them.
type Settings struct {
	// ProfileRevision is the revision from which the DNS lists were read.
	// Its presence also distinguishes daemons with revision-checked DNS edits.
	ProfileRevision      string `json:"profile_revision,omitempty"`
	TUNPreserveTailscale *bool  `json:"tun_preserve_tailscale,omitempty"`
	Listen               string `json:"listen"`
	AllowLAN             bool   `json:"allow_lan"`
	// LANUser and LANPassword: the username and password other devices
	// give on the proxy ports while AllowLAN is on (this computer gives
	// none). GET gives lan_user ("" when no password is asked) and
	// lan_password_set, never the password (GET /v1/lan?secrets=true has
	// it). PUT: lan_user left out keeps both (older clients); "" clears
	// them; a lan_password left out or "***" keeps the saved one.
	LANUser        *string `json:"lan_user,omitempty"`
	LANPassword    *string `json:"lan_password,omitempty"`
	LANPasswordSet bool    `json:"lan_password_set,omitempty"`
	BrowserListen  string  `json:"browser_listen"`
	// SOCKSListen and HTTPListen are the extra SOCKS-only and HTTP-only
	// ports ("" = off). GET always gives them; a PUT that leaves one out
	// (an older client) keeps it.
	SOCKSListen *string `json:"socks_listen,omitempty"`
	HTTPListen  *string `json:"http_listen,omitempty"`
	// IPv6, TUNStack, TUNMTU and TUNStrictRoute: GET gives the values in
	// force (ipv6 true, stack mixed, mtu 0 = the core's default, strict
	// route true when not set); a PUT that leaves one out keeps it.
	// IPv6AllowULA, with IPv6 off, lets non-public IPv6 (ULA fc00::/7,
	// link-local, loopback) resolve and follow the rules while public IPv6
	// stays filtered in DNS and refused by the routing rules; no effect
	// while IPv6 is on.
	IPv6           *bool   `json:"ipv6,omitempty"`
	IPv6AllowULA   *bool   `json:"ipv6_allow_ula,omitempty"`
	TUNStack       *string `json:"tun_stack,omitempty"`
	TUNMTU         *int    `json:"tun_mtu,omitempty"`
	TUNStrictRoute *bool   `json:"tun_strict_route,omitempty"`
	// FakeIPFilter: names that keep real answers while Fake IP is on
	// (Clash syntax). GET always gives it; a PUT without it keeps it.
	FakeIPFilter *[]string `json:"fake_ip_filter,omitempty"`
	TestURL      string    `json:"test_url"`
	DNSRemote    []string  `json:"dns_remote"`
	// DNSRemoteDetour is how the remote resolvers are reached: "proxy"
	// (the default) or "direct". An older daemon leaves it out: proxy.
	DNSRemoteDetour string   `json:"dns_remote_detour,omitempty"`
	DNSDirect       []string `json:"dns_direct"`
	// DNSHosts, DNSServers and DNSPolicy are dns.hosts, dns.servers and
	// dns.policy. On PUT, leaving a collection out keeps it; an empty one
	// clears it.
	DNSHosts   map[string]profile.HostValue `json:"dns_hosts"`
	DNSServers []profile.DNSServer          `json:"dns_servers,omitempty"`
	DNSPolicy  []profile.DNSPolicy          `json:"dns_policy"`
	// LaunchAtLogin is nil when unchanged (PUT) or unsupported (GET outside the app).
	LaunchAtLogin          *bool `json:"launch_at_login,omitempty"`
	LaunchAtLoginSupported bool  `json:"launch_at_login_supported"`
	// MenuBarSpeed shows the speed next to the menu-bar icon (macOS; on
	// Windows it is in the tray icon's tooltip either way). Like
	// LaunchAtLogin: nil when unchanged (PUT) or outside the app (GET).
	MenuBarSpeed *bool `json:"menu_bar_speed,omitempty"`
	// QuickLinksTrusted are the kinds of linker:// link (mode, select) that
	// run without asking. App only, like MenuBarSpeed: nil when unchanged
	// (PUT) or outside the app (GET).
	QuickLinksTrusted *[]string `json:"quick_links_trusted,omitempty"`
	// LaunchSilently: opened at login, the app starts in the tray (menu
	// bar) without its window (default true). LightweightWindow: closing
	// the window frees it (its web view), leaving the tray and the core;
	// opening it builds it again (default false). App only, like
	// MenuBarSpeed: nil when unchanged (PUT) or outside the app (GET).
	LaunchSilently    *bool `json:"launch_silently,omitempty"`
	LightweightWindow *bool `json:"lightweight_window,omitempty"`
	// HideDockIcon: on macOS, closing the app's window also hides its
	// Dock icon, leaving only the menu bar icon; showing the window
	// brings it back (default false). Only in the app on macOS: nil
	// when unchanged (PUT) or elsewhere (GET).
	HideDockIcon *bool `json:"hide_dock_icon,omitempty"`
	// UpdateReminders: Linker checks for new releases by itself and says
	// when one is out (default true). Off, only a check asked for looks
	// (GET /v1/update?force=1, the app's Check button) and nothing is
	// announced. A setting of this computer, not in the profile. Always in
	// GET; nil in a PUT keeps it.
	UpdateReminders *bool `json:"update_reminders,omitempty"`
	// LogLevel is the least important level the log keeps: trace, debug,
	// info (default), warn or error. Kept on this computer, not in the
	// profile. GET reports the level in force (LINKER_CORE_LOG wins).
	LogLevel string `json:"log_level,omitempty"`
	// Android is the profile's android section (Linker for Android's
	// per-app VPN). GET leaves it out when it is not set; a PUT without it
	// keeps it.
	Android *profile.Android `json:"android,omitempty"`
	// Accent is the UI's accent colour (one of Accents), a preference of
	// this computer kept in state.json. GET reports the one in force
	// (DefaultAccent until one is chosen; AccentChosen says whether one
	// was); on PUT, leaving it out keeps it.
	Accent       string `json:"accent,omitempty"`
	AccentChosen bool   `json:"accent_chosen,omitempty"`
	// HomeLayout is the UI's home page layout, a preference of this
	// computer kept in state.json like Accent. GET leaves it out while
	// nobody changed the home page (the UI shows its default); on PUT,
	// leaving it out keeps it. HomeLayoutReset (PUT and PATCH) forgets
	// it, back to the default.
	HomeLayout      *HomeLayout `json:"home_layout,omitempty"`
	HomeLayoutReset bool        `json:"home_layout_reset,omitempty"`
	DryRun          bool        `json:"dry_run,omitempty"`
}

// SettingsPatch is PATCH /v1/settings: only the fields given change, so
// two clients changing different settings do not undo each other (PUT
// /v1/settings replaces them all and stays for older clients). DNSHosts
// DNSServers and DNSPolicy replace those lists as a whole; an empty one clears it.
type SettingsPatch struct {
	// ProfileRevision protects read/modify/write DNS collection edits.
	ProfileRevision      string                        `json:"profile_revision,omitempty"`
	TUNPreserveTailscale *bool                         `json:"tun_preserve_tailscale,omitempty"`
	Listen               *string                       `json:"listen,omitempty"`
	AllowLAN             *bool                         `json:"allow_lan,omitempty"`
	LANUser              *string                       `json:"lan_user,omitempty"`     // "" clears the LAN password
	LANPassword          *string                       `json:"lan_password,omitempty"` // left out or ***: the saved one
	BrowserListen        *string                       `json:"browser_listen,omitempty"`
	SOCKSListen          *string                       `json:"socks_listen,omitempty"` // "" turns it off
	HTTPListen           *string                       `json:"http_listen,omitempty"`  // "" turns it off
	IPv6                 *bool                         `json:"ipv6,omitempty"`
	IPv6AllowULA         *bool                         `json:"ipv6_allow_ula,omitempty"`
	TUNStack             *string                       `json:"tun_stack,omitempty"` // system, gvisor or mixed
	TUNMTU               *int                          `json:"tun_mtu,omitempty"`   // 1280-9000; 0: the core's default
	TUNStrictRoute       *bool                         `json:"tun_strict_route,omitempty"`
	FakeIPFilter         *[]string                     `json:"fake_ip_filter,omitempty"` // replaces the list; [] clears it
	TestURL              *string                       `json:"test_url,omitempty"`
	DNSRemote            *[]string                     `json:"dns_remote,omitempty"`
	DNSRemoteDetour      *string                       `json:"dns_remote_detour,omitempty"` // proxy or direct
	DNSDirect            *[]string                     `json:"dns_direct,omitempty"`
	DNSHosts             *map[string]profile.HostValue `json:"dns_hosts,omitempty"`
	DNSServers           *[]profile.DNSServer          `json:"dns_servers,omitempty"`
	DNSPolicy            *[]profile.DNSPolicy          `json:"dns_policy,omitempty"`
	LaunchAtLogin        *bool                         `json:"launch_at_login,omitempty"`
	MenuBarSpeed         *bool                         `json:"menu_bar_speed,omitempty"`
	QuickLinksTrusted    *[]string                     `json:"quick_links_trusted,omitempty"`
	LaunchSilently       *bool                         `json:"launch_silently,omitempty"`
	LightweightWindow    *bool                         `json:"lightweight_window,omitempty"`
	HideDockIcon         *bool                         `json:"hide_dock_icon,omitempty"`
	UpdateReminders      *bool                         `json:"update_reminders,omitempty"`
	LogLevel             *string                       `json:"log_level,omitempty"`
	// Android replaces the android section as a whole; per_app "off" with
	// no apps removes it.
	Android *profile.Android `json:"android,omitempty"`
	// Accent is the UI's accent colour, one of Accents.
	Accent *string `json:"accent,omitempty"`
	// HomeLayout replaces the home page layout as a whole;
	// HomeLayoutReset forgets it (not both).
	HomeLayout      *HomeLayout `json:"home_layout,omitempty"`
	HomeLayoutReset bool        `json:"home_layout_reset,omitempty"`
	DryRun          bool        `json:"dry_run,omitempty"`
}

// DNSHostSet is POST /v1/dns/hosts/set: map one name (router.lan,
// *.dev.test, +.example.com) to IP addresses or to one domain, leaving
// the other entries as they are.
type DNSHostSet struct {
	Name      string            `json:"name"`
	Addresses profile.HostValue `json:"addresses"`
	DryRun    bool              `json:"dry_run,omitempty"`
}

// DNSHostRemove is POST /v1/dns/hosts/remove: drop one hosts entry.
type DNSHostRemove struct {
	Name   string `json:"name"`
	DryRun bool   `json:"dry_run,omitempty"`
}

// RuleMove is POST /v1/rules/move: move the rule at From to index To.
// The final MATCH rule cannot move, and nothing can move below it. Device
// rules stay first: they move among themselves, other rules below them.
type RuleMove struct {
	From   int  `json:"from"`
	To     int  `json:"to"`
	DryRun bool `json:"dry_run,omitempty"`
}

// WithHost returns a copy of the request for host.
func (r ExplainRequest) WithHost(host string) ExplainRequest {
	r.Host = host
	return r
}

// Site is a website the everyday check opens.
type Site struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	URL  string `json:"url"`
}

// SiteResult is POST /v1/check: whether a site opens through Linker.
type SiteResult struct {
	Site
	OK     bool   `json:"ok"`
	MS     int    `json:"ms,omitempty"`
	Status int    `json:"status,omitempty"`
	Error  string `json:"error,omitempty"`
	Via    string `json:"via,omitempty"` // node (or DIRECT) the rules send it to
}

// CheckRequest is POST /v1/check. Empty Sites checks the default list.
type CheckRequest struct {
	Sites []Site `json:"sites,omitempty"`
}

// AppInfo is one app that used the network recently. On Android, Name,
// Path and Match are the app's package name (org.telegram.messenger): the
// phone app shows its label and icon, and a PROCESS-NAME rule with a
// package name matches the app there.
type AppInfo struct {
	Name  string `json:"name"`  // display name, e.g. "Google Chrome"
	Path  string `json:"path"`  // executable path
	Match string `json:"match"` // value for a PROCESS-NAME rule
	// Matches are all its process names (helpers, a CLI of the same
	// name): a per-app choice needs a PROCESS-NAME rule for each.
	Matches  []string  `json:"matches,omitempty"`
	LastSeen time.Time `json:"last_seen"`
	LastHost string    `json:"last_host,omitempty"`
	Via      string    `json:"via,omitempty"`  // node or DIRECT it last used
	Rule     string    `json:"rule,omitempty"` // policy of its PROCESS-NAME rule, if any
	// Route is the app's choice in AppRoute terms: "follow", "auto",
	// "direct", "proxy", a country code, "node:<name>", "group:<name>"
	// (one of Status.RouteGroups), or "custom" for another policy.
	Route string `json:"route"`
	// Routes summarizes the app's open connections by where they go (last
	// hop: a node or DIRECT), busiest first.
	Routes []AppRoutes `json:"routes,omitempty"`
	// Gone: the app's rule names a line that is gone now (Route is still
	// node:<it>).
	Gone *GoneLine `json:"gone,omitempty"`
	// Background marks programs that are not apps people open (command-line
	// tools, system services); the app hides them unless asked.
	Background bool `json:"background,omitempty"`
	// Blocked: the app gets no network unless Linker carries its traffic
	// (GET /v1/appblock).
	Blocked bool `json:"blocked,omitempty"`
	// Self: this is Linker itself (it can't be blocked).
	Self bool `json:"self,omitempty"`
}

// AppRoutes is one destination of an app's open connections.
type AppRoutes struct {
	Via   string   `json:"via"`   // node or DIRECT
	Count int      `json:"count"` // open connections
	Hosts []string `json:"hosts"` // a few of their hosts
}

// AppList is GET /v1/apps.
type AppList struct {
	Apps []AppInfo `json:"apps"`
	// Magpie: Magpie (a gateway for AI accounts) runs on this computer, or
	// has a listener of its own.
	Magpie *Magpie `json:"magpie,omitempty"`
}

// Magpie is what it takes to give Magpie, which connects to every AI
// provider itself, a proxy port of its own: the listener named "magpie".
type Magpie struct {
	Running    bool              `json:"running"`               // seen on this computer now
	Listener   *profile.Listener `json:"listener,omitempty"`    // its listener (passwords ***), once added
	Proxy      string            `json:"proxy,omitempty"`       // the listener's address for Magpie's proxy setting
	FreeListen string            `json:"free_listen,omitempty"` // without one: a free address for it
}

// Region is where a node's traffic exits, measured through the node.
type Region struct {
	Country   string    `json:"country,omitempty"` // ISO 3166 code, e.g. "US"
	City      string    `json:"city,omitempty"`    // e.g. "Los Angeles" (when the probe knows it)
	Area      string    `json:"area,omitempty"`    // state or province, e.g. "California"
	Org       string    `json:"org,omitempty"`     // network operator, e.g. "AS906 DMIT"
	IP        string    `json:"ip,omitempty"`
	CheckedAt time.Time `json:"checked_at"`
	Error     string    `json:"error,omitempty"`
}

// Probe is a run of latency samples to one target.
type Probe struct {
	Target   string `json:"target,omitempty"`
	Samples  int    `json:"samples"`
	Lost     int    `json:"lost"`                // samples that failed or timed out
	AvgMS    int    `json:"avg_ms,omitempty"`    // mean of the successful samples
	JitterMS int    `json:"jitter_ms,omitempty"` // mean change between consecutive samples
	Bad      bool   `json:"bad"`                 // unstable by Linker's thresholds
}

// RouteCheckRequest is POST /v1/route/check: visit these sites (ids from
// GET /v1/route/check's sites; none: the usual ones) through Linker as it runs now.
type RouteCheckRequest struct {
	Sites []string `json:"sites,omitempty"`
}

// RouteCheck is the result of POST /v1/route/check (and GET, the last
// one): for each site, how a real visit through Linker's proxy port went,
// with the rule and the line the core used. It is this computer's own
// path through the proxy port: not other devices', not rules by app.
type RouteCheck struct {
	CheckedAt time.Time          `json:"checked_at,omitzero"`
	Mode      string             `json:"mode,omitempty"` // rule, global or direct, as it was
	Results   []RouteCheckResult `json:"results"`
	// Sites are every site the check knows, for choosing (id, name, host,
	// category).
	Sites []RouteCheckSite `json:"sites"`
}

// RouteCheckSite is one site of the fixed list.
type RouteCheckSite struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Host     string `json:"host"`
	Category string `json:"category"` // china, russia, iran, global or ai
	// Usual (in RouteCheck.Sites): a check visits it when no site is asked
	// for. A country's sites are usual when the rules send them directly.
	Usual bool `json:"usual,omitempty"`
}

// RouteCheckResult is how the visits to one site went.
type RouteCheckResult struct {
	RouteCheckSite
	// Reached: at least one try got an HTTP answer. Status is its code:
	// any code means reached (a 403 too); whether the service works there
	// is for service checks (POST /v1/unlock/check) to say.
	Reached bool `json:"reached"`
	Status  int  `json:"status,omitempty"`
	// LatencyMS is the median time to the answer's headers, of the tries
	// that got one.
	LatencyMS int `json:"latency_ms,omitempty"`
	Tries     int `json:"tries"`
	Failed    int `json:"failed,omitempty"`
	// Fail is why the last failed try failed: proxy (Linker's port did
	// not answer), connect, timeout, reset, tls or http; FailText says it
	// as the core did, when it did (no address, no secret).
	Fail     string `json:"fail,omitempty"`
	FailText string `json:"fail_text,omitempty"`
	// Rule is the profile rule the core matched for the connection (as
	// written; empty when the core used no rule of the profile, e.g. in
	// global mode), Layer where it comes from (as in GET /v1/requests).
	Rule  string `json:"rule,omitempty"`
	Layer string `json:"layer,omitempty"`
	// Chain is where the connection went, group first, then the line (or
	// DIRECT, REJECT), as the core reported it.
	Chain []string `json:"chain,omitempty"`
	// Predicted is the line route explain gives for the site offline,
	// PredictedRule its rule: set when it differs from the real one (Hint
	// differs), and when the core reported no connection to read the real
	// one from (Chain empty: a REJECT rule closes the connection before
	// the core tracks it).
	Predicted     string `json:"predicted,omitempty"`
	PredictedRule string `json:"predicted_rule,omitempty"`
	// PredictedUnsure: rules before it could not be evaluated offline
	// (route explain's uncertain), so the prediction may be wrong. Set
	// only with Chain empty: a difference is never hinted from a guess.
	PredictedUnsure bool `json:"predicted_unsure,omitempty"`
	// Hint is what looks wrong, as a hint: china_via_line,
	// russia_via_line, iran_via_line, blocked_direct or differs (the matched rule or the policy it names is not the
	// predicted one; another final line only through select groups, since
	// other group types pick per connection or site); empty for none.
	Hint string `json:"hint,omitempty"`
}

// Diagnosis is POST /v1/diagnose: is the slowness this computer's own
// connection (measured without the node: Wi-Fi, cable, router, broadband
// or mobile data together) or the node?
//
// Verdict is "ok", "local" (this computer's own network is unstable:
// switching nodes will not help), "line" (the local network is fine, the
// node is not), "offline" (no internet at all) or "off" (Linker is off;
// only the local network was checked).
type Diagnosis struct {
	Verdict   string    `json:"verdict"`
	Local     Probe     `json:"local"`
	Line      *Probe    `json:"line,omitempty"`
	Node      string    `json:"node,omitempty"`
	CheckedAt time.Time `json:"checked_at"`
}

// Event is one routing decision Linker made, with its reason: a speed
// pick, a line switch, an app's route, a reload. GET /v1/events lists the
// latest, newest last.
type Event struct {
	Time time.Time `json:"time"`
	// Kind is start, stop, reload, select, route, speed or close.
	Kind string `json:"kind"`
	Text string `json:"text"`
	// Code and Args say what the event is, for events worth telling people
	// about (Events); notifications are made from them.
	Code string            `json:"code,omitempty"`
	Args map[string]string `json:"args,omitempty"`
}

// EventList is GET /v1/events.
type EventList struct {
	Events []Event `json:"events"`
}

// Speed is one node's measured download speed.
type Speed struct {
	BPS       int64     `json:"bps,omitempty"` // bytes per second
	MS        int       `json:"ms,omitempty"`  // latency when it was picked as a candidate
	CheckedAt time.Time `json:"checked_at"`
	Error     string    `json:"error,omitempty"`
}

// SpeedPick is POST /v1/speed (measure now) and GET /v1/speed (last
// results): which node each speed-picked group uses, and the speeds.
type SpeedPick struct {
	Groups map[string]string `json:"groups"`
	Speeds map[string]Speed  `json:"speeds"`
	// DryRun: groups are the lines each group would take; none moved.
	DryRun bool `json:"dry_run,omitempty"`
}

// Nickname is POST /v1/nodes/nickname. An empty Nickname removes it.
type Nickname struct {
	Name     string `json:"name"`
	Nickname string `json:"nickname"`
	DryRun   bool   `json:"dry_run,omitempty"`
}

// Via is POST /v1/nodes/via: the node or group a node connects through
// (a proxy chain). An empty Via removes it, so the node connects directly.
type Via struct {
	Name   string `json:"name"`
	Via    string `json:"via"`
	DryRun bool   `json:"dry_run,omitempty"`
}

// AppRoute is POST /v1/apps/route: how one app's traffic goes.
//
// Via is "follow" (no per-app rule: the mode and rules decide), "auto"
// (fastest of all nodes), "direct", "proxy" (the main group, i.e. the
// location picked on the home page), a country code such as "US"
// (fastest node that exits there), one node: "node:<name>" or its name,
// or one of the person's policy groups: "group:<name>", which the app's
// rules then name directly (no "App: <name>" group).
type AppRoute struct {
	// Name is the app as GET /v1/apps names it, e.g. "ChatGPT".
	Name string `json:"name"`
	// Matches overrides the process names to route; by default every
	// process name Linker has seen for the app (or Name itself).
	Matches []string `json:"matches,omitempty"`
	Via     string   `json:"via"`
	DryRun  bool     `json:"dry_run,omitempty"`
	Temporary
}

// Temporary makes a route or rule temporary: For is how long (90m, 2h,
// 1d; 1 minute to 7 days), or Until when it ends (RFC 3339). It is laid
// over the profile without changing it, and undone by itself
// (GET /v1/temporary).
type Temporary struct {
	For   string `json:"for,omitempty"`
	Until string `json:"until,omitempty"`
}

// Wanted says whether a duration or an end was given.
func (t Temporary) Wanted() bool { return t.For != "" || t.Until != "" }

// LocateRequest is POST /v1/regions/locate. Empty Names measures every node.
type LocateRequest struct {
	Names []string `json:"names,omitempty"`
	Force bool     `json:"force,omitempty"`
}

// Sites is GET /v1/sites: how kinds of sites, single sites and rule lists
// are routed, in plain terms. Every entry is backed by rule lines (see GET
// /v1/rules), so the advanced rule list shows the same thing.
type Sites struct {
	// Categories are Linker's built-in kinds of sites (AI tools, streaming,
	// ...), each backed by community-maintained lists that update by
	// themselves.
	Categories []SiteCategory `json:"categories"`
	// Sites are the user's own sites: DOMAIN-SUFFIX and DOMAIN rules.
	Sites []SiteRule `json:"sites"`
	// Lists are subscribed rule lists (RULE-SET rules).
	Lists []RuleListInfo `json:"lists"`
	// Final is where every other site goes (the MATCH rule).
	Final SiteRoute `json:"final"`
}

// SiteRoute says where traffic goes. Route is off (no rule: the rules
// below decide), proxy (the home page choice), auto, a country code,
// node:<name>, group:<name> (one of the person's policy groups), direct,
// reject or custom (rules Linker did not write, or that disagree); Policy
// is the group or node the rule names.
type SiteRoute struct {
	Route  string `json:"route"`
	Policy string `json:"policy,omitempty"`
	// OverriddenBy is the enabled module whose rules decide this instead
	// (they come before the person's rules).
	OverriddenBy string `json:"overridden_by,omitempty"`
	// Gone: Policy is a line that is gone now (Route is still node:<it>).
	Gone *GoneLine `json:"gone,omitempty"`
}

// SiteCategory is one built-in kind of site.
type SiteCategory struct {
	ID string `json:"id"`
	// Rules are the rule lines the category writes, without policy, e.g.
	// GEOSITE,category-ai-!cn.
	Rules []string `json:"rules"`
	SiteRoute
}

// SiteRule is one site the user routed.
type SiteRule struct {
	Domain string `json:"domain"`
	// Exact is a DOMAIN rule (only this name); otherwise subdomains match too.
	Exact bool `json:"exact,omitempty"`
	SiteRoute
}

// RuleListInfo is one subscribed rule list.
type RuleListInfo struct {
	Name     string `json:"name"`
	URL      string `json:"url"`
	Format   string `json:"format,omitempty"`
	Interval string `json:"interval,omitempty"`
	// Kind is what the list was: surge, domains, clash, sing-box, sing-box binary.
	Kind      string    `json:"kind,omitempty"`
	Rules     int       `json:"rules,omitempty"`
	Skipped   int       `json:"skipped,omitempty"`
	UpdatedAt time.Time `json:"updated_at,omitempty"`
	Error     string    `json:"error,omitempty"`
	SiteRoute
}

// SiteRouteRequest is POST /v1/sites/route: set how a category, a site, a
// rule list or everything else goes. Exactly one of Category, Domain, List
// or Final. Via is off (remove the rule; not for Final), proxy, auto, a
// country code, node:<name>, direct or reject.
type SiteRouteRequest struct {
	Category string `json:"category,omitempty"`
	// Domain is a site such as openai.com, or a pasted URL.
	Domain string `json:"domain,omitempty"`
	// Exact routes only this exact name, not its subdomains.
	Exact  bool   `json:"exact,omitempty"`
	List   string `json:"list,omitempty"`
	Final  bool   `json:"final,omitempty"`
	Via    string `json:"via"`
	DryRun bool   `json:"dry_run,omitempty"`
	Temporary
}

// RuleListAdd is POST /v1/rulelists: subscribe to a rule list. Linker
// downloads it first and refuses lists it cannot read.
type RuleListAdd struct {
	// Name defaults to one taken from the URL.
	Name string `json:"name,omitempty"`
	URL  string `json:"url"`
	// Via is where matching traffic goes (default proxy).
	Via      string `json:"via,omitempty"`
	Interval string `json:"interval,omitempty"`
	DryRun   bool   `json:"dry_run,omitempty"`
}

// RuleListUpdateResult is one list's result from POST /v1/rulelists/update.
type RuleListUpdateResult struct {
	Name    string `json:"name"`
	Kind    string `json:"kind,omitempty"`
	Rules   int    `json:"rules,omitempty"`
	Skipped int    `json:"skipped,omitempty"`
	Changed bool   `json:"changed,omitempty"`
	Error   string `json:"error,omitempty"`
}

// TUNRequest is POST /v1/tun: turn enhanced mode on or off.
type TUNRequest struct {
	Enabled bool `json:"enabled"`
	DryRun  bool `json:"dry_run,omitempty"`
}

// NetworkAudit is GET /v1/net/audit. Redacted by default; observations only.
// NetworkAudit includes DNS ownership entries with an optional restored_dns
// value, distinguishing automatic restoration from the original raw setting.
type NetworkAudit = netaudit.Report

// UpdateInfo is GET /v1/update: is a newer Linker released?
type UpdateInfo struct {
	Current string `json:"current"`
	// Disabled says why this build does not update itself (a preview or
	// development build); the rest is empty then.
	Disabled  string    `json:"disabled,omitempty"`
	Latest    string    `json:"latest,omitempty"`
	Newer     bool      `json:"newer"`
	Notes     string    `json:"notes,omitempty"` // the release notes (Markdown)
	URL       string    `json:"url,omitempty"`   // the release page
	Published time.Time `json:"published,omitempty"`
	// Asset is the file this computer would install, if the release has one.
	Asset     string    `json:"asset,omitempty"`
	CheckedAt time.Time `json:"checked_at,omitempty"`
	Error     string    `json:"error,omitempty"`
	// ErrorKind is rate_limited, unreachable or failed for a failed
	// release check. Absent when the API or its manifest fallback works.
	ErrorKind string `json:"error_kind,omitempty"`
	// Downloaded: the asset is downloaded and verified, ready to install.
	Downloaded bool `json:"downloaded,omitempty"`
	// CanInstall: this Linker can install it itself (the desktop app).
	CanInstall bool `json:"can_install,omitempty"`
	// Downloading: a download is under way; Progress says how far.
	Downloading bool            `json:"downloading,omitempty"`
	Progress    *UpdateProgress `json:"progress,omitempty"`
	// DownloadError is why the last download failed (English), and
	// DownloadErrorCode its reason code (ReasonUpdate*). A cancelled
	// download is not a failure.
	DownloadError     string `json:"download_error,omitempty"`
	DownloadErrorCode string `json:"download_error_code,omitempty"`
	// Reminders: Linker looks for new releases by itself and says when one
	// is out (settings update_reminders, on by default). Off, only a check
	// asked for (force) looks; the app shows no new-version card.
	Reminders bool `json:"reminders"`
	// Dismissed is the release the person chose not to be reminded of
	// (POST /v1/update/dismiss); the app's card stays away for it.
	Dismissed string `json:"dismissed,omitempty"`
}

// UpdateDismiss is POST /v1/update/dismiss: do not remind of Version (a
// later release reminds again); empty clears it.
type UpdateDismiss struct {
	Version string `json:"version"`
	DryRun  bool   `json:"dry_run,omitempty"`
}

// LineSource is a source of lines: the lines added by hand (id "profile")
// or a subscription (id "subscription:<name>", Name its name). Enabled
// says whether its lines are in the main group and its automatic group.
type LineSource struct {
	ID      string `json:"id"`
	Name    string `json:"name,omitempty"`
	Lines   int    `json:"lines"`
	Enabled bool   `json:"enabled"`
}

// LinesFromRequest is POST /v1/lines/from. Without Enabled (the original
// form): use only the lines of Source ("profile", "subscription:<name>")
// in the main group and its automatic group; empty (or "all") for every
// line. With Enabled: turn that one source's lines on or off and leave
// the other sources as they are (Source must name a source; turning off
// the last source in use is refused).
type LinesFromRequest struct {
	Source  string `json:"source"`
	Enabled *bool  `json:"enabled,omitempty"`
	DryRun  bool   `json:"dry_run,omitempty"`
}

// UpdateProgress is how much of an update is downloaded, in bytes; Total
// is 0 when the server does not say.
type UpdateProgress struct {
	Done  int64 `json:"done"`
	Total int64 `json:"total"`
}

// LAN describes proxy sharing, independently of enhanced mode. Addresses
// are candidate LAN interfaces, not a promise that a firewall permits access.
type LAN struct {
	AllowLAN  bool         `json:"allow_lan"`
	Running   bool         `json:"running"`
	Listen    string       `json:"listen"`
	Port      int          `json:"port"`
	Addresses []LANAddress `json:"addresses"`
	// Auth is the username and password devices on the network give
	// (lan_auth); absent when none is asked. The password is *** unless
	// GET /v1/lan?secrets=true, and "" when it is missing (a restored
	// public backup): then devices cannot connect until it is set.
	Auth *LANAuth `json:"auth,omitempty"`
	// Gateway is router mode (profile gateway), present where it can run
	// (Linux as root: a router) or where the profile turns it on.
	Gateway *GatewayStatus `json:"gateway,omitempty"`
	// DesktopGateway is the desktop gateway: LAN devices whose gateway
	// and DNS are this computer go through enhanced mode. Absent on phones.
	DesktopGateway *DesktopGateway `json:"desktop_gateway,omitempty"`
}

// LANAuth is the LAN password's username and password (LAN.Auth).
type LANAuth struct {
	Username    string `json:"username"`
	Password    string `json:"password"`
	PasswordSet bool   `json:"password_set"`
}

// GatewayPowerHold separates the saved preference from its live OS lease.
type GatewayPowerHold struct {
	Supported bool   `json:"supported"`
	Enabled   bool   `json:"enabled"`
	Held      bool   `json:"held"`
	Reason    string `json:"reason,omitempty"`
	Detail    string `json:"detail,omitempty"`
}
type GatewayPowerSet struct {
	KeepAwake    *bool `json:"keep_awake,omitempty"`
	KeepLidAwake *bool `json:"keep_lid_awake,omitempty"`
	DryRun       bool  `json:"dry_run,omitempty"`
}

// DesktopGateway is the state of the desktop gateway (setting
// lan_gateway, kept on this computer).
type DesktopGateway struct {
	KeepAwake    *GatewayPowerHold `json:"keep_awake,omitempty"`
	KeepLidAwake *GatewayPowerHold `json:"keep_lid_awake,omitempty"`
	Supported    bool              `json:"supported"`
	// Enabled is the setting; Active says devices are served now.
	Enabled bool `json:"enabled"`
	Active  bool `json:"active"`
	// Reason says why it is not active (ReasonLANGateway*), Detail more.
	Reason string `json:"reason,omitempty"`
	Detail string `json:"detail,omitempty"`
	// Interface and Addresses: where devices point their gateway and DNS
	// (this computer's private IPv4 addresses on its network), with the
	// subnet mask they keep.
	Interface string                  `json:"interface,omitempty"`
	Addresses []DesktopGatewayAddress `json:"addresses,omitempty"`
	// DNS: the core answers DNS on port 53 of those addresses. When port
	// 53 is taken, DNSError says by what, and devices' DNS still works
	// through this computer to any server.
	DNS      bool   `json:"dns"`
	DNSError string `json:"dns_error,omitempty"`
}

// DesktopGateway.Reason values: why the desktop gateway is not active.
const (
	LANGatewayOff           = "off"               // the setting is off
	LANGatewayUnsupported   = "unsupported"       // not on this system (phones)
	LANGatewayNeedsTUN      = "needs_tun"         // enhanced mode is off
	LANGatewayRouterMode    = "router_mode"       // router mode (profile gateway) is on
	LANGatewayOffline       = "offline"           // no network
	LANGatewayPublic        = "public_network"    // this computer has a public address: forwarding stays off
	LANGatewayNoAddress     = "no_lan_address"    // no private IPv4 address on the network
	LANGatewayStopped       = "core_stopped"      // Linker is not on
	LANGatewayHelperOld     = "helper_outdated"   // the Linker Helper cannot turn forwarding on: update it
	LANGatewayForwardFailed = "forwarding_failed" // the system refused; detail says why
)

// DesktopGatewayAddress is an address devices use as gateway and DNS.
type DesktopGatewayAddress struct {
	IP      string `json:"ip"`
	Netmask string `json:"netmask"`
	Prefix  int    `json:"prefix"`
}

// DesktopGatewaySet is POST /v1/lan/gateway.
type DesktopGatewaySet struct {
	Enabled bool `json:"enabled"`
	DryRun  bool `json:"dry_run,omitempty"`
}

// GatewayStatus is router mode: Linker captures the traffic of every
// device on Interfaces.
type GatewayStatus struct {
	Supported  bool     `json:"supported"`
	Enabled    bool     `json:"enabled"`
	Interfaces []string `json:"interfaces"`
	DNSListen  string   `json:"dns_listen"`
	// LANDNS: the LAN's DNS server forwards to Linker (OpenWrt: option
	// lan_dns in /etc/config/linker).
	LANDNS bool `json:"lan_dns"`
}

// GatewaySet is POST /v1/gateway: turn router mode on or off. On keeps
// the profile's interfaces (default br-lan) unless Interfaces is given.
type GatewaySet struct {
	Enabled    bool     `json:"enabled"`
	Interfaces []string `json:"interfaces,omitempty"`
	DryRun     bool     `json:"dry_run,omitempty"`
}
type LANAddress struct {
	IP        string `json:"ip"`
	Interface string `json:"interface"`
}

// DeviceList combines request history and the retained usage device dimension.
type DeviceList struct {
	Devices []Device `json:"devices"`
	Days    int      `json:"days"`
}
type DeviceAddressRule struct {
	IP     string    `json:"ip"`
	Policy string    `json:"policy"`
	Route  string    `json:"route"`
	Gone   *GoneLine `json:"gone,omitempty"`
}
type Device struct {
	AddressRules []DeviceAddressRule `json:"address_rules,omitempty"`
	Gone         *GoneLine           `json:"gone,omitempty"`
	AddressRule  string              `json:"address_rule,omitempty"` // current exact IP rule deciding this MAC row
	ID           string              `json:"id,omitempty"`
	Addresses    []string            `json:"addresses,omitempty"`
	CustomName   bool                `json:"custom_name,omitempty"`
	Legacy       bool                `json:"legacy,omitempty"`
	BindMAC      string              `json:"bind_mac,omitempty"`
	IP           string              `json:"ip"`
	Name         string              `json:"name,omitempty"`
	Up           int64               `json:"up"`
	Down         int64               `json:"down"`
	Active       int                 `json:"active"`
	LastSeen     time.Time           `json:"last_seen,omitzero"`
	Recent       []Request           `json:"recent"` // at most five; same window as /v1/requests
	Route        string              `json:"route"`
	Policy       string              `json:"policy,omitempty"`
	// MAC identifies a device using passive neighbor evidence captured by
	// the core, or an explicitly saved MAC target. IP-only history stays separate.
	MAC string `json:"mac,omitempty"`
	// Source is "lan" or "tailnet": a peer of the built-in tailnet is
	// listed whether or not it ever sent traffic through this computer.
	// It is always set; older clients ignore it.
	Source string `json:"source"`
	// Tailnet is set for a tailnet peer: whether it is online, whether it
	// was seen using this computer (the route only takes effect then), and
	// every address it has (the row is keyed by its first IPv4 address).
	Tailnet *DeviceTailnet `json:"tailnet,omitempty"`
}

// DeviceTailnet is the tailnet side of a Device.
type DeviceTailnet struct {
	Online          bool     `json:"online"`
	UsesThisMachine bool     `json:"uses_this_machine"`
	Addresses       []string `json:"addresses"`
}

// DeviceRoute chooses SRC-MAC when known, otherwise an exact SRC-IP-CIDR.
// Bind explicitly converts an existing IP rule; broader rules are preserved.
type DeviceRoute struct {
	MAC    string `json:"mac,omitempty"`
	Bind   bool   `json:"bind,omitempty"` // explicit conversion of an existing exact IP rule
	IP     string `json:"ip"`
	Via    string `json:"via"` // follow, proxy, auto, direct, reject, country, node:<name>
	DryRun bool   `json:"dry_run,omitempty"`
}

type DeviceName struct {
	IP     string `json:"ip,omitempty"`
	MAC    string `json:"mac,omitempty"`
	Name   string `json:"name"`
	DryRun bool   `json:"dry_run,omitempty"`
}

// BackupExportRequest defaults to an export without credentials or URLs.
// BackupID selects a local recovery point; empty exports current configuration.
// Passphrase (write-only, at least 8 characters) encrypts the file, or
// UseSavedPassphrase encrypts it with the saved backup passphrase (the
// one WebDAV uploads use): scrypt and AES-256-GCM, a .linker-backup.enc.
type BackupExportRequest struct {
	IncludeSecrets     bool   `json:"include_secrets,omitempty"`
	BackupID           string `json:"backup_id,omitempty"`
	Passphrase         string `json:"passphrase,omitempty"`
	UseSavedPassphrase bool   `json:"use_saved_passphrase,omitempty"`
}
type BackupExport struct {
	Data            string `json:"data"`
	Filename        string `json:"filename"`
	IncludesSecrets bool   `json:"includes_secrets"`
	// Encrypted: Data is an encrypted backup (format
	// linker-backup-encrypted), opened with the passphrase on restore.
	Encrypted bool `json:"encrypted,omitempty"`
}

// Checkpoint is POST /v1/profile/checkpoint: save a recovery point of
// the current configuration now, before a change that may need undoing.
// Linker keeps the latest ten; Reason is shown in the list.
type Checkpoint struct {
	Reason string `json:"reason,omitempty"`
	// ChangeCode and ChangeArgs say which change comes next, as a summary
	// code with its values, so the list can say it in the app's language.
	// Reason still says it in English. An unknown code is ignored.
	ChangeCode string            `json:"change_code,omitempty"`
	ChangeArgs map[string]string `json:"change_args,omitempty"`
}

type BackupList struct {
	Backups []backup.Info `json:"backups"`
	// Unreadable are the IDs of backup files that could not be read
	// (damaged or not Linker's): left out of Backups, never removed.
	Unreadable []string `json:"unreadable,omitempty"`
}
type RestorePreviewRequest struct {
	Data     string `json:"data,omitempty"`
	BackupID string `json:"backup_id,omitempty"`
	// ExpectRevision, when set, refuses the preview (conflict) unless the
	// profile is still at this revision: an Undo of one change must not
	// also throw away the changes made after it.
	ExpectRevision string `json:"expect_revision,omitempty"`
	// ExpectBase also binds group choices and modules, as used by rule Undo.
	ExpectBase string `json:"expect_base,omitempty"`
	// WebDAVFile is a backup in the WebDAV folder (GET
	// /v1/backups/webdav/files). Passphrase opens an encrypted backup
	// (Data or WebDAVFile), else the saved passphrase does. Write-only.
	WebDAVFile string `json:"webdav_file,omitempty"`
	Passphrase string `json:"passphrase,omitempty"`
}
type BackupMessage struct {
	Code   string            `json:"code"`
	Params map[string]string `json:"params,omitempty"`
}
type RestorePreview struct {
	IssueDetails    []BackupMessage     `json:"issue_details"`
	WarningDetails  []BackupMessage     `json:"warning_details"`
	IncludesSecrets bool                `json:"includes_secrets"`
	PreviewID       string              `json:"preview_id"`
	BaseRevision    string              `json:"base_revision"`
	ExpiresAt       time.Time           `json:"expires_at"`
	Changes         []backup.Difference `json:"changes"`
	Issues          []string            `json:"issues"`
	Warnings        []string            `json:"warnings"`
	CanApply        bool                `json:"can_apply"`
}
type RestoreRequest struct {
	PreviewID string `json:"preview_id"`
	DryRun    bool   `json:"dry_run,omitempty"`
}
type RestoreResult struct {
	WarningDetails []BackupMessage `json:"warning_details"`
	Change
	BackupID    string `json:"backup_id,omitempty"`
	ReloadError string `json:"reload_error,omitempty"`
}

// SurgeImport replaces routing configuration from a Surge .conf document.
type SurgeImport struct {
	Conf   string `json:"conf"`
	DryRun bool   `json:"dry_run,omitempty"`
	// Override names settings of this computer (profile.LocalKeys: mode,
	// test_url, dns.direct, dns.hosts, dns.policy) to take from the config.
	// Others are kept; see Settings in the result.
	Override []string `json:"override,omitempty"`
}
type SurgeImportResult = ClashImportResult

// ProfileDetection contains metadata only, never source paths or node content.
type ProfileDetection struct {
	Profiles []migration.Candidate `json:"profiles"`
}

type ProfileMigration struct {
	ID        string `json:"id"`
	DryRun    bool   `json:"dry_run,omitempty"`
	PreviewID string `json:"preview_id,omitempty"`
	// Override names settings of this computer (profile.LocalKeys: mode,
	// test_url, dns.direct, dns.hosts, dns.policy) to take from the config.
	// Others are kept; see Settings in the result.
	Override []string `json:"override,omitempty"`
}

type ProfileMigrationResult struct {
	ClashImportResult
	Source    migration.Candidate `json:"source"`
	PreviewID string              `json:"preview_id,omitempty"`
	ExpiresAt time.Time           `json:"expires_at,omitempty"`
}

// TempRule is a temporary rule (GET /v1/temporary): routes laid over the
// profile until Expires. Code, Args and Text say what it does, as the
// Change that made it did; Subject is what it is about (site:<domain>,
// category:<id>, list:<name>, app:<name> or rule:<match>).
type TempRule struct {
	ID      string            `json:"id"`
	Subject string            `json:"subject"`
	Code    string            `json:"code"`
	Args    map[string]string `json:"args,omitempty"`
	Text    string            `json:"text"`
	Via     string            `json:"via"`
	Rules   []string          `json:"rules"`
	Created time.Time         `json:"created"`
	Expires time.Time         `json:"expires"`
	// SwitchesLive: when it ends, its sites switch to where they went
	// before (Fallback) without restarting other connections; otherwise
	// the core reloads.
	SwitchesLive bool   `json:"switches_live"`
	Fallback     string `json:"fallback,omitempty"`
}

// TempRules is GET /v1/temporary, the soonest to end first.
type TempRules struct {
	Rules []TempRule `json:"rules"`
}

// TempChange is POST /v1/temporary/extend (with For or Until: the new
// end) and POST /v1/temporary/remove (ends it now).
type TempChange struct {
	ID     string `json:"id"`
	DryRun bool   `json:"dry_run,omitempty"`
	Temporary
}

// LogEntry is one line of GET /v1/logs: numbered (the cursor for since),
// with its level and source (core or linker). Secrets are masked.
type LogEntry struct {
	ID     int64     `json:"id"`
	Time   time.Time `json:"time"`
	Level  string    `json:"level"`
	Source string    `json:"source"`
	Text   string    `json:"text"`
}

// LogQuery is what GET /v1/logs takes: lines after Since at Level or
// above, from Source (core, linker or both), containing Q, the latest
// Limit of them (default 200, at most 2000).
type LogQuery struct {
	Since  int64  `json:"since,omitempty"`
	Level  string `json:"level,omitempty"`
	Source string `json:"source,omitempty"`
	Q      string `json:"q,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

// LogList is GET /v1/logs: the lines oldest first, the cursor to pass as
// since next time, and the level the buffer keeps now.
type LogList struct {
	Logs  []LogEntry `json:"logs"`
	Next  int64      `json:"next"`
	Level string     `json:"level"`
	// Boot is new each time the daemon starts: lines are numbered from 1
	// again, so a reader with a different boot starts over from since=0.
	Boot string `json:"boot"`
}

// Status.Capture values.
const (
	CaptureTUN         = "tun"
	CaptureSystemProxy = "system_proxy"
	CaptureNone        = "none"
)

// DirectDNS is Status.DirectDNS.
type DirectDNS struct {
	// Failing: the network's DNS server missed its last few lookups, so
	// the fallback servers answer (Fallbacks) since Since.
	Failing         bool      `json:"failing,omitempty"`
	Since           time.Time `json:"since,omitzero"`
	Fallbacks       []string  `json:"fallbacks"`
	FallbackAnswers int64     `json:"fallback_answers,omitempty"`
}
