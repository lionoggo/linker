import Foundation
import Linkerkit

/// The daemon's HTTP API (docs/api.md), served in process by Linkerkit.
/// Calls block: use them off the main thread.
final class LinkerClient {
    private let manager: LinkerkitManager
    private let decoder: JSONDecoder = {
        let d = JSONDecoder()
        d.keyDecodingStrategy = .convertFromSnakeCase
        return d
    }()
    private let encoder: JSONEncoder = {
        let e = JSONEncoder()
        e.keyEncodingStrategy = .convertToSnakeCase
        return e
    }()

    private static let lock = NSLock()
    private static var opened: LinkerClient?

    /// The process's one Linker, opened on first use. The app's screens and
    /// its Shortcuts actions share it: two would be two daemons on the
    /// same files.
    static func shared() throws -> LinkerClient {
        lock.lock()
        defer { lock.unlock() }
        if let opened { return opened }
        let client = try open()
        opened = client
        return client
    }

    /// Opens Linker in the shared directory. In the Simulator, which runs no
    /// Network Extensions, the core runs in the app with a local proxy on
    /// 127.0.0.1 (Shared.simulatorProxyPort) instead of the VPN.
    private static func open() throws -> LinkerClient {
        var error: NSError?
        let dir = Shared.directory.path
        // A new profile starts with this country's rules.
        LinkerkitSetSystemRegion(Locale.current.region?.identifier ?? "", Locale.preferredLanguages.joined(separator: ","))
        #if targetEnvironment(simulator)
        let manager = LinkerkitNewInProcessManager(dir, Int32(Shared.simulatorProxyPort), &error)
        #else
        let manager = LinkerkitNewManager(dir, VPNController(), &error)
        #endif
        if let error { throw error }
        guard let manager else { throw APIError(error: "internal", message: "Linker did not open") }
        return LinkerClient(manager: manager)
    }

    init(manager: LinkerkitManager) {
        self.manager = manager
    }

    func get<T: Decodable>(_ path: String, as type: T.Type = T.self) throws -> T {
        try call("GET", path, body: nil, as: type)
    }

    @discardableResult
    func post(_ path: String, _ body: some Encodable) throws -> Change {
        try post(path, body, as: Change.self)
    }

    func post<T: Decodable>(_ path: String, _ body: some Encodable, as type: T.Type) throws -> T {
        try call("POST", path, body: try encoder.encode(body), as: type)
    }

    /// PATCH: changes only the fields in body (PATCH /v1/settings).
    @discardableResult
    func patch(_ path: String, _ body: some Encodable) throws -> Change {
        try call("PATCH", path, body: try encoder.encode(body), as: Change.self)
    }

    private func call<T: Decodable>(_ method: String, _ path: String, body: Data?, as type: T.Type) throws -> T {
        let response = try manager.call(method, path: path, body: body)
        let data = response.body ?? Data()
        guard (200 ..< 300).contains(response.status) else {
            if let e = try? decoder.decode(APIError.self, from: data) { throw e }
            throw APIError(error: "http", message: "HTTP \(response.status)")
        }
        return try decoder.decode(T.self, from: data)
    }

    /// The network may have changed: Linker reads it again (network
    /// policies, SUBNET rules). Does not block.
    func networkChanged() {
        manager.networkChanged()
    }

    func close() {
        try? manager.close()
    }
}

// MARK: API types (the parts the app uses)

struct APIError: LocalizedError, Decodable {
    var error: String
    var message: String
    var suggestion: String?
    /// Which known problem this is, for the person's language (Words).
    var reasonCode: String?
    var reasonArgs: [String: String]?

    init(error: String, message: String, suggestion: String? = nil) {
        self.error = error
        self.message = message
        self.suggestion = suggestion
    }

