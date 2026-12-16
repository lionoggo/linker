package api

// Summary codes say what a Change did, so an app can show it in the
// user's language: Change.summary_code, with its values in summary_args
// (names below). Change.summary is the same in English and stays for
// clients that do not know a code. The daemon writes the English text,
// the code and the values in one call, so they cannot drift apart.
const (
	SumAppFollow           = "app.follow"             // app
	SumAppRoute            = "app.route"              // app, via
	SumConnClosed          = "conn.closed"            // id
	SumConnClosedAll       = "conn.closed_all"        //
	SumCoreStarted         = "core.started"           // listen
	SumCoreStartedProxy    = "core.started_proxy"     // listen; the system proxy was turned on too
	SumCoreStopped         = "core.stopped"           //
	SumCoreStoppedProxy    = "core.stopped_proxy"     // the system proxy was turned off too
	SumDeviceFollow        = "device.follow"          // ip
	SumDeviceRoute         = "device.route"           // ip, via
	SumGatewayOn           = "gateway.on"             // interfaces
	SumGatewayOff          = "gateway.off"            //
	SumGroupSelected       = "group.selected"         // group, member
	SumGroupSet            = "group.set"              // name
	SumGroupRemoved        = "group.removed"          // name
	SumOverrideSet         = "override.set"           // name
	SumOverrideRemoved     = "override.removed"       // name
	SumOverrideEnabled     = "override.enabled"       // name
	SumOverrideDisabled    = "override.disabled"      // name
	SumOverrideMoved       = "override.moved"         // name, to
	SumModeSet             = "mode.set"               // mode
	SumNetPolicySet        = "netpolicy.set"          // name
	SumNetPolicyRemoved    = "netpolicy.removed"      // name
	SumNodesImported       = "nodes.imported"         // count
	SumNodesRemoved        = "nodes.removed"          // count
	SumNodesLocated        = "nodes.located"          //
	SumNickname            = "node.nickname"          // name, nickname
	SumNicknameCleared     = "node.nickname_clear"    // name
	SumViaSet              = "node.via"               // name, via
	SumViaDirect           = "node.via_direct"        // name
	SumProfileReplaced     = "profile.replaced"       //
	SumProfileValid        = "profile.valid"          //
	SumProfileClash        = "profile.clash"          //
	SumProfileSurge        = "profile.surge"          //
	SumRestoreValid        = "restore.valid"          //
	SumRestoreUnchanged    = "restore.unchanged"      //
	SumRestored            = "restore.done"           //
	SumRuleAdded           = "rule.added"             // rule, pos
	SumRuleAddedReplacing  = "rule.added_replacing"   // rule, pos, replaced
	SumRuleMoved           = "rule.moved"             // rule, to
	SumRuleRemoved         = "rule.removed"           // rule
	SumRuleReplaced        = "rule.replaced"          // index, old, rule
	SumRuleUnchanged       = "rule.unchanged"         // index
	SumRuleListAdded       = "rulelist.added"         // name, rules, kind, via
	SumRuleListAddedKind   = "rulelist.added_kind"    // name, kind, via
	SumRuleListSubscribed  = "rulelist.subscribed"    // name
	SumRuleListsRemoved    = "rulelist.removed"       // names
	SumRuleListsUpdated    = "rulelist.updated"       //
	SumSettingsSaved       = "settings.saved"         //
	SumSettingsLoginOn     = "settings.login_on"      // saved; opens at login
	SumSettingsLoginOff    = "settings.login_off"     // saved; does not open at login
	SumSettingsUnchanged   = "settings.unchanged"     //
	SumSiteCategory        = "site.category"          // category, via
	SumSiteCategoryClear   = "site.category_clear"    // category
	SumSiteDomain          = "site.domain"            // domain, via
	SumSiteDomainClear     = "site.domain_clear"      // domain
	SumSiteList            = "site.list"              // list, via
	SumSiteListOff         = "site.list_off"          // list
	SumSiteFinal           = "site.final"             // via
	SumSubAdded            = "sub.added"              // name
	SumSubAddedNodes       = "sub.added_nodes"        // name, count
	SumSubChanged          = "sub.changed"            // name
	SumSubChangedRenamed   = "sub.changed_renamed"    // name, count
	SumSubsRemoved         = "sub.removed"            // names
	SumLinesAll            = "lines.all"              // every line again
	SumLinesManual         = "lines.manual"           // only the lines added by hand
	SumLinesManualMoved    = "lines.manual_moved"     // node: ... and the main group moved to it
	SumLinesSub            = "lines.sub"              // name: only the lines of this subscription
	SumLinesSubMoved       = "lines.sub_moved"        // name, node
	SumLinesSubOn          = "lines.sub_on"           // name: this subscription's lines are in again
	SumLinesSubOff         = "lines.sub_off"          // name: this subscription's lines are left out
	SumLinesSubOffMoved    = "lines.sub_off_moved"    // name, node
	SumLinesManualOn       = "lines.manual_on"        // the lines added by hand are in again
	SumLinesManualOff      = "lines.manual_off"       // the lines added by hand are left out
	SumLinesManualOffMoved = "lines.manual_off_moved" // node
	SumSubsUpdated         = "sub.updated"            //
	SumSysProxyOn          = "sysproxy.on"            // addr
	SumSysProxyOff         = "sysproxy.off"           //
	SumTUNOn               = "tun.on"                 //
	SumTUNOff              = "tun.off"                //
	SumTUNFallback         = "tun.fallback"           //
	SumRuleAddedTemp       = "rule.added_temp"        // rule: a temporary rule, before the person's rules
	SumModuleAdded         = "module.added"           // name, rules
	SumModuleUpdated       = "module.updated"         // name, rules
	SumModuleEnabled       = "module.enabled"         // name
	SumModuleDisabled      = "module.disabled"        // name
	SumModuleRemoved       = "module.removed"         // name
	SumModuleSet           = "module.set"             // name
	SumTempExtended        = "temp.extended"          // subject, until
	SumTempRemoved         = "temp.removed"           // subject
	// The embedded tailnet (profile tailscale) and its Taildrop.
	SumTailscaleExitNode    = "tailscale.exit_node"     // peer: the tailnet's exit node is now peer
	SumTailscaleExitNodeOff = "tailscale.exit_node_off" // the tailnet uses no exit node
	SumTailscaleLogin       = "tailscale.login"         // the tailnet logs in (with a saved key, or waits for the login page)
	SumTailscaleLogout      = "tailscale.logout"        // this computer left the tailnet
	SumTailscaleSettings    = "tailscale.settings"      // the profile's tailscale block was saved
	SumTailscaleOff         = "tailscale.off"           // the profile's tailscale block was removed (the node's identity stays)
	SumTaildropSent         = "taildrop.sent"           // name, peer
	SumTaildropDeleted      = "taildrop.deleted"        // name
	SumTaildropCancelled    = "taildrop.cancelled"      // name
)

