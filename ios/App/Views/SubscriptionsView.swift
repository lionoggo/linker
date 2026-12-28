import SwiftUI

/// Subscriptions: the provider's line lists, as on the desktop
/// (web/src/pages/Subscriptions.tsx). Words come from Shared.strings.
struct SubscriptionsView: View {
    @EnvironmentObject private var model: AppModel
    @Environment(\.linkerAccent) private var accent
    @State private var adding = false
    /// The subscription asked about before deleting it.
    @State private var deleting: SubscriptionInfo?

    var body: some View {
        List {
            if let subs = model.subscriptions {
                if subs.isEmpty {
                    ContentUnavailableView {
                        Label(Words.ui("sub.empty"), systemImage: "dot.radiowaves.up.forward")
                    } description: {
                        Text(Words.ui("sub.emptyBody"))
                    } actions: {
                        Button {
                            adding = true
                        } label: {
                            Label(Words.ui("sub.add"), systemImage: "plus")
                        }
                        .buttonStyle(PrimaryButtonStyle())
                        .fixedSize()
                    }
                    .listRowBackground(Color.clear)
                    overridesSection(subs)
                } else {
                    overridesSection(subs)
                    Section {
                        ForEach(subs) { sub in
                            SubscriptionRow(sub: sub)
                                .swipeActions(edge: .trailing) {
                                    Button(role: .destructive) {
                                        deleting = sub
                                    } label: {
                                        Label(Words.ui("phone.remove"), systemImage: "trash")
                                    }
                                    Button {
                                        model.updateSubscriptions(sub.name)
                                    } label: {
                                        Label(Words.ui("sub.updateOne", ["name": sub.name]), systemImage: "arrow.clockwise")
                                    }
                                    .tint(accent.solid)
                                }
                            let mine = overrides(scope: "subscription:" + sub.name)
                            if !mine.isEmpty {
                                OverridesLink(title: Words.ui("ovr.subTitle", ["name": sub.name]), items: mine, label: nil)
                            }
                        }
                    } footer: {
                        Text(Words.ui("sub.subtitle"))
                    }
                    .panelRows()
                }
            } else {
                PageLoad(error: model.loadErrors["subscriptions"]) { model.loadSubscriptions() }
            }
        }
        .linkerList()
        .contentMargins(.bottom, tabBarClearance, for: .scrollContent)
        .navigationTitle(Words.ui("sub.title"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            if let subs = model.subscriptions, !subs.isEmpty {
                Button {
                    model.updateSubscriptions()
                } label: {
                    Label(Words.ui("sub.updateAll"), systemImage: "arrow.clockwise")
                }
                .disabled(model.busy)
            }
            Button {
                adding = true
            } label: {
                Label(Words.ui("sub.add"), systemImage: "plus")
            }
        }
        .refreshable { await model.loadSubscriptions() }
        // The overrides load with the list (AppModel.subscriptions didSet).
        .onAppear { model.loadSubscriptions() }
        .sheet(isPresented: $adding) {
            AddSubscriptionView()
                .presentationDetents([.medium, .large])
        }
        // Asks first and says how many lines go with it; Undo follows
        // (the desktop's DeleteSubscription).
        .alert(deleteTitle, isPresented: deleteAsked, presenting: deleting) { sub in
            Button(Words.ui("phone.cancel"), role: .cancel) {}
            Button(Words.ui("loc.del.confirm"), role: .destructive) {
                model.removeSubscription(sub.name)
            }
        } message: { sub in
            Text(deleteBody(sub))
        }
    }

    private var deleteTitle: String {
        Words.ui("subdel.title", ["name": deleting?.name ?? ""])
    }

    private var deleteAsked: Binding<Bool> {
        Binding(get: { deleting != nil }, set: { if !$0 { deleting = nil } })
    }

    private func deleteBody(_ sub: SubscriptionInfo) -> String {
        if sub.nodes > 0 {
            return Words.ui("phone.subdel.lines", ["n": String(sub.nodes)])
        }
        return Words.ui("phone.subdel.none")
    }
}

extension SubscriptionsView {
    /// The overrides with this scope, in the order they apply.
    fileprivate func overrides(scope: String) -> [OverrideInfo] {
        (model.overrides ?? []).filter { $0.scope == scope }
    }