    /// The problem in the person's language when the code is known, else
    /// the daemon's message; then the next step.
    var errorDescription: String? {
        if let known = Words.reason(reasonCode, reasonArgs) {
            if let hint = known.hint, !hint.isEmpty { return "\(known.text)\n\(hint)" }
            return known.text
        }
        if let suggestion, !suggestion.isEmpty { return "\(message)\n\(suggestion)" }
        return message
    }
}

/// POST /v1/nodes/import.
struct ImportResult: Decodable {
    var imported: [String]
    var selected: Change.Selection?
}

struct Change: Decodable {
    var summary: String?
    var summaryCode: String?
    var summaryArgs: [String: String]?
    var warnings: [String]?
    /// Set when the change picked a line on its own.
    var selected: Selection?
    /// The profile's revision after the change, and the recovery point
    /// saved just before it (when one was): what an Undo restores.
    var revision: String?
    var backupId: String?

    struct Selection: Decodable {
        var group: String
        var member: String
    }

    /// What the change did, in the person's language when the code is known.
    var text: String {
        Words.change(summaryCode, summaryArgs) ?? summary ?? ""
    }
}

struct Status: Decodable {
    var running: Bool
    var mode: String
    var nodes: Int?
    var groups: [GroupState]?
    var lastError: String?
    /// Which known problem lastError is, for the person's language (Words).
    var lastErrorCode: String?
    var lastErrorArgs: [String: String]?
    var warnings: [String]?
    /// Names people gave lines, by line.
    var nicknames: [String: String]?
    /// The accent colour chosen in Linker's settings (mist, sage, mint,
    /// clay or mono), shared with the desktop app; nil from an older Linker.
    var accent: String?
}

struct GroupState: Decodable, Identifiable {
    var name: String
    var type: String // select, url-test, fallback, load-balance, smart
    var strategy: String?
    var members: [String]
    var selected: String
    /// The member traffic actually uses after following nested groups.
    var now: String?
    /// Fallback members that are down, with the reason.
    var unhealthy: [String: String]?
    /// A smart group's member scores.
    var scores: [String: MemberScore]?
    /// A smart group's latest move to another member.
    var lastSwitch: GroupSwitch?
    var id: String { name }
}

struct MemberScore: Decodable {
    var score: Int
    /// The share of recent results that worked, as it is (not smoothed).
    var successRate: Double
    /// The average time of the results that worked; nil when none did.
    var latencyMs: Int?
    var samples: Int
    /// Too few recent results for successRate to mean much.
    var few: Bool?
    var down: Bool?
    /// Why it is down: "failures" or "check".
    var downReason: String?
    /// Real connection failures in a row.
    var failures: Int?
}

struct GroupSwitch: Decodable {
    var from: String
    var to: String
    var reason: String
    var failover: Bool?
    var at: String
}

/// GET /v1/nodes, the parts the app shows.
struct NodeList: Decodable {
    var nodes: [NodeBrief]
}

struct NodeBrief: Decodable {
    var name: String
    var type: String
    /// "profile" or "subscription:<name>".
    var source: String?
    var transport: Transport?
    var tls: TLS?

    struct Transport: Decodable { var type: String? }
    struct TLS: Decodable { var reality: Ignored? }

    /// "vless · grpc · reality", as the desktop's member subtitle.
    var summary: String {
        var parts = [type]
        if let t = transport?.type, !t.isEmpty { parts.append(t) }
        if tls?.reality != nil { parts.append("reality") }
        return parts.joined(separator: " · ")
    }
}

struct Traffic: Decodable {
    var running: Bool
    var upBps: Int64
    var downBps: Int64
    /// Bytes since Linker started.
    var upTotal: Int64?
    var downTotal: Int64?
    var connections: Int
    /// One point a second, oldest first (Home's sparkline).
    var history: [TrafficPoint]?
}

struct TrafficPoint: Decodable {
    var up: Int64
    var down: Int64
}

struct RequestList: Decodable {
    var requests: [RequestEntry]
}

