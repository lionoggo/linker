import Foundation
import Network
import SwiftUI
import WidgetKit

/// The app's state: what the daemon reports, refreshed while the app is in
/// the foreground, and the actions the screens take.
@MainActor
final class AppModel: ObservableObject {
    @Published private(set) var status: Status?
    @Published private(set) var traffic: Traffic?
    @Published private(set) var requests: [RequestEntry] = []
    @Published private(set) var delays: [String: Delay] = [:]
    @Published private(set) var busy = false
    @Published var errorMessage: String?
    @Published private(set) var subscriptions: [SubscriptionInfo]? {
        // Overrides name subscriptions: read them again with the list.
        didSet { loadOverrides() }
    }
    /// Nodes by name, for the policy groups' member subtitles.
    @Published private(set) var nodes: [String: NodeBrief] = [:]
    /// Where each line's real exit is, as Linker measured it.
    @Published private(set) var regions: [String: RegionInfo] = [:]
    @Published private(set) var rules: [RuleInfo]?
    /// Rules overrides add, with where they go (GET /v1/rules).
    @Published private(set) var ruleOverrides: [OverrideRuleInfo] = []
    /// The overrides, read only (edited in Linker on a computer).
    @Published private(set) var overrides: [OverrideInfo]?
    @Published private(set) var modules: [ModuleInfo]?
    /// A short confirmation, shown for a moment (ContentView).
    @Published var notice: String?

    private var client: LinkerClient?
    private var timer: Timer?
    /// Tells Linker when the network changes (it does not poll on phones).
    private let pathMonitor = NWPathMonitor()

    /// The group a beginner's "line" choice controls: the first select
    /// group (web/src/simple.ts does the same).
    var mainGroup: GroupState? {
        status?.groups?.first { $0.type == "select" }
    }

    var running: Bool { status?.running ?? false }

    func open() {
        guard client == nil else { return }
        Task {
            do {
                let opened = try await Task.detached { try LinkerClient.shared() }.value
                client = opened
                pathMonitor.pathUpdateHandler = { _ in opened.networkChanged() }
                pathMonitor.start(queue: DispatchQueue(label: "dev.linker.ios.path"))
                refresh()
            } catch {
                errorMessage = error.localizedDescription
            }
        }
    }

    /// Polls status and traffic once a second while the app is active.
    func setActive(_ active: Bool) {
        timer?.invalidate()
        timer = nil
        guard active else { return }
        open()
        timer = Timer.scheduledTimer(withTimeInterval: 1, repeats: true) { [weak self] _ in
            Task { @MainActor in self?.refresh() }
        }
    }

    func refresh() {
        guard let client else { return }
        Task {
            let result: (Status, Traffic)? = await background {
                (try client.get("/v1/status", as: Status.self), try client.get("/v1/traffic", as: Traffic.self))
            }
            if let result {
                status = result.0
                traffic = result.1
                publishWidgetState()
            }
        }
    }

    private var widgetState: WidgetState?

    /// Tells the widgets and the Control Center control what changed: on or
    /// off, the line Home shows, the mode.
    private func publishWidgetState() {
        guard let status else { return }
        let state = WidgetState(status: status)
        guard state != widgetState else { return }
        widgetState = state
        state.publish()
    }

    /// The open and recent closed requests (the last 1000, as on the
    /// desktop). Polled by the Requests page, so it does not mark the app
    /// busy or report errors.
    func loadRequests() {
        guard let client else { return }
        Task {
            if let list: RequestList = await background({ try client.get("/v1/requests?limit=1000", as: RequestList.self) }) {
                requests = list.requests
            }
        }
    }

    /// Read-only views of the rules and modules (edited on the desktop).
    func loadRules() {
        guard let client else { return }
        Task {
            if let list: RuleList = await background({ try client.get("/v1/rules", as: RuleList.self) }) {
                rules = list.rules
                ruleOverrides = list.overrides ?? []
            }
        }
    }

    /// The overrides, with the subscriptions (Subscriptions screen).
    func loadOverrides() {
        guard let client else { return }
        Task {
            if let list: OverrideList = await background({ try client.get("/v1/overrides", as: OverrideList.self) }) {
                overrides = list.overrides
            }
        }
    }

    func loadModules() {
        guard let client else { return }
        Task {
            if let list: ModuleList = await background({ try client.get("/v1/modules", as: ModuleList.self) }) {
                modules = list.modules
            }
        }
    }

    func closeConnection(_ id: String) {
        perform { client in
            let ch = try client.post("/v1/connections/close", CloseRequest(id: id))
            return { model in
                model.notice = ch.text
                model.loadRequests()
            }
        }
    }

    // MARK: Actions

