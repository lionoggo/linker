// Package core defines the proxy-core abstraction Linker drives. The
// sing-box implementation lives in core/singbox; other cores (mihomo,
// Xray) can be added behind the same interface.
package core

import (
	"context"
	"errors"
	"time"
)

// ErrNotRunning is returned by operations that need a running core.
var ErrNotRunning = errors.New("core is not running")

// NamedDNSCapability is advertised by cores that preserve the semantics of
// Linker's compiled named DNS resolvers, including on a group switch.
type NamedDNSCapability interface {
	SupportsNamedDNS() bool
}

// IPv6ULACapability is advertised by cores that filter public IPv6 DNS
// answers for the compiled ipv6_allow_ula shape (prefer_ipv4 plus the
// public IPv6 reject rule). An older Helper lacks it and would accept the
// config without filtering.
type IPv6ULACapability interface {
	SupportsIPv6ULA() bool
}

// DNSReloadSuspender closes listeners without undoing an enhanced-mode
// DNS takeover after a failed named DNS configuration replacement.
type DNSReloadSuspender interface {
	SuspendDNSReload() error
}

// ForceStopper stops the core even when the network it changed cannot be
// restored first (a forced quit, a session ending, `core stop --force`).
// Stop keeps a core that still serves the system's DNS running when its
// recovery fails; ForceStop stops it anyway and reports the failure, leaving
// the recovery record for a later start to retry.
type ForceStopper interface {
	ForceStop() error
}

// RunningQuerier distinguishes a stopped core from one whose status could
// not be read, for changes that must not leave stale listeners serving.
type RunningQuerier interface {
	RunningContext(context.Context) (bool, error)
}

type userTestKey struct{}

// UserTest marks a Test the user asked for (a speed test on a page or
// `linker test`). After one, an automatic group moves to the fastest
// member of the results; a test Linker runs by itself only adds to what
// the groups know.
func UserTest(ctx context.Context) context.Context {
	return context.WithValue(ctx, userTestKey{}, true)
}

// IsUserTest reports whether ctx carries UserTest.
func IsUserTest(ctx context.Context) bool {
	v, _ := ctx.Value(userTestKey{}).(bool)
	return v
}

// Core is a running proxy engine.
type Core interface {
	// Name identifies the core implementation, e.g. "sing-box".
	Name() string
	// Version is the core library version.
	Version() string
	// Check validates a compiled config without starting it.
	Check(config []byte) error
	// Start runs the config. Starting a running core replaces its config.
	Start(config []byte) error
	// Stop shuts the core down. Stopping a stopped core is a no-op.
	Stop() error
	// Running reports whether the core is up.
	Running() bool
	// Groups returns the live state of every policy group.
	Groups() ([]GroupState, error)
	// Select switches a select group to member.
	Select(group, member string) error
	// Test measures latency through each named outbound (node or group).
	Test(ctx context.Context, names []string, url string, timeout time.Duration) ([]Delay, error)
}

// ForwardingStarter is a Core that can also turn IP forwarding on while it
// runs, for the desktop gateway (LAN devices that use this computer as
// their gateway): the Linker Helper, which has the rights to.
type ForwardingStarter interface {
	// StartForwarding runs config like Start. With forward set and a TUN
	// in config it then turns IP forwarding on; without, it puts
	// forwarding back as it was. forwarding is "on" when it is on, else
	// why not (empty from a Helper too old to know).
	StartForwarding(config []byte, forward bool) (forwarding string, err error)
}

// ForwardingOn is ForwardingStarter's forwarding value when it is on.
const ForwardingOn = "on"

// RuleChecker is a Core that, while it checks a config, says how it
// names the config's route rules: for each, in order, the text it gives
// in Connection.Rule when a connection matched that rule.
type RuleChecker interface {
	CheckRules(config []byte) ([]string, error)
}

