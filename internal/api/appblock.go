package api

// AppBlockStatus is GET /v1/appblock: apps that get no network unless
// Linker carries their traffic ("Block when Linker is off"; Windows).
type AppBlockStatus struct {
	// Supported: this system can block apps (Windows desktop).
	Supported bool          `json:"supported"`
	Apps      []AppBlockApp `json:"apps"`
	// Programs is how many executables the filters cover now.
	Programs int `json:"programs"`
	// InSync: the filters cover exactly the programs in the apps' folders.
	InSync bool `json:"in_sync"`
	// Stale names apps with programs added or removed since the filters
	// were set (an update): POST /v1/appblock/sync covers them again.
	Stale []string `json:"stale,omitempty"`
	// Leftover counts programs still blocked by filters that no listed app
	// asks for (a profile restored or reset): /v1/appblock/clear removes
	// them.
	Leftover int `json:"leftover,omitempty"`
	// NeedsAdmin: a change asks Windows for administrator rights (UAC);
	// false while Linker runs elevated (enhanced mode).
	NeedsAdmin bool `json:"needs_admin"`
	// TUNPermit: enhanced mode is on and lets the apps through Linker.
	TUNPermit bool `json:"tun_permit"`
	// Error is the last problem setting the filters, if any.
	Error string `json:"error,omitempty"`
}

// AppBlockApp is one blocked app.
type AppBlockApp struct {
	Name     string `json:"name"`
	Path     string `json:"path"`     // the executable that was marked
	Folder   string `json:"folder"`   // the install folder the block covers
	Programs int    `json:"programs"` // executables in it that are blocked
	Problem  string `json:"problem,omitempty"`
}

// AppBlockRequest is POST /v1/appblock: block one app when Linker is off
// (or, with Off, stop doing so).
type AppBlockRequest struct {
	Name   string `json:"name"`           // the app as GET /v1/apps names it
	Path   string `json:"path,omitempty"` // its executable; default: the one Linker saw
	Off    bool   `json:"off,omitempty"`
	DryRun bool   `json:"dry_run,omitempty"`
}

// AppBlockChange is what POST /v1/appblock, /sync and /clear did.
type AppBlockChange struct {
	Change
	// Programs lists the executables the filters cover (a dry run: would
	// cover).
	Programs []string       `json:"programs,omitempty"`
	Status   AppBlockStatus `json:"status"`
}

// AppBlockSync is POST /v1/appblock/sync and /v1/appblock/clear.
type AppBlockSync struct {
	DryRun bool `json:"dry_run,omitempty"`
}