// SumArgNewGroup is an optional value of any summary: the change made this
// policy group for the choice (the English text ends "(new group ...)").
// A Change's Selected, when set, likewise adds that a group now uses a
// line the change picked by itself ("; <group> now uses <member>").
const SumArgNewGroup = "new_group"

// SumArgUntil is an optional value of a summary: the change is temporary
// and ends at this time (RFC 3339); the English text ends "until ...".
const SumArgUntil = "until"

// Summaries lists every summary code with the names of its values.
var Summaries = map[string][]string{
	SumAppFollow: {"app"}, SumAppRoute: {"app", "via"},
	SumConnClosed: {"id"}, SumConnClosedAll: nil,
	SumCoreStarted: {"listen"}, SumCoreStartedProxy: {"listen"}, SumCoreStopped: nil, SumCoreStoppedProxy: nil,
	SumDeviceFollow: {"ip"}, SumDeviceRoute: {"ip", "via"},
	SumGatewayOn: {"interfaces"}, SumGatewayOff: nil,
	SumGroupSelected: {"group", "member"}, SumGroupSet: {"name"}, SumGroupRemoved: {"name"},
	SumOverrideSet: {"name"}, SumOverrideRemoved: {"name"}, SumOverrideEnabled: {"name"}, SumOverrideDisabled: {"name"}, SumOverrideMoved: {"name", "to"},
	SumModeSet:      {"mode"},
	SumNetPolicySet: {"name"}, SumNetPolicyRemoved: {"name"},
	SumNodesImported: {"count"}, SumNodesRemoved: {"count"}, SumNodesLocated: nil,
	SumNickname: {"name", "nickname"}, SumNicknameCleared: {"name"},
	SumViaSet: {"name", "via"}, SumViaDirect: {"name"},
	SumProfileReplaced: nil, SumProfileValid: nil, SumProfileClash: nil, SumProfileSurge: nil,
	SumRestoreValid: nil, SumRestoreUnchanged: nil, SumRestored: nil,
	SumRuleAdded: {"rule", "pos"}, SumRuleAddedReplacing: {"rule", "pos", "replaced"},
	SumRuleMoved: {"rule", "to"}, SumRuleRemoved: {"rule"},
	SumRuleReplaced: {"index", "old", "rule"}, SumRuleUnchanged: {"index"},
	SumRuleListAdded: {"name", "rules", "kind", "via"}, SumRuleListAddedKind: {"name", "kind", "via"},
	SumRuleListsRemoved: {"names"}, SumRuleListsUpdated: nil,
	SumRuleListSubscribed: {"name"},
	SumSettingsSaved:      nil, SumSettingsLoginOn: nil, SumSettingsLoginOff: nil, SumSettingsUnchanged: nil,
	SumSiteCategory: {"category", "via"}, SumSiteCategoryClear: {"category"},
	SumSiteDomain: {"domain", "via"}, SumSiteDomainClear: {"domain"},
	SumSiteList: {"list", "via"}, SumSiteListOff: {"list"}, SumSiteFinal: {"via"},
	SumSubAdded: {"name"}, SumSubAddedNodes: {"name", "count"},
	SumSubChanged: {"name"}, SumSubChangedRenamed: {"name", "count"},
	SumSubsRemoved: {"names"}, SumSubsUpdated: nil,
	SumLinesAll: nil, SumLinesManual: nil, SumLinesManualMoved: {"node"}, SumLinesSub: {"name"}, SumLinesSubMoved: {"name", "node"},
	SumLinesSubOn: {"name"}, SumLinesSubOff: {"name"}, SumLinesSubOffMoved: {"name", "node"},
	SumLinesManualOn: nil, SumLinesManualOff: nil, SumLinesManualOffMoved: {"node"},
	SumSysProxyOn: {"addr"}, SumSysProxyOff: nil,
	SumTUNOn: nil, SumTUNOff: nil, SumTUNFallback: nil,
	SumRuleAddedTemp: {"rule"},
	SumModuleAdded:   {"name", "rules"}, SumModuleUpdated: {"name", "rules"}, SumModuleEnabled: {"name"},
	SumModuleDisabled: {"name"}, SumModuleRemoved: {"name"}, SumModuleSet: {"name"}, SumTempExtended: {"subject", "until"}, SumTempRemoved: {"subject"},
	SumTailscaleExitNode: {"peer"}, SumTailscaleExitNodeOff: nil, SumTailscaleLogin: nil, SumTailscaleLogout: nil,
	SumTailscaleSettings: nil, SumTailscaleOff: nil,
	SumTaildropSent: {"name", "peer"}, SumTaildropDeleted: {"name"}, SumTaildropCancelled: {"name"},
}