// GroupState is the live state of one policy group.
type GroupState struct {
	Name string `json:"name"`
	Type string `json:"type"` // select, url-test, fallback, load-balance, smart
	// Strategy of a load-balance group: round-robin or consistent-hashing.
	Strategy string   `json:"strategy,omitempty"`
	Members  []string `json:"members"`
	// MemberCount is len(Members) where Members was left out
	// (GET /v1/status?brief=true).
	MemberCount int    `json:"member_count,omitempty"`
	Selected    string `json:"selected"`
	// Now is the member traffic actually uses after following nested groups.
	Now string `json:"now,omitempty"`
	// Unhealthy maps the members of a fallback group that are down to the
	// reason (a failed health check, or connection failures in a row).
	Unhealthy map[string]string `json:"unhealthy,omitempty"`
	// Scores of a smart group's members (numbers only, never addresses).
	Scores map[string]MemberScore `json:"scores,omitempty"`
	// LastSwitch is a smart group's latest move to another member.
	LastSwitch *GroupSwitch `json:"last_switch,omitempty"`
	// SiteMoves is how many destinations a smart group moved to another
	// member in the last hour (each site keeps its own best member): a
	// count, never which sites.
	SiteMoves int `json:"site_moves,omitempty"`
	// Country is the profile's country for a group of every line that
	// exits there (an ISO code); Picked says its members are listed by
	// hand (no subscriptions, filter, country or every line). Both come
	// from the profile, not the core. Picked is false when the group
	// sets anything besides its type and members.
	Country string `json:"country,omitempty"`
	Picked  bool   `json:"picked,omitempty"`
	// Proxies are a picked group's members as the profile lists them
	// (before overrides or lines_from/lines_off).
	Proxies []string `json:"proxies,omitempty"`
}

// MemberScore is how a smart group rates a member, from recent real
// connections and health checks.
type MemberScore struct {
	Score int `json:"score"` // 0–100, higher is better
	// SuccessRate is the share of recent results that worked, 0–1, newer
	// ones weighing more; as it is, not the smoothed rate the score uses.
	SuccessRate float64 `json:"success_rate"`
	// LatencyMS is the average time of the results that worked; absent
	// when none did.
	LatencyMS int `json:"latency_ms,omitempty"`
	Samples   int `json:"samples"` // results kept; 0: not tested yet
	// Few: too few recent results (less than about 3) for SuccessRate to
	// mean much; show "just started" rather than a percentage.
	Few  bool `json:"few,omitempty"`
	Down bool `json:"down,omitempty"`
	// DownReason says why a member is down: "failures" (Failures real
	// connections in a row failed) or "check" (its latest health check
	// failed).
	DownReason string `json:"down_reason,omitempty"`
	Failures   int    `json:"failures,omitempty"` // real connection failures in a row
}

// GroupSwitch is a smart group's move from one member to another and why.
// Reason names members only.
type GroupSwitch struct {
	From     string    `json:"from"`
	To       string    `json:"to"`
	Reason   string    `json:"reason"`
	Failover bool      `json:"failover,omitempty"` // From was down
	At       time.Time `json:"at"`
}

// Delay is one latency measurement.
type Delay struct {
	Name  string `json:"name"`
	MS    int    `json:"ms,omitempty"`
	Error string `json:"error,omitempty"`
	// ErrorCode says what kind of failure Error is (api.Reasons, delay.*);
	// the daemon sets it.
	ErrorCode string `json:"error_code,omitempty"`
}

// LogLine is one line of a core's log: its level (trace, debug, info,
// warn, error, fatal or panic) and text without colors or timestamp.
type LogLine struct {
	Time  time.Time `json:"time"`
	Level string    `json:"level"`
	Text  string    `json:"text"`
	// Cut is set when Text was cut to MaxLogLine (CutLogLine).
	Cut bool `json:"cut,omitempty"`
}

// LogSource is implemented by cores that hand their log lines, every
// level, to a sink (nil stops it). Filtering by level is the caller's.
type LogSource interface {
	SetLogSink(func(LogLine))
}

// Stats is implemented by cores that can report traffic and connections.
type Stats interface {
	// Totals returns bytes sent and received since the core started.
	Totals() (up, down int64, err error)
	// Connections lists open connections.
	Connections() ([]Connection, error)
	// CloseConnection closes one connection, or all when id is empty.
	CloseConnection(id string) error
}

// ConnCounter is implemented by cores that can count open connections
// without listing them: the tray and the window ask for the count every
// second, and a list can be hundreds of connections.
type ConnCounter interface {
	ConnectionCount() (int, error)
}