    func toggle() {
        let path = running ? "/v1/core/stop" : "/v1/core/start"
        perform { client in
            try client.post(path, Empty())
            return nil
        }
    }

    func setMode(_ mode: String) {
        perform { client in
            try client.post("/v1/mode", ModeRequest(mode: mode))
            return nil
        }
    }

    func select(group: String, member: String) {
        perform { client in
            try client.post("/v1/groups/select", SelectRequest(group: group, member: member))
            return nil
        }
    }

    func loadNodes() {
        guard let client else { return }
        Task {
            if let list: NodeList = await background({ try client.get("/v1/nodes", as: NodeList.self) }) {
                nodes = Dictionary(list.nodes.map { ($0.name, $0) }, uniquingKeysWith: { a, _ in a })
            }
        }
    }

    func test(group: String) {
        runTest(TestRequest(group: group))
    }

    /// Tests these lines (the ones the Lines page shows).
    func test(names: [String]) {
        guard !names.isEmpty else { return }
        runTest(TestRequest(names: names))
    }

    private func runTest(_ request: TestRequest) {
        perform { client in
            let result = try client.post("/v1/test", request, as: TestResult.self)
            let now = ISO8601DateFormatter().string(from: .now)
            return { model in
                for var d in result.results {
                    d.at = d.at ?? now
                    model.delays[d.name] = d
                }
            }
        }
    }

    /// The last test of every line, kept across restarts; results already
    /// here (from tests this session) stay.
    func loadDelays() {
        guard let client else { return }
        Task {
            if let cache: DelayCache = await background({ try client.get("/v1/delays?max_age=0", as: DelayCache.self) }) {
                for (name, c) in cache.delays where delays[name] == nil {
                    delays[name] = Delay(name: name, ms: c.ms, error: c.error, at: c.at, errorCode: c.errorCode)
                }
            }
        }
    }

    func loadRegions() {
        guard let client else { return }
        Task {
            if let r: [String: RegionInfo] = await background({ try client.get("/v1/regions", as: [String: RegionInfo].self) }) {
                regions = r
            }
        }
    }

    /// Chooses a line in the main group: "Now using Japan".
    func choose(_ member: String) {
        guard let group = mainGroup, group.selected != member else { return }
        let auto = Words.ui("home.auto")
        let place = status?.groups?.contains(where: { $0.name == member && $0.type == "url-test" }) == true
            ? auto
            : placeOf(member, country: regions[member]?.country, city: regions[member]?.city).place
        perform { client in
            try client.post("/v1/groups/select", SelectRequest(group: group.name, member: member))
            return { model in model.notice = Words.ui("loc.switched", ["place": place]) }
        }
    }

    /// Names a line; an empty name removes the nickname.
    func setNickname(_ name: String, _ nickname: String) {
        perform { client in
            let ch = try client.post("/v1/nodes/nickname", NicknameRequest(name: name, nickname: nickname))
            return { model in model.notice = ch.text }
        }
    }

    /// Share links, a base64 list or a Clash/Surge config pasted as text;
    /// says how many lines came in and which one Linker chose, as the
    /// desktop's import dialog does.
    func importText(_ text: String, done: @escaping @MainActor () -> Void = {}) {
        perform { client in
            let result = try client.post("/v1/nodes/import", ImportRequest(text: text), as: ImportResult.self)
            return { model in
                let n = String(result.imported.count)
                if let sel = result.selected {
                    model.notice = Words.ui("imp.doneSelected", ["n": n, "line": model.lineName(sel.member)])
                } else {
                    model.notice = Words.ui("imp.done", ["n": n])
                }
                done()
            }
        }
    }

    /// What the person copied: a subscription address becomes a
    /// subscription, anything else is imported as lines.
    func addFromClipboard(_ text: String) {
        let trimmed = text.trimmingCharacters(in: .whitespacesAndNewlines)
        if trimmed.isEmpty {
            errorMessage = String(localized: "The clipboard has no text.")
        } else if let url = Self.subscriptionURL(trimmed) {
            addSubscription(name: "", url: url) {}
        } else {
            importText(trimmed)
        }
    }

    /// A member as a beginner reads it: a url-test group is "Auto".
    func lineName(_ member: String) -> String {
        Self.lineName(member, in: status)
    }

    nonisolated static func lineName(_ member: String, in status: Status?) -> String {
        if status?.groups?.contains(where: { $0.name == member && $0.type == "url-test" }) == true {
            return Words.ui("home.auto")
        }
        return member
    }

    // MARK: Subscriptions (web/src/pages/Subscriptions.tsx)

    func loadSubscriptions() {
        perform { client in
            let list = try client.get("/v1/subscriptions", as: [SubscriptionInfo].self)
            return { model in model.subscriptions = list }
        }
    }