    /// Overrides for all subscriptions, and those whose subscription is
    /// gone; none when there are no such overrides.
    @ViewBuilder
    fileprivate func overridesSection(_ subs: [SubscriptionInfo]) -> some View {
        let all = overrides(scope: "all")
        let names = Set(subs.map(\.name))
        let orphans = (model.overrides ?? []).compactMap { o -> String? in
            guard o.scope.hasPrefix("subscription:") else { return nil }
            let name = String(o.scope.dropFirst("subscription:".count))
            return names.contains(name) ? nil : name
        }
        let orphanNames = orphans.reduce(into: [String]()) { if !$0.contains($1) { $0.append($1) } }
        if !all.isEmpty || !orphanNames.isEmpty {
            Section(Words.ui("ovr.link")) {
                if !all.isEmpty {
                    OverridesLink(title: Words.ui("ovr.allTitle"), items: all, label: Words.ui("ovr.scopeAll"))
                }
                ForEach(orphanNames, id: \.self) { name in
                    OverridesLink(title: Words.ui("ovr.subTitle", ["name": name]), items: overrides(scope: "subscription:" + name), label: name, orphan: true)
                }
            }
            .panelRows()
        }
    }
}

/// A row that opens one scope's overrides: "2 overrides, 1 off", a
/// warning icon when any has warnings. label is the scope's name for the
/// rows of their own (all subscriptions, a subscription that is gone);
/// nil for the small row under a subscription.
private struct OverridesLink: View {
    let title: String
    let items: [OverrideInfo]
    let label: String?
    var orphan = false

    var body: some View {
        NavigationLink {
            OverridesList(title: title, items: items)
        } label: {
            HStack(spacing: 8) {
                if label == nil {
                    Image(systemName: "arrow.turn.down.right").font(.caption).foregroundStyle(Palette.muted)
                }
                VStack(alignment: .leading, spacing: 2) {
                    if let label { Text(label).font(.body.weight(.medium)).foregroundStyle(Palette.fg) }
                    Text(count).font(label == nil ? .lkCaption : .lkBody).foregroundStyle(Palette.muted)
                    if orphan {
                        Text(Words.ui("ovr.orphan")).font(.caption2).foregroundStyle(Palette.warn)
                    }
                }
                Spacer(minLength: 0)
                if items.contains(where: { !($0.warnings ?? []).isEmpty }) {
                    Image(systemName: "exclamationmark.triangle.fill")
                        .foregroundStyle(Palette.warn)
                        .accessibilityLabel(Words.ui("ovr.hasWarnings"))
                }
            }
        }
    }

    private var count: String {
        let off = items.filter { !$0.on }.count
        return off > 0
            ? Words.ui("ovr.countOff", ["n": String(items.count), "off": String(off)])
            : Words.ui("ovr.count", ["n": String(items.count)])
    }
}

/// One scope's overrides in the order they apply: name, status, warnings.
/// Read only: no switch, no swipe actions, no edit (the desktop edits them).
struct OverridesList: View {
    let title: String
    let items: [OverrideInfo]

    var body: some View {
        List {
            Section {
                ForEach(items) { o in
                    VStack(alignment: .leading, spacing: 3) {
                        Text(o.name).font(.body.weight(.medium)).foregroundStyle(Palette.fg)
                        Text(status(o)).font(.lkCaption).foregroundStyle(o.on ? Palette.muted : Palette.warn)
                        ForEach(Array((o.warnings ?? []).enumerated()), id: \.offset) { _, w in
                            Label(warning(w), systemImage: "exclamationmark.triangle.fill")
                                .font(.caption2)
                                .foregroundStyle(Palette.warn)
                        }
                    }
                    .padding(.vertical, 2)
                    .accessibilityElement(children: .combine)
                }
            } footer: {
                Text(Words.ui("ovr.phoneReadOnly"))
            }
            .panelRows()
        }
        .linkerList()
        .contentMargins(.bottom, tabBarClearance, for: .scrollContent)
        .navigationTitle(title)
        // A small title: "Overrides for all subscriptions" is cut off as a
        // large one.
        .navigationBarTitleDisplayMode(.inline)
    }

