import SwiftUI

// The AI assistant on iPhone (docs/assistant.md): the same chat as the
// desktop's AI assistant page, from Settings. It reads Linker with the
// assistant's tools; every change it suggests is a card the person applies.
// Words are the desktop's (asst.*, copied by ios/scripts/strings-from-i18n.mjs).

// MARK: API types

struct AssistantInfo: Decodable {
    var enabled: Bool
    var provider: String
    var model: String
    var baseUrl: String?
    var keySet: Bool
    var ready: Bool
    var budgetUsdMonth: Double?
    var usage: AssistantUsage
    var models: [AssistantModel]
    /// Where the key is kept: keychain (this iPhone's Keychain) or file.
    var store: String?
}

struct AssistantModel: Decodable, Identifiable, Hashable {
    var provider: String
    var id: String
    var name: String
    var inputUsdMtok: Double?
    var outputUsdMtok: Double?
    var `default`: Bool?
}

struct AssistantUsage: Decodable {
    var input: Int
    var output: Int
    var costEstimate: Double?
}

struct AssistantProposal: Decodable, Identifiable {
    struct Preview: Decodable {
        struct Item: Decodable, Hashable {
            var action: String
            var kind: String
            var name: String
        }
        var changes: [Item]?
        var warnings: [String]?
    }

    var id: String
    var tool: String
    var `class`: String
    var title: String
    var titleCode: String?
    var titleArgs: [String: String]?
    var preview: Preview?
    var dryRun: Bool
    var untrusted: Bool?
    var status: String
    var error: APIError?
    var backupId: String?
}

struct AssistantEvent: Decodable, Identifiable {
    struct Tool: Decodable {
        var name: String
        var status: String
    }

    var id: Int
    var seq: Int
    var type: String
    var text: String?
    var tool: Tool?
    var proposal: AssistantProposal?
    var code: String?
    var args: [String: String]?
    var message: String?
    var stop: String?
}

struct AssistantConversation: Decodable {
    var id: String
    var running: Bool
    var seq: Int
    var events: [AssistantEvent]
}

private struct AssistantTurn: Decodable {
    var conversation: String
    var handles: Int?
}

private struct AssistantMessage: Encodable {
    var text: String
    var conversation: String?
    var lang: String
}

private struct AssistantSettings: Encodable {
    var provider: String?
    var model: String?
    var baseUrl: String?
    var enabled: Bool?
}

private struct AssistantKey: Encodable {
    var provider: String
    var key: String
}


private struct Applied: Decodable {
    var proposal: AssistantProposal
}

// MARK: The chat's state

@MainActor
final class AssistantChat: ObservableObject {
    @Published var info: AssistantInfo?
    @Published var loadError: String?
    @Published private(set) var events: [Int: AssistantEvent] = [:]
    @Published private(set) var running = false
    @Published var handles = 0
    @AppStorage("linker.assistant.conversation") var conversation = ""
    private var seq = 0
    private var following: Task<Void, Never>?
    /// Set by useFixture (the screenshot tests): nothing is loaded.
    private var fixture = false

    var list: [AssistantEvent] { events.values.sorted { $0.id < $1.id } }

    private func client() async throws -> LinkerClient {
        try await Task.detached { try LinkerClient.shared() }.value
    }

    func load() async {
        if fixture { return }
        do {
            let c = try await client()
            info = try await Task.detached { try c.get("/v1/assistant", as: AssistantInfo.self) }.value
            loadError = nil
            if !conversation.isEmpty, events.isEmpty { follow(from: 0) }
        } catch {
            loadError = error.localizedDescription
        }
    }

    func newChat() {
        following?.cancel()
        conversation = ""
        events = [:]
        seq = 0
        running = false
        handles = 0
    }

    /// Reads the conversation, then waits for changes while an answer is
    /// written (the long poll: at most 20 s per call).
    func follow(from after: Int) {
        following?.cancel()
        let id = conversation
        seq = after
        following = Task {
            var first = true
            while !Task.isCancelled {
                do {
                    let c = try await client()
                    let since = seq
                    let wait = first ? 0 : 20
                    let conv = try await Task.detached {
                        try c.get("/v1/assistant/conversations/\(id)?after=\(since)&wait=\(wait)", as: AssistantConversation.self)
                    }.value
                    if Task.isCancelled || id != conversation { return }
                    first = false
                    for e in conv.events { events[e.id] = e }
                    seq = max(seq, conv.seq)
                    running = conv.running
                    if !conv.running {
                        await load()
                        return
                    }
                } catch let e as APIError where e.error == "not_found" {
                    newChat()
                    return
                } catch {
                    try? await Task.sleep(for: .seconds(2))
                }
            }
        }
    }