struct RequestEntry: Decodable, Identifiable {
    var id: String
    var host: String
    var rule: String
    var chain: [String]?
    var upload: Int64
    var download: Int64
    var via: String?
    var active: Bool?
    var error: String?
    var destIp: String?
    var destPort: String?
    var network: String?
    var inbound: String?
    var start: String?
    var end: String?

    /// active, closed or failed (the desktop's stateOf).
    var state: String {
        if let error, !error.isEmpty { return "failed" }
        return active == true ? "active" : "closed"
    }

    /// The line it left from: the last hop of the chain.
    var line: String { chain?.last ?? "" }

    /// How long it was (or has been) open: "850 ms", "12 s", "3 min 4 s".
    var duration: String {
        let parse = { (s: String?) -> Date? in
            guard let s else { return nil }
            let f = ISO8601DateFormatter()
            f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
            return f.date(from: s) ?? ISO8601DateFormatter().date(from: s)
        }
        guard let from = parse(start) else { return "—" }
        let s = max(0, (parse(end) ?? Date()).timeIntervalSince(from))
        if s < 1 { return "\(Int((s * 1000).rounded())) ms" }
        if s < 60 { return s < 10 ? String(format: "%.1f s", s) : "\(Int(s)) s" }
        if s < 3600 { return "\(Int(s) / 60) min \(Int(s) % 60) s" }
        return "\(Int(s) / 3600) h \(Int(s) % 3600 / 60) min"
    }
}

struct CloseRequest: Encodable {
    var id: String
}

struct TestResult: Decodable {
    var results: [Delay]
}

struct Delay: Decodable {
    var name: String
    var ms: Int?
    var error: String?
    /// When it was measured (ISO 8601); older than a day is shown greyed.
    var at: String?
    /// What kind of failure error is (delay.timeout, ...).
    var errorCode: String?
}

struct SelectRequest: Encodable {
    var group: String
    var member: String
}

struct ModeRequest: Encodable {
    var mode: String
}

/// POST /v1/route/explain: which rule and line a site would use. No app:
/// on iPhone the tunnel is not told which app made a connection.
struct ExplainRequest: Encodable {
    var host: String
}

/// What /v1/route/explain answers (the fields the app shows).
struct Explanation: Decodable {
    var mode: String
    /// The matching rule; none in Global or Direct mode.
    var rule: String?
    var policy: String
    /// policy → chosen member → … → line.
    var chain: [String]?
    var node: String?
    /// Earlier rules (GEOIP, GEOSITE, RULE-SET) only checked live.
    var uncertain: [Ignored]?
}

/// POST /v1/groups/add-auto: an automatic group (fastest line) in the main
/// group, or the main group back when it was made automatic itself.
struct AddAutoRequest: Encodable {
    var name: String
}

/// POST /v1/profile/restore/preview: a recovery point, only while the
/// profile is still at expectRevision (nothing changed since).
struct RestoreSource: Encodable {
    var backupId: String
    var expectRevision: String?
}

struct RestorePreview: Decodable {
    var previewId: String
    var canApply: Bool
    var issues: [String]?
}

/// POST /v1/profile/restore: applies a preview.
struct RestoreApply: Encodable {
    var previewId: String
}

/// PATCH /v1/settings with only the accent colour.
struct AccentPatch: Encodable {
    var accent: String
}

struct TestRequest: Encodable {
    var group: String?
    var names: [String]?
}

/// GET /v1/delays: the last test of each line, kept across restarts.
struct DelayCache: Decodable {
    var delays: [String: Cached]

    struct Cached: Decodable {
        var ms: Int?
        var error: String?
        var errorCode: String?
        var at: String?
    }
}

/// GET /v1/regions: where each line's real exit is.
struct RegionInfo: Decodable {
    var country: String?
    var city: String?
    var ip: String?
}

struct NicknameRequest: Encodable {
    var name: String
    var nickname: String
}

struct ImportRequest: Encodable {
    var text: String
}

struct SubscriptionAdd: Encodable {
    var name: String
    var url: String
    var group: String
    var interval: String
    var update: Bool
}