    /// Off (kept, without effect); waiting for its subscription; else what it changes, as the
    /// desktop sums it up (web/src/components/Overrides.tsx opsSummary).
    private func status(_ o: OverrideInfo) -> String {
        if !o.on { return Words.ui("ovr.offHint") }
        if o.active == false { return Words.ui("ovr.inactive") }
        // Summed with explicit Int counts: one long chain of optional
        // counts and ?? does not type-check in reasonable time (Xcode 26).
        let rules = count(o.rules?.prepend, o.rules?.append, o.rules?.delete)
        let nodes = count(o.nodes?.remove) + count(o.nodes?.patch, o.nodes?.add)
        let groups = count(o.groups?.prepend, o.groups?.append) + count(o.groups?.delete) + (o.groups?.members?.count ?? 0)
        var parts: [String] = []
        if rules > 0 { parts.append(Words.ui("ovr.ops.rules", ["n": String(rules)])) }
        if nodes > 0 { parts.append(Words.ui("ovr.ops.nodes", ["n": String(nodes)])) }
        if groups > 0 { parts.append(Words.ui("ovr.ops.groups", ["n": String(groups)])) }
        return parts.isEmpty ? Words.ui("ovr.ops.none") : parts.joined(separator: " · ")
    }

    /// How many items the lists hold together; a missing list counts 0.
    private func count<T>(_ lists: [T]?...) -> Int {
        lists.reduce(0) { $0 + ($1?.count ?? 0) }
    }

    /// The warning in the person's language when its code is known, with
    /// the node it is about; else Linker's own text.
    private func warning(_ w: OverrideWarning) -> String {
        let code = w.code.hasPrefix("override.") ? String(w.code.dropFirst("override.".count)) : w.code
        let text = Words.text("ovr.warn.\(code)") ?? w.text
        guard let node = w.node, !node.isEmpty else { return text }
        return "\(text) (\(node))"
    }
}

private struct SubscriptionRow: View {
    let sub: SubscriptionInfo

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 6) {
                Text(sub.name).font(.body.weight(.medium)).foregroundStyle(Palette.fg)
                if let error = sub.lastError, !error.isEmpty {
                    Badge(text: Words.ui("req.failed"), tone: .bad)
                }
            }
            Text(detail)
                .font(.lkCaption)
                .foregroundStyle(Palette.muted)
                .lineLimit(2)
            if let usage = sub.usage, usage.total > 0 || usage.expire != nil {
                PlanBar(usage: usage)
            }
            if let error = sub.lastError, !error.isEmpty {
                Text(Words.ui("sub.failing", ["n": String(sub.failures ?? 1), "error": Words.reason(sub.lastErrorCode, sub.lastErrorArgs)?.text ?? error]))
                    .font(.lkCaption)
                    .foregroundStyle(Palette.bad)
                    .lineLimit(3)
                Text(sub.updatedAt != nil
                    ? Words.ui("sub.usingCache", ["n": String(sub.nodes), "ago": ago(sub.updatedAt)])
                    : Words.ui("sub.neverOk"))
                    .font(.caption2)
                    .foregroundStyle(Palette.muted)
            }
        }
        .padding(.vertical, 2)
    }

    /// host/… · 12 lines · updated 3 hours ago · every 12h · customized
    private var detail: String {
        var parts = [sub.url, Words.ui("sub.line", ["nodes": String(sub.nodes), "ago": ago(sub.updatedAt)])]
        if let interval = sub.interval, !interval.isEmpty {
            parts.append(Words.ui("sub.every", ["interval": shortInterval(interval)]))
        } else {
            parts.append(Words.ui("subEdit.manual"))
        }
        if sub.customized { parts.append(Words.ui("sub.customized")) }
        return parts.joined(separator: " · ")
    }
}

/// Data used against the plan, and its expiry; warning colours on alerts.
struct PlanBar: View {
    let usage: SubscriptionUsage
    @Environment(\.linkerAccent) private var accent

    var body: some View {
        let bad = usage.alert == "expired" || usage.alert == "exhausted"
        let warn = usage.alert == "expiring" || usage.alert == "low"
        let tone: Color = bad ? Palette.bad : warn ? Palette.warn : accent.color
        VStack(alignment: .leading, spacing: 3) {
            if usage.total > 0 {
                let share = usage.total > 0 ? min(Double(usage.used) / Double(usage.total), 1) : 0
                GeometryReader { g in
                    ZStack(alignment: .leading) {
                        Capsule().fill(Palette.fg.opacity(0.08))
                        Capsule().fill(tone).frame(width: max(4, g.size.width * share))
                    }
                }
                .frame(height: 4)
                .accessibilityElement()
                .accessibilityLabel(Words.ui("plan.used"))
                .accessibilityValue(Text(verbatim: "\(Int((share * 100).rounded()))%"))
            }
            HStack(spacing: 4) {
                if bad || warn {
                    Image(systemName: "exclamationmark.triangle.fill")
                }
                Text(planText)
            }
            .font(.caption2)
            .foregroundStyle(bad ? Palette.bad : warn ? Palette.warn : Palette.muted)
        }
    }