    func send(_ text: String, lang: String) async throws {
        let c = try await client()
        let body = AssistantMessage(text: text, conversation: conversation.isEmpty ? nil : conversation, lang: lang)
        let turn = try await Task.detached { try c.post("/v1/assistant/conversations", body, as: AssistantTurn.self) }.value
        handles = turn.handles ?? 0
        if turn.conversation != conversation {
            conversation = turn.conversation
            events = [:]
            seq = 0
        }
        running = true
        follow(from: seq)
    }

    func stop() async {
        guard let c = try? await client() else { return }
        let id = conversation
        _ = try? await Task.detached { try c.post("/v1/assistant/conversations/\(id)/cancel", Empty(), as: [String: Bool].self) }.value
    }

    func apply(_ p: AssistantProposal) async throws {
        let c = try await client()
        let r = try await Task.detached { try c.post("/v1/assistant/proposals/\(p.id)/apply", Empty(), as: Applied.self) }.value
        replace(r.proposal)
        follow(from: seq)
    }

    func reject(_ p: AssistantProposal) async throws {
        let c = try await client()
        let r = try await Task.detached { try c.post("/v1/assistant/proposals/\(p.id)/reject", Empty(), as: AssistantProposal.self) }.value
        replace(r)
        follow(from: seq)
    }

    private func replace(_ p: AssistantProposal) {
        for (k, e) in events where e.proposal?.id == p.id {
            var e = e
            e.proposal = p
            events[k] = e
        }
    }

    func save(provider: String, model: String, baseURL: String, key: String) async throws {
        let c = try await client()
        let settings = AssistantSettings(provider: provider, model: model, baseUrl: provider == "openai" ? baseURL : nil, enabled: true)
        try await Task.detached { _ = try c.patch("/v1/assistant", settings) }.value
        if !key.isEmpty {
            let k = AssistantKey(provider: provider, key: key)
            try await Task.detached { _ = try c.post("/v1/assistant/key", k) }.value
        }
        await load()
    }
}

#if DEBUG
extension AssistantChat {
    /// For the screenshot tests (ios/Screenshots): shows the assistant's
    /// settings and a conversation as Linker would report them.
    func useFixture(info: AssistantInfo, events: [AssistantEvent] = []) {
        fixture = true
        self.info = info
        self.events = Dictionary(uniqueKeysWithValues: events.map { ($0.id, $0) })
    }
}
#endif

// MARK: Screens

struct AssistantView: View {
    @EnvironmentObject private var app: AppModel
    @StateObject private var chat: AssistantChat
    @State private var text = ""
    @State private var settings = false
    @FocusState private var typing: Bool

    init(chat: AssistantChat? = nil) {
        _chat = StateObject(wrappedValue: chat ?? AssistantChat())
    }

    private var lang: String {
        let l = Locale.preferredLanguages.first ?? "en"
        if l.hasPrefix("zh-Hant") || l.hasPrefix("zh-TW") || l.hasPrefix("zh-HK") { return "zh-TW" }
        return l.hasPrefix("zh") ? "zh" : "en"
    }