/// One entry of GET /v1/subscriptions. The URL comes masked
/// (scheme://host/…): the app never needs the secret part.
struct SubscriptionInfo: Decodable, Identifiable {
    var name: String
    var url: String
    var interval: String?
    var filter: String?
    var exclude: String?
    var rename: [Ignored]?
    var flag: Bool?
    var nodes: Int
    var updatedAt: String?
    var lastError: String?
    var lastErrorCode: String?
    var lastErrorArgs: [String: String]?
    var failures: Int?
    var usage: SubscriptionUsage?

    var id: String { name }

    /// Filtered, renamed or flagged by the person.
    var customized: Bool {
        !(filter ?? "").isEmpty || !(exclude ?? "").isEmpty || !(rename ?? []).isEmpty || flag == true
    }
}

/// The plan as the provider reports it.
struct SubscriptionUsage: Decodable {
    var used: Int64
    var total: Int64
    var remaining: Int64
    var expire: String?
    var daysLeft: Int?
    var alert: String?
}

/// One result of POST /v1/subscriptions/update.
struct SubscriptionUpdateResult: Decodable {
    var name: String
    var nodes: Int
    var error: String?
    var errorCode: String?
    var errorArgs: [String: String]?
}

/// Names to act on; nil means all.
struct NamesRequest: Encodable {
    var names: [String]?
}

/// A JSON value the app does not read.
struct Ignored: Decodable {}

struct Empty: Encodable {}

/// GET /v1/rules: the rules in the order they are checked.
struct RuleList: Decodable {
    var rules: [RuleInfo]
    /// Rules overrides add, each with the index in rules it goes before
    /// (rules.count: at the end). Absent when there are none.
    var overrides: [OverrideRuleInfo]?
}

/// A rule an override adds: read only, edited in its override.
struct OverrideRuleInfo: Decodable {
    var type: String
    var value: String?
    var policy: String
    var line: String
    var conditions: [Ignored]?
    var override: String
    var before: Int
    /// Why the rule cannot be read, when it cannot.
    var error: String?
}

/// GET /v1/overrides: the profile's overrides in the order they apply.
/// Read only on the phone (edited in Linker on a computer); never asked
/// with secrets=true.
struct OverrideList: Decodable {
    var overrides: [OverrideInfo]
}

struct OverrideInfo: Decodable, Identifiable {
    var name: String
    /// "all" or "subscription:<name>".
    var scope: String
    /// Absent means on.
    var enabled: Bool?
    /// On, and its subscription (for a subscription scope) exists.
    var active: Bool?
    var rules: Rules?
    var nodes: Nodes?
    var groups: Groups?
    var warnings: [OverrideWarning]?

    var id: String { name }
    var on: Bool { enabled != false }

    struct Rules: Decodable {
        var prepend: [String]?
        var append: [String]?
        var delete: [String]?
    }

    struct Nodes: Decodable {
        var remove: [String]?
        var patch: [Ignored]?
        var add: [Ignored]?
    }

    struct Groups: Decodable {
        var prepend: [Ignored]?
        var append: [Ignored]?
        var delete: [String]?
        var members: [String: Ignored]?
    }
}

struct OverrideWarning: Decodable {
    /// override.no_match, ...
    var code: String
    var text: String
    var node: String?
}

struct RuleInfo: Decodable {
    var type: String
    var value: String?
    var policy: String
    var line: String
    var conditions: [Ignored]?
    /// Where it comes from: manual, final, module, device, temporary, ...
    var source: String?
    var error: String?
    /// The override that takes this rule out of the rules in force.
    var removedBy: String?
}

/// GET /v1/modules.
struct ModuleList: Decodable {
    var modules: [ModuleInfo]
}

struct ModuleInfo: Decodable {
    var name: String
    var description: String?
    /// The module's address (masked) when remote.
    var source: String
    var remote: Bool
    var enabled: Bool
    var via: String
    var rules: [String]
    var hosts: Int
    var dnsPolicy: Int
    var skipped: [ModuleSkip]?
    var leftOut: [String]?
    var lastError: String?
    var update: Ignored?
}