// Reason codes say which known problem an error, or a stored last_error,
// is: Error.reason_code (or last_error_code) with reason_args. The error
// code (error) stays the broad category that sets the CLI's exit code.
const (
	ReasonSubHTTP           = "sub.http"                   // status: an HTTP status code
	ReasonSubFormat         = "sub.format"                 //
	ReasonSubNetwork        = "sub.network"                //
	ReasonSubExists         = "sub.exists"                 // name
	ReasonPortBusy          = "core.port_busy"             // addr
	ReasonSysProxyNA        = "sysproxy.na"                //
	ReasonGroupInUse        = "group.in_use"               // name, count; details list the references
	ReasonGroupNotFound     = "group.not_found"            // name
	ReasonNodeNotFound      = "node.not_found"             // name
	ReasonViaCycle          = "node.via_cycle"             //
	ReasonRuleListFetch     = "rulelist.fetch"             //
	ReasonRuleListExists    = "rulelist.exists"            // name
	ReasonCoreNotRunning    = "core.not_running"           //
	ReasonProfileConflict   = "profile.conflict"           //
	ReasonModuleFetch       = "module.fetch"               // the module's address could not be read
	ReasonModuleInvalid     = "module.invalid"             // it is not a module Linker can use
	ReasonSecretPlaceholder = "profile.secret_placeholder" // name: saved with a hidden secret it has no original for
	// Latency test failures (NodeDelay.error_code, core.Delay.error_code).
	ReasonDelayTimeout = "delay.timeout" // no answer in time
	ReasonDelayRefused = "delay.refused" // the server refused the connection
	ReasonDelayDNS     = "delay.dns"     // a name could not be resolved
	ReasonDelayTLS     = "delay.tls"     // the TLS handshake failed
	ReasonDelayClosed  = "delay.closed"  // the server closed the connection
	ReasonDelayFailed  = "delay.failed"  // another failure; error has the details
	// Connection failures (Request.error_code), as the core reports them
	// (core.ReasonConn*).
	ReasonConnTimeout     = "conn.timeout"     // no answer in time
	ReasonConnRefused     = "conn.refused"     // the server refused the connection
	ReasonConnDNS         = "conn.dns"         // a name could not be resolved
	ReasonConnTLS         = "conn.tls"         // the TLS handshake failed
	ReasonConnClosed      = "conn.closed"      // the connection was closed
	ReasonConnUnreachable = "conn.unreachable" // no route to the server
	ReasonConnFailed      = "conn.failed"      // another failure
	// Update download failures (UpdateInfo.download_error_code).
	ReasonUpdateNetwork  = "update.network"  // the download host could not be reached or the transfer broke off
	ReasonUpdateServer   = "update.server"   // the server answered with an error
	ReasonUpdateChecksum = "update.checksum" // the file did not match the release's SHA256SUMS
	// Settings refused.
	ReasonListenInvalid  = "settings.listen_invalid"   // setting, addr: not host:port with an IP host and a port 1-65535
	ReasonListenConflict = "settings.listen_conflict"  // setting, other, port: two of Linker's ports on one port number
	ReasonListenNotLocal = "settings.listen_not_local" // setting, addr: an extra port off loopback while LAN access is off
	ReasonTUNStack       = "settings.tun_stack"        // value: not system, gvisor or mixed
	ReasonTUNMTU         = "settings.tun_mtu"          // value, min, max: out of range
	// fake_ip_filter refused: too many entries, one Linker cannot read, or
	// a rule-set: the profile does not have.
	ReasonFakeIPFilterTooMany = "settings.fake_ip_filter_too_many" // count, max
	ReasonFakeIPFilterEntry   = "settings.fake_ip_filter_entry"    // entry
	ReasonFakeIPFilterRuleSet = "settings.fake_ip_filter_rule_set" // entry, name
	// The embedded tailnet. The profile's tailscale block refused
	// (profile.TailscaleError: "tailscale." + its code):
	ReasonTailscaleNameInvalid  = "tailscale.name_invalid"  // value
	ReasonTailscaleExternalMode = "tailscale.external_mode" // with tun_preserve_tailscale
	ReasonTailscaleControlURL   = "tailscale.control_url"   // value
	ReasonTailscaleHostname     = "tailscale.hostname"      // value
	ReasonTailscaleExitConflict = "tailscale.exit_conflict" // exit_node with advertise_exit_node
	ReasonTailscaleRoute        = "tailscale.route"         // value
	ReasonTailscaleDefaultRoute = "tailscale.default_route" // value
	ReasonTailscaleTag          = "tailscale.tag"           // value
	ReasonTailscalePort         = "tailscale.port"          // value
	ReasonTailscalePortReserved = "tailscale.port_reserved" // value, setting
	ReasonTailscaleTaildropDir  = "tailscale.taildrop_dir"  // value
	// Running it:
	ReasonTailscaleNotConfigured  = "tailscale.not_configured"  // the profile has no tailscale block
	ReasonTailscaleNotBuilt       = "tailscale.not_built"       // this build has no Tailscale
	ReasonTailscaleUnsupported    = "tailscale.unsupported"     // the core in use cannot drive it (an older Linker Helper)
	ReasonTailscaleExternalClient = "tailscale.external_client" // iface: a Tailscale app runs on this computer (enhanced mode)
	ReasonTailscaleNotRunning     = "tailscale.not_running"     // Linker is off, so the tailnet is too
	ReasonTailscaleNeedsLogin     = "tailscale.needs_login"     // not logged in yet
	ReasonTailscalePeerUnknown    = "tailscale.peer_unknown"    // peer
	ReasonTailscalePeerAmbiguous  = "tailscale.peer_ambiguous"  // peer
	ReasonTailscaleNotExitNode    = "tailscale.not_exit_node"   // peer: it does not offer to be an exit node
	ReasonTaildropNotFound        = "taildrop.not_found"        // name
	ReasonTaildropNoSpace         = "taildrop.no_space"         // dir: no room to move a received file there
)