// Connection is one open connection.
type Connection struct {
	SourceIP   string    `json:"source_ip,omitempty"`
	SourceMAC  string    `json:"source_mac,omitempty"`
	SourcePort string    `json:"source_port,omitempty"`
	SourceName string    `json:"source_name,omitempty"` // passively supplied by the core, when known
	ID         string    `json:"id"`
	Network    string    `json:"network"`
	Host       string    `json:"host"`
	DestIP     string    `json:"dest_ip,omitempty"`
	DestPort   string    `json:"dest_port,omitempty"`
	Process    string    `json:"process,omitempty"` // full path when known
	Inbound    string    `json:"inbound,omitempty"`
	Rule       string    `json:"rule"`
	Chain      []string  `json:"chain"` // outermost first: group -> ... -> node
	Upload     int64     `json:"upload"`
	Download   int64     `json:"download"`
	Start      time.Time `json:"start"`
	End        time.Time `json:"end,omitzero"` // set once the connection closed
	// Error says why the connection failed, when it did: the node that
	// failed and the kind of failure (ConnFailureText), never an address
	// or a secret. ErrorCode is the kind (ReasonConn*).
	Error     string `json:"error,omitempty"`
	ErrorCode string `json:"error_code,omitempty"`
}

// Kinds of connection failure (Connection.ErrorCode), as reason codes the
// app translates.
const (
	ReasonConnTimeout     = "conn.timeout"     // no answer in time
	ReasonConnRefused     = "conn.refused"     // the server refused the connection
	ReasonConnDNS         = "conn.dns"         // a name could not be resolved
	ReasonConnTLS         = "conn.tls"         // the TLS handshake failed
	ReasonConnClosed      = "conn.closed"      // the server closed or reset the connection
	ReasonConnUnreachable = "conn.unreachable" // no route to the server
	ReasonConnFailed      = "conn.failed"      // another failure
	ReasonConnIPv6Off     = "conn.ipv6_off"    // refused: IPv6 is off and the address is public IPv6
)

var connFailureWords = map[string]string{
	ReasonConnTimeout: "timed out", ReasonConnRefused: "connection refused", ReasonConnDNS: "name not resolved",
	ReasonConnTLS: "TLS handshake failed", ReasonConnClosed: "connection closed", ReasonConnUnreachable: "network unreachable",
	ReasonConnFailed: "connection failed", ReasonConnIPv6Off: "IPv6 is off",
}

// ConnFailureText is Connection.Error: "jp-01: connection refused".
func ConnFailureText(node, reason string) string {
	w, ok := connFailureWords[reason]
	if !ok {
		w = connFailureWords[ReasonConnFailed]
	}
	if node == "" {
		return w
	}
	return node + ": " + w
}

// URLTestHistory is implemented by cores that keep the results of their
// url-test groups' own tests. Alive says whether the last test of the
// outbound tag answered; known is false when the core has no such record.
type URLTestHistory interface {
	URLTestAlive(tag string) (alive, known bool)
}

// History is implemented by cores that remember recently closed connections.
type History interface {
	// ClosedConnections returns connections closed after cursor since,
	// oldest first, and the cursor to pass next time. Pass 0 the first
	// time. A cursor from an earlier run of the core (or from another
	// core) is not an error: everything still remembered comes back, so
	// callers must tolerate seeing a connection twice.
	ClosedConnections(since uint64) ([]Connection, uint64, error)
}

// Fetcher is implemented by cores that can make an HTTP request through a
// named outbound (node or group), e.g. to learn where its traffic exits.
type Fetcher interface {
	Fetch(ctx context.Context, outbound, url string) ([]byte, error)
}

// Downloader is implemented by cores that can measure download speed
// through one outbound: it reads up to max bytes of url and reports how
// many arrived and how long the body took.
type Downloader interface {
	Download(ctx context.Context, outbound, url string, max int64) (n int64, took time.Duration, err error)
}

// DNSResolver is implemented by cores that can answer a DNS query with
// their own DNS settings (hosts, per-domain servers, fake IPs), as an app
// would see it.
type DNSResolver interface {
	QueryDNS(ctx context.Context, name, qtype string) (*DNSResponse, error)
}

// DNSResponse is the core's answer to one query.
type DNSResponse struct {
	// Rcode is the response code, e.g. NOERROR or NXDOMAIN.
	Rcode   string      `json:"rcode"`
	Answers []DNSRecord `json:"answers,omitempty"`
}

// DNSRecord is one answer record.
type DNSRecord struct {
	Name string `json:"name"`
	Type string `json:"type"`
	TTL  uint32 `json:"ttl"`
	Data string `json:"data"`
}

// DNSHealthReporter is implemented by cores whose direct DNS server can
// fall back (TypeDNSFallback): they say whether its first server answers.
type DNSHealthReporter interface {
	DNSHealth() (DNSHealth, error)
}