    /// "50 GB left of 100 GB · expires 2026-12-31 (40 days)", then the alert.
    private var planText: String {
        var parts: [String] = []
        if usage.total > 0 {
            parts.append(Words.ui("plan.left", ["left": formatBytes(usage.remaining), "total": formatBytes(usage.total)]))
        }
        if let expire = usage.expire, let days = usage.daysLeft {
            let date = String(expire.prefix(10))
            parts.append(days <= 0
                ? Words.ui("plan.expired", ["date": date])
                : Words.ui("plan.expires", ["date": date, "n": String(days)]))
        }
        if let alert = usage.alert, !alert.isEmpty {
            parts.append(Words.ui("plan.alert.\(alert)"))
        }
        return parts.joined(separator: " · ")
    }
}

/// Adds a subscription: the URL, and a name that defaults to the host.
struct AddSubscriptionView: View {
    @EnvironmentObject private var model: AppModel
    @Environment(\.dismiss) private var dismiss
    @State private var url = ""
    @State private var name = ""
    @State private var scanning = false

    private var fallback: String {
        AppModel.subscriptionName(url.trimmingCharacters(in: .whitespacesAndNewlines)) ?? Words.ui("sub.defaultName")
    }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    TextField("https://", text: $url, axis: .vertical)
                        .keyboardType(.URL)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    Button {
                        url = UIPasteboard.general.string ?? url
                    } label: {
                        Label(Words.ui("phone.paste"), systemImage: "doc.on.clipboard")
                    }
                    // A subscription's QR code (the desktop shows one) is
                    // added at once; share links are imported as lines.
                    Button {
                        scanning = true
                    } label: {
                        Label(Words.ui("phone.scanQR"), systemImage: "qrcode.viewfinder")
                    }
                    .disabled(model.busy)
                } header: {
                    Text(Words.ui("sub.url"))
                } footer: {
                    Text(Words.ui("sub.urlHint"))
                }
                .panelRows()
                Section {
                    TextField(url.isEmpty ? Words.ui("sub.namePlaceholder") : fallback, text: $name)
                } header: {
                    Text(Words.ui("sub.name"))
                } footer: {
                    Text(Words.ui("sub.nameOptional"))
                }
                .panelRows()
            }
            .linkerList()
            .fullScreenCover(isPresented: $scanning) {
                ScanQRView { text in
                    model.addText(text, name: name) { dismiss() }
                }
            }
            .toastHost()
            .navigationTitle(Words.ui("sub.addTitle"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button(Words.ui("phone.cancel")) { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    if model.busy {
                        ProgressView()
                    } else {
                        // "Add" (it also updates): a longer label squeezes the title.
                        Button(Words.ui("sub.add")) {
                            model.addSubscription(name: name, url: url) { dismiss() }
                        }
                        .disabled(!url.lowercased().hasPrefix("http"))
                    }
                }
            }
        }
    }
}

/// When something last happened: "just now", "3 hours ago", "never".
func ago(_ iso: String?) -> String {
    guard let iso, let date = ISO8601DateFormatter().date(from: iso) ?? isoFractional.date(from: iso) else {
        return Words.ui("sub.never")
    }
    let s = Date().timeIntervalSince(date)
    if s < 60 { return Words.ui("sub.justNow") }
    if s < 3600 { return Words.ui("sub.min", ["n": String(Int(s / 60))]) }
    if s < 86400 { return Words.ui("sub.hour", ["n": String(Int(s / 3600))]) }
    return Words.ui("sub.day", ["n": String(Int(s / 86400))])
}

private let isoFractional: ISO8601DateFormatter = {
    let f = ISO8601DateFormatter()
    f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
    return f
}()

/// "12h0m0s" -> "12h", as the desktop shows it.
func shortInterval(_ s: String) -> String {
    if s.hasSuffix("0m0s") { return String(s.dropLast(4)) }
    if s.hasSuffix("0s") { return String(s.dropLast(2)) }
    return s
}
