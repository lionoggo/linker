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
}

// WebLogin is POST /v1/web/login. A right password sets the session
// cookie; wrong ones are slowed down per client address.
type WebLogin struct {
	Password string `json:"password"`
}

// WebPasswordInfo is what `linker web password` reports. It never holds
// the password or its hash.
type WebPasswordInfo struct {
	PasswordSet bool   `json:"password_set"`
	File        string `json:"file"`
	DryRun      bool   `json:"dry_run,omitempty"`
}