// DNSHealth is how the direct DNS server's first server (the network's,
// from DHCP) has been answering. Zero when the core has no fallback
// server (direct DNS is set explicitly, or enhanced mode is off).
type DNSHealth struct {
	// Fallback: the direct DNS server has fallback servers.
	Fallback bool `json:"fallback,omitempty"`
	// Failing: its first server missed its last few lookups, so the
	// fallback servers answered them. Since is when that began.
	Failing bool      `json:"failing,omitempty"`
	Since   time.Time `json:"since,omitzero"`
	// FallbackAnswers counts lookups a fallback server answered since the
	// core started.
	FallbackAnswers int64 `json:"fallback_answers,omitempty"`
}

// GroupProber is a Core that can probe one destination through every
// member of a smart group (linker group probe).
type GroupProber interface {
	// ProbeGroup times reaching dest (host:port) through each member of
	// smart group group, and says which member the group uses for it
	// now. With dryRun nothing is dialed.
	ProbeGroup(ctx context.Context, group, dest string, dryRun bool) (GroupProbe, error)
}

// ErrNotSmart is returned by ProbeGroup for a group that is not smart.
var ErrNotSmart = errors.New("not a smart group")

// GroupProbe is the result of ProbeGroup.
type GroupProbe struct {
	Group string `json:"group"`
	Dest  string `json:"dest"`
	// Key is what the group scores the destination by: a registrable
	// domain, a full name (wildcard DNS such as sslip.io) or an IP prefix.
	Key string `json:"key"`
	// Kind is what was timed: "tls" (a handshake, the certificate checked
	// when dest has a name) or "http" (port 80: the first byte of a HEAD
	// answer).
	Kind string `json:"kind"`
	// Pick is the member the group uses for the destination now, and
	// PickReason why ("" when the group has no member yet).
	Pick       string `json:"pick,omitempty"`
	PickReason string `json:"pick_reason,omitempty"`
	// Fastest is the member with the shortest time ("" in a dry run or
	// when every member failed).
	Fastest string             `json:"fastest,omitempty"`
	Members []GroupProbeMember `json:"members"`
	DryRun  bool               `json:"dry_run,omitempty"`
}

// GroupProbeMember is one member's result, fastest first; failed after.
type GroupProbeMember struct {
	Member string `json:"member"`
	MS     int    `json:"ms,omitempty"`
	Error  string `json:"error,omitempty"`
	// Score is the member's score for the destination (its own results
	// there when it has enough, else the group's), and Down whether it is
	// down for it.
	Score int  `json:"score"`
	Down  bool `json:"down,omitempty"`
}

// HelperLogReader is implemented by the Linker Helper's client (and by
// cores that pass it on): the ends of the Helper's own logs, which only
// root can read on the disk. The Helper hands them to its owner alone,
// over the same local endpoint as the rest.
type HelperLogReader interface {
	HelperLogs(ctx context.Context) (HelperLogs, error)
}

// HelperLogs are the ends of the Linker Helper's logs in its folder: no
// node data, only the Helper's own messages and Go stacks.
type HelperLogs struct {
	// Crash is the end of crash.log (64 KiB at most): the Go runtime's
	// report of the Helper's last unrecovered panics and fatal errors.
	// Empty when there is none (only the macOS Helper the app registers
	// writes one).
	Crash string `json:"crash"`
	// CrashSize is crash.log's whole size in bytes; CrashModified when
	// it was last written, which is about when the last crash happened
	// (the stacks carry no time).
	CrashSize     int64      `json:"crash_size,omitempty"`
	CrashModified *time.Time `json:"crash_modified,omitempty"`
	// Log is the last lines (200 at most) of helper.log: the Helper's
	// start, stop and recovery messages. Empty where it logs elsewhere
	// (Linux: the systemd journal).
	Log         string     `json:"log"`
	LogSize     int64      `json:"log_size,omitempty"`
	LogModified *time.Time `json:"log_modified,omitempty"`
	// Dir is the Helper's folder, where both files are (root's, 0600).
	Dir string `json:"dir,omitempty"`
}

// ErrHelperTooOld is HelperLogs' error from a Linker Helper that predates
// the request: updating Linker updates the Helper.
var ErrHelperTooOld = errors.New("this Linker Helper is older than Linker and cannot hand over its logs")