    var body: some View {
        Group {
            if let info = chat.info {
                if !info.ready || settings {
                    ScrollView {
                        AssistantSetup(info: info, chat: chat, done: { settings = false })
                            .padding(Space.l)
                    }
                } else {
                    conversation(info)
                }
            } else {
                List { PageLoad(error: chat.loadError) { Task { await chat.load() } } }
                    .linkerList()
            }
        }
        .background(Palette.bg)
        .navigationTitle(Words.ui("ag.title"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            if chat.info?.ready == true {
                ToolbarItemGroup(placement: .topBarTrailing) {
                    Button { chat.newChat() } label: { Image(systemName: "square.and.pencil") }
                        .accessibilityLabel(Words.ui("asst.newChat"))
                    Button { settings = true } label: { Image(systemName: "slider.horizontal.3") }
                        .accessibilityLabel(Words.ui("asst.settings"))
                }
            }
        }
        .task { await chat.load() }
    }

    @ViewBuilder
    private func conversation(_ info: AssistantInfo) -> some View {
        let list = chat.list
        ScrollViewReader { proxy in
            ScrollView {
                LazyVStack(alignment: .leading, spacing: Space.m) {
                    if list.isEmpty {
                        empty
                    }
                    ForEach(list.filter { $0.type != "usage" && $0.type != "done" }) { e in
                        row(e, newestPending: list.last { $0.proposal?.status == "pending" }?.proposal?.id)
                            .id(e.id)
                    }
                    if chat.running {
                        HStack(spacing: Space.s) {
                            ProgressView().controlSize(.small)
                            Text(Words.ui("asst.thinking")).font(.lkCaption).foregroundStyle(Palette.muted)
                        }
                    }
                }
                .padding(Space.l)
            }
            .onChange(of: list.last?.seq) {
                if let last = list.last { withAnimation { proxy.scrollTo(last.id, anchor: .bottom) } }
            }
        }
        .safeAreaInset(edge: .bottom) { composer(info) }
    }

    private var empty: some View {
        VStack(spacing: Space.m) {
            Image(systemName: "sparkles").font(.title).foregroundStyle(Palette.muted)
            Text(Words.ui("asst.empty")).font(.lkHeadline)
            ForEach(["asst.ex1", "asst.ex2", "asst.ex3", "asst.ex4"], id: \.self) { k in
                Button(Words.ui(k)) { submit(Words.ui(k)) }
                    .buttonStyle(SmallButtonStyle())
            }
        }
        .frame(maxWidth: .infinity)
        .card()
    }

    @ViewBuilder
    private func row(_ e: AssistantEvent, newestPending: String?) -> some View {
        switch e.type {
        case "user":
            HStack {
                Spacer(minLength: Space.xxl)
                Text(e.text ?? "")
                    .font(.lkBody)
                    .textSelection(.enabled)
                    .padding(.horizontal, Space.m)
                    .padding(.vertical, Space.s)
                    .background(Palette.panel, in: RoundedRectangle(cornerRadius: Radius.card))
            }
        case "text":
            Text(LocalizedStringKey(e.text ?? ""))
                .font(.lkBody)
                .textSelection(.enabled)
        case "tool":
            HStack(spacing: Space.s) {
                Circle().fill(e.tool?.status == "error" ? Palette.bad : Palette.soft).frame(width: 5, height: 5)
                Text(toolLabel(e.tool?.name ?? "")).font(.lkCaption).foregroundStyle(Palette.muted)
            }
        case "proposal":
            if let p = e.proposal {
                ProposalCard(proposal: p, primary: p.id == newestPending, chat: chat)
            }
        case "note":
            Text(Words.ui(e.code == "assistant.applied" ? "asst.note.applied" : e.code == "assistant.failed" ? "asst.note.failed" : "asst.note.rejected"))
                .font(.lkCaption)
                .foregroundStyle(Palette.muted)
                .frame(maxWidth: .infinity)
        case "error":
            let known = Words.reason(e.code, e.args)
            VStack(alignment: .leading, spacing: Space.xs) {
                Text(known?.text ?? e.message ?? "").font(.lkBodyEmphasis).foregroundStyle(Palette.bad)
                if let hint = known?.hint { Text(hint).font(.lkCaption).foregroundStyle(Palette.muted) }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .card()
        default:
            EmptyView()
        }
    }

    private func toolLabel(_ name: String) -> String {
        Words.text("asst.tool.\(name)") ?? Words.ui("asst.tool.other", ["name": name])
    }

    private func composer(_ info: AssistantInfo) -> some View {
        VStack(alignment: .leading, spacing: Space.xs) {
            if chat.handles > 0 {
                Label(Words.ui("asst.handles", ["n": "\(chat.handles)"]), systemImage: "lock")
                    .font(.lkCaption)
                    .foregroundStyle(Palette.muted)
            }
            HStack(alignment: .bottom, spacing: Space.s) {
                TextField(Words.ui("asst.placeholder"), text: $text, axis: .vertical)
                    .lineLimit(1 ... 5)
                    .focused($typing)
                    .font(.lkBody)
                    .padding(.horizontal, Space.m)
                    .padding(.vertical, Space.s)
                    .background(Palette.panel, in: RoundedRectangle(cornerRadius: Radius.control))
                if chat.running {
                    Button { Task { await chat.stop() } } label: { Image(systemName: "stop.fill") }
                        .buttonStyle(SmallButtonStyle())
                        .accessibilityLabel(Words.ui("asst.stop"))
                } else {
                    Button { submit(text) } label: { Image(systemName: "arrow.up") }
                        .buttonStyle(SmallButtonStyle())
                        .disabled(text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                        .accessibilityLabel(Words.ui("asst.send"))
                }
            }
            Text(info.models.first { $0.id == info.model }?.name ?? info.model)
                .font(.lkCaption)
                .foregroundStyle(Palette.muted)
        }
        .padding(.horizontal, Space.l)
        .padding(.vertical, Space.s)
        .background(.bar)
    }

    private func submit(_ message: String) {
        let m = message.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !m.isEmpty, !chat.running else { return }
        Task {
            do {
                try await chat.send(m, lang: lang)
                text = ""
            } catch {
                app.errorMessage = error.localizedDescription
            }
        }
    }
}

private struct ProposalCard: View {
    @EnvironmentObject private var app: AppModel
    let proposal: AssistantProposal
    let primary: Bool
    let chat: AssistantChat
    @State private var busy = false

    /// Past tense once applied; until then what Apply will do (as on the
    /// desktop's card: proposedText in web/src/errors.ts).
    private var title: String {
        let past = Words.change(proposal.titleCode, proposal.titleArgs) ?? proposal.title
        if proposal.status == "applied" { return past }
        let args = proposal.titleArgs ?? [:]
        var code = proposal.titleCode ?? ""
        if (code == "rule.added" || code == "rule.added_replacing") && args["pos"] == "0" { code += "_top" }
        if !code.isEmpty, let will = Words.text("asst.will.\(code)", args) { return will }
        return Words.ui("asst.will.other", ["what": past])
    }

    private var destructive: Bool { proposal.class == "destructive" }

    var body: some View {
        HStack(spacing: 0) {
            Rectangle()
                .fill(proposal.status == "pending" ? (destructive ? Palette.bad : app.accent.color) : Palette.line)
                .frame(width: 3)
            VStack(alignment: .leading, spacing: Space.s) {
                Text(title).font(.lkBodyEmphasis)
                ForEach(proposal.preview?.changes?.prefix(8).map { $0 } ?? [], id: \.self) { c in
                    HStack(alignment: .firstTextBaseline, spacing: Space.s) {
                        Text(Words.ui("asst.act.\(c.action)"))
                            .font(.lkCaption)
                            .foregroundStyle(c.action == "remove" ? Palette.bad : c.action == "add" ? Palette.good : Palette.muted)
                            .frame(width: 56, alignment: .leading)
                        Text(c.name).font(.lkNumber(.caption)).lineLimit(2)
                    }
                }
                ForEach(proposal.preview?.warnings ?? [], id: \.self) { w in
                    Label(w, systemImage: "exclamationmark.triangle").font(.lkCaption).foregroundStyle(Palette.warn)
                }
                if !proposal.dryRun {
                    Text(Words.ui("asst.card.noPreview")).font(.lkCaption).foregroundStyle(Palette.muted)
                }
                if destructive, proposal.untrusted == true, proposal.status == "pending" {
                    Text(Words.ui("asst.card.untrusted")).font(.lkCaption).foregroundStyle(Palette.warn)
                }
                if proposal.status == "failed", let e = proposal.error {
                    Text(e.localizedDescription).font(.lkCaption).foregroundStyle(Palette.bad)
                }
                footer
            }
            .padding(Space.l)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .background(Palette.panel, in: RoundedRectangle(cornerRadius: Radius.card))
        .clipShape(RoundedRectangle(cornerRadius: Radius.card))
    }

    @ViewBuilder
    private var footer: some View {
        switch proposal.status {
        case "pending":
            HStack(spacing: Space.s) {
                Spacer()
                Button(Words.ui("asst.card.notNow")) { act { try await chat.reject(proposal) } }
                    .buttonStyle(SecondaryButtonStyle())
                if primary && !destructive {
                    Button(Words.ui("asst.card.apply")) { act { try await chat.apply(proposal) } }
                        .buttonStyle(PrimaryButtonStyle())
                } else {
                    Button(Words.ui(destructive ? "asst.card.applyDestructive" : "asst.card.apply")) { act { try await chat.apply(proposal) } }
                        .buttonStyle(SecondaryButtonStyle())
                        .foregroundStyle(destructive ? Palette.bad : Palette.fg)
                }
            }
            .disabled(busy)
        case "applied":
            Label(Words.ui("asst.card.applied"), systemImage: "checkmark").font(.lkCaption).foregroundStyle(Palette.good)
        case "rejected":
            Text(Words.ui("asst.card.rejected")).font(.lkCaption).foregroundStyle(Palette.muted)
        case "expired":
            Text(Words.ui("asst.card.expired")).font(.lkCaption).foregroundStyle(Palette.muted)
        case "failed":
            Text(Words.ui("asst.card.failed")).font(.lkCaption).foregroundStyle(Palette.bad)
        default:
            ProgressView().controlSize(.small)
        }
    }

    private func act(_ work: @escaping () async throws -> Void) {
        busy = true
        Task {
            do {
                try await work()
            } catch {
                app.errorMessage = error.localizedDescription
            }
            busy = false
        }
    }
}

private struct AssistantSetup: View {
    @EnvironmentObject private var app: AppModel
    let info: AssistantInfo
    let chat: AssistantChat
    let done: () -> Void
    @State private var provider = "anthropic"
    @State private var model = ""
    @State private var baseURL = ""
    @State private var key = ""
    @State private var busy = false

    private var anthropic: [AssistantModel] { info.models.filter { $0.provider == "anthropic" } }

    var body: some View {
        VStack(alignment: .leading, spacing: Space.m) {
            Label(Words.ui("asst.setupTitle"), systemImage: "sparkles").font(.lkHeadline)
            Text(Words.ui("asst.setupBody")).font(.lkCaption).foregroundStyle(Palette.muted)
            Picker("", selection: $provider) {
                Text(Words.ui("asst.providerAnthropic")).tag("anthropic")
                Text(Words.ui("asst.providerOpenAI")).tag("openai")
            }
            .pickerStyle(.segmented)
            if provider == "openai" {
                field(Words.ui("asst.baseURL"), hint: Words.ui("asst.baseURLHint")) {
                    TextField("https://api.openai.com/v1", text: $baseURL)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                        .keyboardType(.URL)
                }
                field(Words.ui("asst.model"), hint: Words.ui("asst.modelHint")) {
                    TextField("deepseek-chat", text: $model)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                }
            } else {
                field(Words.ui("asst.model"), hint: nil) {
                    // A menu drawn like the fields: one column, one height.
                    Menu {
                        Picker(Words.ui("asst.model"), selection: $model) {
                            ForEach(anthropic) { m in
                                Text("\(m.name) · $\(price(m.inputUsdMtok)) / $\(price(m.outputUsdMtok))").tag(m.id)
                            }
                        }
                    } label: {
                        HStack {
                            Text(anthropic.first { $0.id == model }?.name ?? model).foregroundStyle(Palette.fg)
                            Spacer()
                            Image(systemName: "chevron.up.chevron.down").font(.caption).foregroundStyle(Palette.muted)
                        }
                    }
                }
            }
            field(Words.ui("asst.key"), hint: Words.ui(info.store == "keychain" ? "asst.keyStoreIPhone" : "asst.keyStorePhone")) {
                SecureField(info.keySet && info.provider == provider ? Words.ui("asst.keySaved") : Words.ui("asst.keyPlaceholder"), text: $key)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
            }
            Text(Words.ui("asst.privacy"))
                .font(.lkCaption)
                .foregroundStyle(Palette.muted)
            HStack {
                if info.ready {
                    Button(Words.ui("asst.cancel"), action: done).buttonStyle(SecondaryButtonStyle())
                }
                Spacer()
                Button(Words.ui("asst.save")) { save() }
                    .buttonStyle(PrimaryButtonStyle())
                    .disabled(busy || model.isEmpty)
            }
        }
        .card()
        .onAppear {
            provider = info.provider == "openai" ? "openai" : "anthropic"
            model = info.model.isEmpty ? (anthropic.first { $0.default == true }?.id ?? "") : info.model
            baseURL = info.provider == "openai" ? (info.baseUrl ?? "") : ""
        }
        .onChange(of: provider) {
            model = provider == info.provider ? info.model : (provider == "anthropic" ? (anthropic.first { $0.default == true }?.id ?? "") : "")
        }
    }

    private func price(_ v: Double?) -> String {
        guard let v else { return "–" }
        return v < 1 ? String(format: "%.2f", v) : String(format: "%.0f", v)
    }

    private func field(_ label: String, hint: String?, @ViewBuilder _ content: () -> some View) -> some View {
        VStack(alignment: .leading, spacing: Space.xs) {
            Text(label).font(.lkCaption).foregroundStyle(Palette.muted)
            content()
                .font(.lkBody)
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal, Space.m)
                .padding(.vertical, Space.s)
                .background(Palette.inset, in: RoundedRectangle(cornerRadius: Radius.control))
            if let hint { Text(hint).font(.caption2).foregroundStyle(Palette.muted) }
        }
    }

    private func save() {
        busy = true
        Task {
            do {
                try await chat.save(provider: provider, model: model, baseURL: baseURL.trimmingCharacters(in: .whitespaces), key: key.trimmingCharacters(in: .whitespacesAndNewlines))
                key = ""
                app.notice = Words.ui("chg.assistant.saved")
                done()
            } catch {
                app.errorMessage = error.localizedDescription
            }
            busy = false
        }
    }
}
