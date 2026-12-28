package api

import "time"

// Diagnostics is GET /v1/diagnostics: what support needs to see what is
// wrong, with no secret in it. Settings and the profile are summarised
// (counts and names, never addresses, passwords, UUIDs or subscription
// URLs); logs, events and notifications are masked like GET /v1/logs.
type Diagnostics struct {
	GeneratedAt time.Time `json:"generated_at"`
	Version     string    `json:"version"`
	Core        string    `json:"core"`
	CoreVersion string    `json:"core_version"`
	OS          string    `json:"os"`
	Arch        string    `json:"arch"`
	GoVersion   string    `json:"go_version"`
	Platform    string    `json:"platform,omitempty"` // "ios", "android" or empty
	Running     bool      `json:"running"`
	Mode        string    `json:"mode"`
	TUN         bool      `json:"tun"`
	SystemProxy bool      `json:"system_proxy"`
	Helper      string    `json:"helper,omitempty"`

	Settings DiagSettings `json:"settings"`
	// Backups is the backup schedule and WebDAV sync, the server by host
	// only (a folder's path often holds the user name).
	Backups DiagBackups `json:"backups"`
	Profile DiagProfile `json:"profile"`

	LastError     string      `json:"last_error,omitempty"`
	LastErrorCode string      `json:"last_error_code,omitempty"`
	StartIssue    *StartIssue `json:"start_issue,omitempty"`
	Warnings      []string    `json:"warnings,omitempty"`
	// LastDiagnosis is the last POST /v1/diagnose result since the daemon
	// started, if any.
	LastDiagnosis *Diagnosis     `json:"last_diagnosis,omitempty"`
	Notifications []Notification `json:"notifications"`
	Events        []Event        `json:"events"`
	Logs          []LogEntry     `json:"logs"`
	// Crash is the end of crash.log: the tracebacks of the app's last
	// fatal Go runtime errors, kept because they end the process silently.
	Crash string `json:"crash,omitempty"`
	// Hang is the end of hang.log: the goroutine stacks the desktop app
	// wrote when its UI thread stopped answering for 30 seconds.
	Hang string `json:"hang,omitempty"`
	// HelperCrash is the end of the Linker Helper's crash.log (enhanced
	// mode; the macOS Helper the app registers): its last unrecovered
	// panics and fatal errors. HelperCrashModified is when the file was
	// last written, about when the last crash happened. HelperLog is the
	// last lines of its helper.log (start, stop and recovery messages).
	// Both are root's on the disk; the Helper hands them to its owner.
	HelperCrash         string     `json:"helper_crash,omitempty"`
	HelperCrashModified *time.Time `json:"helper_crash_modified,omitempty"`
	HelperLog           string     `json:"helper_log,omitempty"`
	// HelperLogsError says why they are missing although a Helper
	// answered: one older than this Linker does not hand them over.
	HelperLogsError string `json:"helper_logs_error,omitempty"`
	// Unlock summarises the service checks; absent where there are none
	// (the phone apps).
	Unlock *DiagUnlock `json:"unlock,omitempty"`
	// Tailnet summarises the embedded tailnet, when the profile has one:
	// counts and states only, never addresses, names, keys or login pages.
	Tailnet *DiagTailnet `json:"tailnet,omitempty"`
	// Memory is the daemon process's Go memory when the report was made.
	Memory *DiagMemory `json:"memory,omitempty"`
}

// DiagTailnet is the embedded tailnet in a diagnostics report.
type DiagTailnet struct {
	// Control is "tailscale" (Tailscale's servers) or "custom" (another
	// control server, such as Headscale).
	Control string `json:"control"`
	State   string `json:"state,omitempty"`
	Joined  bool   `json:"joined"`
	// KeySaved: a login key waits to be used.
	KeySaved    bool `json:"key_saved"`
	Peers       int  `json:"peers"`
	PeersOnline int  `json:"peers_online"`
	// ExitNode: one is chosen; ExitNodeInUse: the tailnet uses one now;
	// ExitNodeErrorCode: why the chosen one is not in use.
	ExitNode          bool   `json:"exit_node"`
	ExitNodeFrom      string `json:"exit_node_from,omitempty"`
	ExitNodeInUse     bool   `json:"exit_node_in_use"`
	ExitNodeErrorCode string `json:"exit_node_error_code,omitempty"`
	AcceptRoutes      bool   `json:"accept_routes"`
	AdvertiseRoutes   int    `json:"advertise_routes"`
	AdvertiseExitNode bool   `json:"advertise_exit_node"`
	AllowLocalPorts   int    `json:"allow_local_ports"`
	// ExternalClient: a Tailscale app runs on this computer too.
	ExternalClient bool   `json:"external_client"`
	Error          string `json:"error,omitempty"`
}

// DiagMemory is the daemon process's Go runtime memory, in bytes: enough
// to tell memory in use from memory not yet given back to the system.
type DiagMemory struct {
	HeapInUse    uint64 `json:"heap_in_use"`   // live objects and their spans
	HeapIdle     uint64 `json:"heap_idle"`     // free heap still held
	HeapReleased uint64 `json:"heap_released"` // of the idle, given back to the system
	Sys          uint64 `json:"sys"`           // everything the runtime got from the system
	Goroutines   int    `json:"goroutines"`
	GCs          uint32 `json:"gcs"`
}