    /// Adds and fetches a subscription. Its lines join the main group, it
    /// updates every 12 hours, and it is named after its host by default:
    /// as on the desktop.
    func addSubscription(name: String, url: String, done: @escaping @MainActor () -> Void) {
        let trimmed = url.trimmingCharacters(in: .whitespacesAndNewlines)
        let named = name.trimmingCharacters(in: .whitespaces)
        let n = named.isEmpty ? Self.subscriptionName(trimmed) ?? Words.ui("sub.defaultName") : named
        let group = mainGroup?.name ?? "Proxy"
        perform { client in
            let ch = try client.post("/v1/subscriptions/add", SubscriptionAdd(name: n, url: trimmed, group: group, interval: "12h", update: true))
            let list = try client.get("/v1/subscriptions", as: [SubscriptionInfo].self)
            return { model in
                model.subscriptions = list
                if let sel = ch.selected {
                    model.notice = Words.ui("sub.addedSelected", ["name": n, "line": model.lineName(sel.member)])
                } else {
                    model.notice = Words.ui("sub.addedToast", ["name": n])
                }
                done()
            }
        }
    }

    /// Updates the named subscriptions, or all; says how each went.
    func updateSubscriptions(_ name: String? = nil) {
        perform { client in
            let results = try client.post("/v1/subscriptions/update", NamesRequest(names: name.map { [$0] }), as: [SubscriptionUpdateResult].self)
            let list = try client.get("/v1/subscriptions", as: [SubscriptionInfo].self)
            return { model in
                model.subscriptions = list
                let lines = results.map { r -> String in
                    if let error = r.error, !error.isEmpty {
                        // The reason and its next step, as a failed add shows them.
                        guard let known = Words.reason(r.errorCode, r.errorArgs) else { return "\(r.name): \(error)" }
                        let hint = known.hint.map { $0.isEmpty ? "" : "\n\($0)" } ?? ""
                        return "\(r.name): \(known.text)\(hint)"
                    }
                    return Words.ui("sub.nodesResult", ["name": r.name, "n": String(r.nodes)])
                }
                if results.contains(where: { !($0.error ?? "").isEmpty }) {
                    model.errorMessage = lines.joined(separator: "\n")
                } else {
                    model.notice = lines.joined(separator: "\n")
                }
            }
        }
    }

    func removeSubscription(_ name: String) {
        perform { client in
            let ch = try client.post("/v1/subscriptions/remove", NamesRequest(names: [name]))
            let list = try client.get("/v1/subscriptions", as: [SubscriptionInfo].self)
            return { model in
                model.subscriptions = list
                model.notice = ch.text
            }
        }
    }

    /// text when it is one http(s) address without a password in it: a
    /// subscription, not a line (web/src/components/dialogs.tsx).
    static func subscriptionURL(_ text: String) -> String? {
        let s = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard s.range(of: #"^https?://\S+$"#, options: [.regularExpression, .caseInsensitive]) != nil,
              s.range(of: #"^https?://[^/@\s]+:[^/@\s]+@"#, options: [.regularExpression, .caseInsensitive]) == nil
        else { return nil }
        return s
    }

    /// The host of a subscription URL, without www.: its default name.
    static func subscriptionName(_ url: String) -> String? {
        guard let host = URL(string: url)?.host, !host.isEmpty else { return nil }
        return host.hasPrefix("www.") ? String(host.dropFirst(4)) : host
    }

    // MARK: Plumbing

    /// An update to the model, made on the main thread.
    typealias Apply = @MainActor (AppModel) -> Void

    /// Runs work off the main thread; its result (an update to apply on the
    /// main thread) or error lands on the model, then status refreshes.
    private func perform(_ work: @escaping (LinkerClient) throws -> Apply?) {
        guard let client else { return }
        busy = true
        Task {
            do {
                let apply = try await Task.detached { try work(client) }.value
                apply?(self)
            } catch {
                errorMessage = error.localizedDescription
            }
            busy = false
            refresh()
        }
    }

    private func background<T>(_ work: @escaping () throws -> T) async -> T? {
        try? await Task.detached { try work() }.value
    }
}

extension WidgetState {
    /// What the widgets show for this status: on or off, the line Home
    /// shows (the first select group's), the mode.
    init(status: Status) {
        let main = status.groups?.first { $0.type == "select" }
        self.init(on: status.running, line: main.map { AppModel.lineName($0.now ?? $0.selected, in: status) }, mode: status.mode)
    }

    /// Writes widget.json and has the widgets and controls read it again.
    func publish() {
        write()
        WidgetCenter.shared.reloadAllTimelines()
        if #available(iOS 18.0, *) {
            ControlCenter.shared.reloadAllControls()
        }
    }
}
