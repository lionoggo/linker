package api

import "time"

// Event codes say what an event (GET /v1/events) is, for events worth
// telling people about; Event.code with its values in Event.args. Events
// without a code are only in the log. Notifications are made from coded
// events.
const (
	EvSubExpired       = "sub.expired"             // name, date: the plan expired
	EvSubExhausted     = "sub.exhausted"           // name: no data left
	EvSubExpiring      = "sub.expiring"            // name, date: expires within 7 days
	EvSubLow           = "sub.low"                 // name: 90% of the data used
	EvGroupFailover    = "group.failover"          // group, from, to: an automatic group left a line that stopped answering
	EvGroupSmart       = "group.smart"             // group, from, to, reason: a smart group moved to a member that scores better
	EvUpdateAvailable  = "update.available"        // version, current: a newer Linker is out
	EvTUNFailed        = "tun.failed"              // error: enhanced mode could not start; back to normal mode
	EvHelperLost       = "helper.lost"             // the Linker Helper stopped answering while enhanced mode is on
	EvNetPolicy        = "netpolicy.applied"       // name: a network policy took effect on the network Linker is on
	EvTempExpired      = "temp.expired"            // subject: a temporary rule ended
	EvModuleUpdate     = "module.update"           // name: a newer version of a remote module waits to be applied
	EvBackupFailed     = "backup.failed"           // count: scheduled backups failed this many times in a row (said once, until one works)
	EvUploadFailed     = "backup.upload_failed"    // count: WebDAV uploads failed this many times in a row (said once, until one works)
	EvTaildropReceived = "taildrop.received"       // name, sender: a file arrived over the tailnet
	EvTailnetLogin     = "tailscale.login_needed"  // the tailnet waits for a login (its page, or a key)
	EvMemoryHigh       = "perf.memory_high"        // memory: Linker's processes use more than MemoryHighLimit
	EvMemoryGrowing    = "perf.memory_growing"     // from, to, minutes: Linker's memory kept rising
	EvHelperReconnect  = "helper.reconnect_failed" // error: the Linker Helper was updated, but Linker could not connect again in it
	EvHelperRecovered  = "helper.recovered"        // the Linker Helper restarted unexpectedly and Linker reconnected by itself
	EvHelperGaveUp     = "helper.recover_failed"   // error: the Linker Helper restarted unexpectedly and Linker could not reconnect
)

// Events lists every event code with the names of its values.
var Events = map[string][]string{
	EvSubExpired: {"name", "date"}, EvSubExhausted: {"name"}, EvSubExpiring: {"name", "date"}, EvSubLow: {"name"},
	EvGroupFailover:   {"group", "from", "to"},
	EvGroupSmart:      {"group", "from", "to", "reason"},
	EvUpdateAvailable: {"version", "current"},
	EvTUNFailed:       {"error"}, EvHelperLost: nil, EvHelperReconnect: {"error"}, EvHelperRecovered: nil, EvHelperGaveUp: {"error"},
	EvNetPolicy:   {"name"},
	EvTempExpired: {"subject"}, EvModuleUpdate: {"name"},
	EvBackupFailed: {"count"}, EvUploadFailed: {"count"},
	EvTaildropReceived: {"name", "sender"}, EvTailnetLogin: nil,
	EvMemoryHigh: {"memory"}, EvMemoryGrowing: {"from", "to", "minutes"},
}

// Notification categories: each can be turned on or off.
const (
	NoteSubscription = "subscription" // a plan expiring, expired or running out of data
	NoteEnhanced     = "enhanced"     // enhanced mode failed, or the Helper stopped answering
	NoteUpdate       = "update"       // a newer Linker is out
	NoteFailover     = "failover"     // an automatic group switched away from a line that stopped answering
	NoteNetwork      = "network"      // a network policy took effect
	NoteTemporary    = "temporary"    // a temporary rule ended
	NoteModules      = "modules"      // a module has a newer version to look at
	NoteSmart        = "smart"        // a smart group moved to a member that scores better
	NoteBackup       = "backup"       // scheduled backups or their WebDAV uploads keep failing
	NoteTailnet      = "tailnet"      // a file arrived over the tailnet, or it waits for a login
	NotePerformance  = "performance"  // Linker's memory is high or keeps rising
)

// NoteCategories are the categories in display order, and NoteDefaults
// whether each is on when the person has not chosen.
var (
	NoteCategories = []string{NoteSubscription, NoteEnhanced, NoteUpdate, NoteFailover, NoteNetwork, NoteTemporary, NoteModules, NoteSmart, NoteBackup, NoteTailnet, NotePerformance}
	NoteDefaults   = map[string]bool{NoteSubscription: true, NoteEnhanced: true, NoteUpdate: true, NoteFailover: false, NoteNetwork: false, NoteTemporary: false, NoteModules: true, NoteSmart: false, NoteBackup: true, NoteTailnet: true, NotePerformance: true}
)

// Notification is something Linker tells people about: made from a coded
// event when its category is on, at most once an hour for the same thing.
// Text is English; apps translate code and args (Events). Page is the
// app page that shows more: subscriptions, locations, settings, home, or
// whats-new (Settings with the release notes open).
// Texts carry names only, never addresses or secrets.
type Notification struct {
	ID       int64             `json:"id"`
	Time     time.Time         `json:"time"`
	Category string            `json:"category"`
	Code     string            `json:"code"`
	Args     map[string]string `json:"args,omitempty"`
	Text     string            `json:"text"`
	Page     string            `json:"page"`
}

// Notifications is GET /v1/notifications: the switches (every category,
// with its current value) and the recent notifications, oldest first;
// with ?since=<id>, only newer ones. Kept in memory: a restart forgets
// them, not the switches.
type Notifications struct {
	Settings map[string]bool `json:"settings"`
	Recent   []Notification  `json:"recent"`
}

// NotificationSettings is PATCH /v1/notifications: the categories to turn
// on or off; others keep their value.
type NotificationSettings struct {
	Settings map[string]bool `json:"settings"`
	DryRun   bool            `json:"dry_run,omitempty"`
}