// Reasons lists every reason code with the names of its values.
var Reasons = map[string][]string{
	ReasonSubHTTP: {"status"}, ReasonSubFormat: nil, ReasonSubNetwork: nil, ReasonSubExists: {"name"},
	ReasonPortBusy: {"addr"}, ReasonSysProxyNA: nil,
	ReasonGroupInUse: {"name", "count"}, ReasonGroupNotFound: {"name"}, ReasonNodeNotFound: {"name"},
	ReasonViaCycle: nil, ReasonRuleListFetch: nil, ReasonRuleListExists: {"name"},
	ReasonCoreNotRunning: nil, ReasonProfileConflict: nil, ReasonSecretPlaceholder: {"name"}, ReasonModuleFetch: nil, ReasonModuleInvalid: nil,
	ReasonDelayTimeout: nil, ReasonDelayRefused: nil, ReasonDelayDNS: nil, ReasonDelayTLS: nil, ReasonDelayClosed: nil, ReasonDelayFailed: nil,
	ReasonConnTimeout: nil, ReasonConnRefused: nil, ReasonConnDNS: nil, ReasonConnTLS: nil, ReasonConnClosed: nil, ReasonConnUnreachable: nil, ReasonConnFailed: nil,
	ReasonUpdateNetwork: nil, ReasonUpdateServer: nil, ReasonUpdateChecksum: nil,
	ReasonListenInvalid: {"setting", "addr"}, ReasonListenConflict: {"setting", "other", "port"}, ReasonListenNotLocal: {"setting", "addr"},
	ReasonTUNStack: {"value"}, ReasonTUNMTU: {"value", "min", "max"},
	ReasonFakeIPFilterTooMany: {"count", "max"}, ReasonFakeIPFilterEntry: {"entry"}, ReasonFakeIPFilterRuleSet: {"entry", "name"},
	ReasonTailscaleNameInvalid: {"value"}, ReasonTailscaleExternalMode: nil, ReasonTailscaleControlURL: {"value"}, ReasonTailscaleHostname: {"value"},
	ReasonTailscaleExitConflict: nil, ReasonTailscaleRoute: {"value"}, ReasonTailscaleDefaultRoute: {"value"}, ReasonTailscaleTag: {"value"},
	ReasonTailscalePort: {"value"}, ReasonTailscalePortReserved: {"value", "setting"}, ReasonTailscaleTaildropDir: {"value"},
	ReasonTailscaleNotConfigured: nil, ReasonTailscaleNotBuilt: nil, ReasonTailscaleUnsupported: nil, ReasonTailscaleExternalClient: {"iface"},
	ReasonTailscaleNotRunning: nil, ReasonTailscaleNeedsLogin: nil,
	ReasonTailscalePeerUnknown: {"peer"}, ReasonTailscalePeerAmbiguous: {"peer"}, ReasonTailscaleNotExitNode: {"peer"},
	ReasonTaildropNotFound: {"name"}, ReasonTaildropNoSpace: {"dir"},
}