/// A part of a module Linker did not take, and why.
struct ModuleSkip: Decodable {
    var section: String
    var line: Int?
    var lines: Int?
    var code: String
    var key: String?
    var reason: String?

    /// "[Script] line 12: …", as the desktop's skipText.
    var text: String {
        let where_: String
        if let line, line > 0 {
            where_ = Words.ui("mod.skip.line", ["section": section, "line": String(line)])
        } else if let lines, lines > 0 {
            where_ = Words.ui("mod.skip.lines", ["section": section, "n": String(lines)])
        } else {
            where_ = "[\(section)]"
        }
        let why = Words.text("mod.reason.\(code)", ["key": key ?? ""]) ?? reason ?? code
        return "\(where_): \(why)"
    }
}

// MARK: Sites & services (GET /v1/sites, POST /v1/sites/route, /v1/rulelists)

/// Where traffic for a kind of site, a site or a rule list goes: off (no
/// rule of its own), proxy (the Home choice), auto, a country code,
/// node:<name>, direct, reject or custom.
struct SitesInfo: Decodable {
    var categories: [SiteCategoryInfo]
    var sites: [SiteRuleInfo]
    var lists: [RuleListInfo]
    var `final`: SiteRouteInfo
}

struct SiteRouteInfo: Decodable {
    var route: String
    var policy: String?
    /// The enabled module whose rules decide this first.
    var overriddenBy: String?
}

struct SiteCategoryInfo: Decodable, Identifiable {
    var id: String
    var route: String
    var policy: String?
    var overriddenBy: String?
}

struct SiteRuleInfo: Decodable, Identifiable {
    var domain: String
    /// Only this name; otherwise subdomains match too.
    var exact: Bool?
    var route: String
    var policy: String?
    var overriddenBy: String?
    var id: String { "\(domain):\(exact == true)" }
}

struct RuleListInfo: Decodable, Identifiable {
    var name: String
    var url: String
    var rules: Int?
    var updatedAt: String?
    var error: String?
    var route: String
    var policy: String?
    var overriddenBy: String?
    var id: String { name }
}

/// POST /v1/sites/route: one of category, domain, list or final.
struct SiteRouteRequest: Encodable {
    var category: String?
    var domain: String?
    var list: String?
    var `final`: Bool?
    var exact: Bool?
    var via: String
}

/// POST /v1/rulelists.
struct RuleListAdd: Encodable {
    var url: String
    var via: String
}

/// One list's result from POST /v1/rulelists/update.
struct RuleListUpdateResult: Decodable {
    var name: String
    var rules: Int?
    var error: String?
}

// MARK: Data usage (GET /v1/stats, GET /v1/stats/series)

/// Data used per day (the last N days) and per month, oldest first.
struct UsageInfo: Decodable {
    var days: [UsageDay]
    var months: [UsageDay]
}

/// One day (2006-01-02) or month (2006-01), split by line (vias).
struct UsageDay: Decodable {
    var date: String
    var up: Int64
    var down: Int64
    var vias: [UsageItem]?
}

struct UsageItem: Decodable {
    var name: String
    var up: Int64
    var down: Int64
}

/// Data used over time by line: buckets are hours of today
/// (2006-01-02T15) or days (2006-01-02), oldest first; total and each
/// item's series line up with them. Items are largest first, then at most
/// one with other: true (the rest).
struct UsageSeries: Decodable {
    var by: String
    var range: String
    var buckets: [String]
    var total: [UsagePoint]
    var up: Int64
    var down: Int64
    var items: [UsageSeriesItem]
}

struct UsagePoint: Decodable {
    var up: Int64
    var down: Int64
}

struct UsageSeriesItem: Decodable {
    var name: String
    var label: String?
    var up: Int64
    var down: Int64
    var series: [UsagePoint]
    var other: Bool?
}
