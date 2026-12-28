package api

// The LAN web UI (`linker daemon run --web-addr`, on a router): the daemon
// serves the UI and the same /v1 API on a second address, where a browser
// signs in with a password instead of sending the bearer token. These
// endpoints exist only there.

// WebState is GET /v1/web/state (no sign-in needed).
type WebState struct {
	// PasswordSet is false until `linker web password` sets one; nobody
	// can sign in before that.
	PasswordSet bool `json:"password_set"`
	SignedIn    bool `json:"signed_in"`
	// PasswordCommand is the command that sets the password for this
	// daemon (with --home when its data folder is not the CLI's default),
	// given while none is set.
	PasswordCommand string `json:"password_command,omitempty"`
	// Session is the new session's id, in the answer to a sign-in: a
	// browser behind a proxy that drops cookies (a myco page) sends it
	// back in the X-Linker-Session header instead.
	Session string `json:"session,omitempty"`
}

// WebLogin is POST /v1/web/login. A right password sets the session
// cookie; wrong ones are slowed down per client address. Code, in place
// of the password, is a one-time sign-in code from POST
// /v1/web/login-link (OpenWrt's LuCI menu entry uses it).
type WebLogin struct {
	Password string `json:"password,omitempty"`
	Code     string `json:"code,omitempty"`
}

// WebLoginLinkRequest is POST /v1/web/login-link, on the API address
// (bearer token) only: never on the web address.
type WebLoginLinkRequest struct {
	DryRun bool `json:"dry_run,omitempty"`
}

// WebLoginLink is a one-time sign-in code for the LAN web UI: the
// browser that opens Path on the web address within ExpiresIn seconds is
// signed in, without the web password. A code works once.
type WebLoginLink struct {
	// Code is empty in a dry run.
	Code      string `json:"code,omitempty"`
	ExpiresIn int    `json:"expires_in"`
	// Path is "/login#code=<code>": the code is in the fragment, so it
	// never reaches a server log or a Referer.
	Path   string `json:"path,omitempty"`
	DryRun bool   `json:"dry_run,omitempty"`
	// Web is where the web UI is served now; absent when the daemon runs
	// without --web-addr, or is older than this field.
	Web *WebServing `json:"web,omitempty"`
}

// WebServing is where the LAN web UI is served now.
type WebServing struct {
	// Addr is --web-addr as given: address:port, or interface:port for
	// every address of the interface.
	Addr string `json:"addr"`
	// Listening are the addresses listened on now (host:port), none while
	// the page is not served (an interface not there yet, or with no
	// address).
	Listening []string `json:"listening,omitempty"`
	// Any: one of them is a wildcard (0.0.0.0, ::), every address of the
	// machine.
	Any bool `json:"any,omitempty"`
	// Error says why the page is not served on (all of) Addr, e.g. "no
	// interface named br-lan (waiting for it)".
	Error string `json:"error,omitempty"`
}

// WebPasswordInfo is what `linker web password` reports. It never holds
// the password or its hash.
type WebPasswordInfo struct {
	PasswordSet bool   `json:"password_set"`
	File        string `json:"file"`
	DryRun      bool   `json:"dry_run,omitempty"`
}
