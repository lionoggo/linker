package api

import "time"

// Service check statuses (UnlockResult.Status): whether a service works
// through a line (docs/design-service-unlock.md).
const (
	UnlockAvailable = "available" // works (Region says where, when the service says)
	UnlockPartial   = "partial"   // works but limited; Netflix: only its own titles
	UnlockBlocked   = "blocked"   // the service refuses this line or its region
	UnlockUnknown   = "unknown"   // an answer the check does not recognise
	UnlockError     = "error"     // no answer; Error says what kind
)

// Kinds of UnlockResult.Error: never an address or a secret.
const (
	UnlockRateLimited = "rate_limited" // the service asked to slow down: try again later
	UnlockTimeout     = "timeout"      // no answer in time
	UnlockFailed      = "failed"       // the line failed (connection refused, reset, TLS, ...)
	UnlockCanceled    = "canceled"     // the run was stopped
)

// Causes of a failed check (UnlockResult.Cause, with Error "failed"):
// the stage where the request broke down, sorted from the error itself.
// A cause is one of these words only: never an address, a host name, a
// URL or the error's text.
const (
	UnlockCauseCore    = "core"    // Linker's core is not running, or the line is not in it
	UnlockCauseDNS     = "dns"     // a name could not be looked up (usually the node's server)
	UnlockCauseConnect = "connect" // no connection to the node: refused, unreachable, no network
	UnlockCauseTLS     = "tls"     // a TLS handshake failed (certificate or protocol): the node's or the service's
	UnlockCauseClosed  = "closed"  // the connection was closed or reset before an answer (often the node refused it)
	UnlockCauseHTTP    = "http"    // an answer came but could not be read as HTTP
	UnlockCauseRequest = "request" // the service list asks for a request a check may not make
	UnlockCauseHelper  = "helper"  // the Linker Helper runs the core but cannot make checks (update Linker)
	UnlockCauseOther   = "other"   // none of the above
)

// UnlockResult is the last check of one service through one line.
type UnlockResult struct {
	Status    string    `json:"status"`
	Region    string    `json:"region,omitempty"` // ISO 3166 code in capitals
	CheckedAt time.Time `json:"checked_at"`
	Error     string    `json:"error,omitempty"`
	// Cause says where a failed check broke down (UnlockCause*), with
	// Error "failed" only. Clients that do not know it still read Error.
	Cause string `json:"cause,omitempty"`
}

// UnlockTarget is a service the list checks.
type UnlockTarget struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Category string `json:"category"` // streaming, ai or other
}

// UnlockList says which list of services is in use: the built-in one
// ("builtin") or one downloaded from Source, an address (its query is
// masked), on Updated.
type UnlockList struct {
	Source  string    `json:"source"`
	Updated time.Time `json:"updated,omitzero"`
}

// UnlockState is GET /v1/unlock: the services, the list in use and the
// cached results by line and service.
type UnlockState struct {
	Targets []UnlockTarget                     `json:"targets"`
	List    UnlockList                         `json:"list"`
	Results map[string]map[string]UnlockResult `json:"results"`
	// Running: a check runs now (its results are kept as they come).
	Running bool `json:"running,omitempty"`
}

// UnlockCancel is the answer to POST /v1/unlock/cancel: whether a check
// was running and is stopped.
type UnlockCancel struct {
	Canceled bool `json:"canceled"`
}

// UnlockCheckRequest is POST /v1/unlock/check: Nodes, or Group's members
// (nested groups followed), else every line; Targets default to every
// service. Force asks again results younger than 6 hours, except those
// of the last 10 minutes. DryRun says what would be asked (Pending) and
// what comes from the cache (Skipped), asking nothing.
type UnlockCheckRequest struct {
	Nodes   []string `json:"nodes,omitempty"`
	Group   string   `json:"group,omitempty"`
	Targets []string `json:"targets,omitempty"`
	Force   bool     `json:"force,omitempty"`
	DryRun  bool     `json:"dry_run,omitempty"`
}

// UnlockCheck is the answer to POST /v1/unlock/check: the results of the
// chosen lines (cached ones included), the services each line kept from
// the cache (Skipped: not due), and the services that asked to slow down
// in this run (RateLimited).
type UnlockCheck struct {
	Results     map[string]map[string]UnlockResult `json:"results"`
	Checked     int                                `json:"checked"` // line and service pairs asked now
	Skipped     map[string][]string                `json:"skipped,omitempty"`
	RateLimited []string                           `json:"rate_limited,omitempty"`
	// Canceled: the run was stopped (POST /v1/unlock/cancel) or reached
	// its 10-minute limit; what it had not checked is not in Results.
	Canceled bool `json:"canceled,omitempty"`
	DryRun   bool `json:"dry_run,omitempty"`
	// Pending (dry run): the services each line would be asked about.
	Pending map[string][]string `json:"pending,omitempty"`
}

// UnlockUpdateRequest is POST /v1/unlock/update: download the list from
// URL (https; default: the last address used, else Linker's own list).
// DryRun downloads and checks it without switching.
type UnlockUpdateRequest struct {
	URL    string `json:"url,omitempty"`
	DryRun bool   `json:"dry_run,omitempty"`
}

// UnlockUpdate is the answer to POST /v1/unlock/update. A refused list is
// an error that says why; the list in use stays.
type UnlockUpdate struct {
	DryRun  bool           `json:"dry_run"`
	Changed bool           `json:"changed"` // the list's content differs from the one in use
	List    UnlockList     `json:"list"`
	Targets []UnlockTarget `json:"targets"`
}