// DiagUnlock is the service checks in counts and the time of the latest
// one: never a line's name, a region or a result per line.
type DiagUnlock struct {
	List        string    `json:"list"`         // builtin or downloaded
	Services    int       `json:"services"`     // in the list in use
	Lines       int       `json:"lines"`        // lines with a kept result
	Results     int       `json:"results"`      // kept line and service results
	RateLimited int       `json:"rate_limited"` // of those, services that asked to slow down
	Errors      int       `json:"errors"`       // of those, checks that got no answer (rate_limited included)
	LastCheck   time.Time `json:"last_check,omitzero"`
}

// DiagSettings is the settings part of Diagnostics. DNS servers are kept
// with their address but any URL path is masked (a DoH path can be an
// account ID); hosts and per-domain DNS are counted, not listed.
type DiagSettings struct {
	Listen        string          `json:"listen"`
	BrowserListen string          `json:"browser_listen,omitempty"`
	SOCKSListen   string          `json:"socks_listen,omitempty"`
	HTTPListen    string          `json:"http_listen,omitempty"`
	IPv6          *bool           `json:"ipv6,omitempty"` // false when turned off; absent when on
	IPv6AllowULA  bool            `json:"ipv6_allow_ula,omitempty"`
	TUNStack      string          `json:"tun_stack,omitempty"`
	TUNMTU        int             `json:"tun_mtu,omitempty"`
	TUNStrict     *bool           `json:"tun_strict_route,omitempty"` // false when turned off; absent when on
	AllowLAN      bool            `json:"allow_lan"`
	WebPassword   bool            `json:"web_password"`           // a LAN web UI password is set
	LANPassword   bool            `json:"lan_password,omitempty"` // the proxy ports ask devices on the network for a password (lan_auth)
	TestURL       string          `json:"test_url,omitempty"`
	FakeIP        *bool           `json:"fake_ip,omitempty"`
	DNSRemote     []string        `json:"dns_remote"`
	DNSDirect     []string        `json:"dns_direct"`
	DNSHosts      int             `json:"dns_hosts"`
	DNSPolicy     int             `json:"dns_policy"`
	DNSServers    []DiagDNSServer `json:"dns_servers,omitempty"`
	LogLevel      string          `json:"log_level"`
}

// DiagDNSServer names the resolver and its policy, never its endpoint.
type DiagDNSServer struct {
	Name string `json:"name"`
	Via  string `json:"via"`
}

// DiagProfile is the profile's shape: names and counts only.
type DiagProfile struct {
	LinesFrom     string             `json:"lines_from,omitempty"`
	LinesOff      []string           `json:"lines_off,omitempty"`
	Nodes         []DiagNode         `json:"nodes"`
	Groups        []DiagGroup        `json:"groups"`
	Subscriptions []DiagSubscription `json:"subscriptions"`
	RuleSets      []string           `json:"rule_sets"`
	Modules       []DiagModule       `json:"modules"`
	Rules         int                `json:"rules"`
}

// DiagNode is a node by name and protocol; Source is "profile" or
// "subscription:<name>".
type DiagNode struct {
	Name   string `json:"name"`
	Type   string `json:"type"`
	Source string `json:"source"`
}

// DiagGroup is a policy group with its member count.
type DiagGroup struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Members int    `json:"members"`
}

// DiagSubscription is a subscription without its URL.
type DiagSubscription struct {
	Name      string    `json:"name"`
	Nodes     int       `json:"nodes"`
	UpdatedAt time.Time `json:"updated_at,omitzero"`
	LastError string    `json:"last_error,omitempty"`
}

// DiagModule is a rule module without its URL.
type DiagModule struct {
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
	Remote  bool   `json:"remote"`
	Rules   int    `json:"rules"`
}

// DiagBackups is the backups part of Diagnostics.
type DiagBackups struct {
	Scheduled       bool   `json:"scheduled"`
	Interval        string `json:"interval,omitempty"`
	LastError       string `json:"last_error,omitempty"`
	WebDAV          bool   `json:"webdav"`
	WebDAVHost      string `json:"webdav_host,omitempty"`
	PlainHTTP       bool   `json:"plain_http,omitempty"`
	ViaProxy        bool   `json:"via_proxy,omitempty"`
	IncludeSecrets  bool   `json:"include_secrets,omitempty"`
	PasswordSet     bool   `json:"password_set,omitempty"`
	SecretStore     string `json:"secret_store,omitempty"`
	UploadLastError string `json:"upload_last_error,omitempty"`
}

// CPUReport is GET /v1/diagnostics/profile: where the daemon's process
// spends its time and holds its memory, for a report about high CPU use,
// high memory use or a hang. It holds
// code locations only, never a value: no addresses, names or secrets.
type CPUReport struct {
	Seconds int `json:"seconds"`
	// Goroutines is every goroutine's stack at the end
	// (runtime/pprof "goroutine", debug=2).
	Goroutines string `json:"goroutines"`
	// CPU is a CPU profile over Seconds in pprof format (`go tool pprof`);
	// base64 in JSON.
	CPU []byte `json:"cpu"`
	// Heap is a heap profile taken at the end, after a garbage collection,
	// in pprof format: where the memory in use was allocated. Base64 in
	// JSON; absent from older daemons.
	Heap []byte `json:"heap,omitempty"`
}
