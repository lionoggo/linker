package api

import "time"

// RuleSetList is GET /v1/rulesets: every rule set the routing uses that is
// fetched from the internet, with when it was last updated.
type RuleSetList struct {
	RuleSets []RuleSetInfo `json:"rule_sets"`
	// HelperOutdated: the core runs in a Linker Helper (enhanced mode) that
	// is too old to load a changed rule set in place, so the core starts
	// over for it, which ends open connections. Updating the Helper helps.
	HelperOutdated bool `json:"helper_outdated,omitempty"`
}

// RuleSetInfo is one downloaded rule set.
type RuleSetInfo struct {
	// Name is what `linker ruleset update --name` takes: a rule list's name,
	// AS<number> for the IP-ASN data a rule uses, or geoip-<country> /
	// geosite-<category> for the GeoIP and GeoSite data.
	Name string `json:"name"`
	// Kind is list, asn, geoip or geosite.
	Kind string `json:"kind"`
	// Source is only where it comes from, scheme://host/… (a path, even a
	// file name, may hold a token; the full URL stays in the profile).
	Source string `json:"source"`
	// Loaded says what the core uses now: local (Linker's copy, reloaded
	// in place when it changes), core (the core downloads it itself until
	// Linker has a copy in use) or waiting (a list not downloaded yet,
	// which matches nothing until it is).
	Loaded string `json:"loaded"`
	// Format of Linker's copy: binary (.srs) or source (.json).
	Format    string    `json:"format,omitempty"`
	UpdatedAt time.Time `json:"updated_at,omitzero"`
	TriedAt   time.Time `json:"tried_at,omitzero"`
	// Bytes is the size of Linker's copy; Rules how many rules a converted
	// list holds (a .srs fetched as it is has no count).
	Bytes int64 `json:"bytes,omitempty"`
	Rules int   `json:"rules,omitempty"`
	// Error is the last update's failure; the copy from before is kept.
	Error    string `json:"error,omitempty"`
	Interval string `json:"interval,omitempty"`
}

// RuleSetUpdate is POST /v1/rulesets/update: download now. Names empty
// means all.
type RuleSetUpdate struct {
	Names  []string `json:"names,omitempty"`
	DryRun bool     `json:"dry_run,omitempty"`
}

// RuleSetUpdateResult says what each update did and whether the core was
// reloaded for it.
type RuleSetUpdateResult struct {
	Results []RuleSetUpdateItem `json:"results"`
	// Reload is none (copies changed in place: no connection was cut),
	// reloaded (the core started over to load a first copy or, in the
	// Linker Helper, new contents it could not load in place, which ends
	// open connections; ReloadReason says why) or, on a
	// dry run, would_reload (first copies only: nothing is downloaded, so
	// whether contents would change is not known).
	Reload       string `json:"reload"`
	ReloadReason string `json:"reload_reason,omitempty"`
	// ReloadFor names the rule sets whose first copy or new contents are
	// (or, on a dry run, would be) the reason for the reload.
	ReloadFor []string `json:"reload_for,omitempty"`
	DryRun    bool     `json:"dry_run,omitempty"`
}

// RuleSetUpdateItem is one rule set's update.
type RuleSetUpdateItem struct {
	Name    string `json:"name"`
	Changed bool   `json:"changed,omitempty"`
	Bytes   int64  `json:"bytes,omitempty"`
	Rules   int    `json:"rules,omitempty"`
	// Error: the download or the check failed; the copy from before is kept.
	Error string `json:"error,omitempty"`
}
