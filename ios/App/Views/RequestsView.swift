import SwiftUI

/// Requests: open connections and the recent closed ones, with search and
/// filters as on the desktop (web/src/pages/Requests.tsx). iOS does not say
/// which app made a connection, so there is no app filter.
struct RequestsView: View {
    @EnvironmentObject private var model: AppModel
    // Remembered on this device, as on the desktop.
    @AppStorage("linker.req.q") private var query = ""
    @AppStorage("linker.req.state") private var state = "all"
    @AppStorage("linker.req.line") private var line = "all"
    @AppStorage("linker.req.rule") private var rule = "all"
    @State private var selected: RequestEntry?

    private var all: [RequestEntry] { model.requests }

    private var bySearch: [RequestEntry] {
        let needle = query.trimmingCharacters(in: .whitespaces).lowercased()
        guard !needle.isEmpty else { return all }
        return all.filter { r in
            ([r.host, r.destIp ?? "", r.rule] + (r.chain ?? [])).contains { $0.lowercased().contains(needle) }
        }
    }

    private func keep(_ r: RequestEntry, skip: String) -> Bool {
        (skip == "state" || state == "all" || r.state == state)
            && (skip == "line" || line == "all" || r.line == line)
            && (skip == "rule" || rule == "all" || r.rule == rule)
    }

    /// Each filter counts what the others leave; choices by count.
    private func facet(_ skip: String, _ key: (RequestEntry) -> String) -> [(String, Int)] {
        var counts: [String: Int] = [:]
        for r in bySearch where keep(r, skip: skip) {
            counts[key(r), default: 0] += 1
        }
        return counts.sorted { $0.value != $1.value ? $0.value > $1.value : $0.key < $1.key }
    }

    private var rows: [RequestEntry] { bySearch.filter { keep($0, skip: "") } }

    private var filtering: Bool {
        !query.isEmpty || state != "all" || line != "all" || rule != "all"
    }

    var body: some View {
        NavigationStack {
            let shown = rows
            List {
                if filtering || !all.isEmpty {
                    Section {
                        filterMenus
                    } footer: {
                        HStack {
                            Text(Words.ui("req.shown", ["n": String(shown.count), "total": String(all.count)]))
                            Spacer()
                            if filtering {
                                Button(Words.ui("loc.clear")) { clear() }
                                    .font(.footnote)
                            }
                        }
                    }
                }
                Section {
                    ForEach(shown) { r in
                        Button {
                            selected = r
                        } label: {
                            RequestRow(r: r)
                        }
                        .buttonStyle(.plain)
                    }
                }
            }
            .overlay {
                if shown.isEmpty {
                    if all.isEmpty {
                        ContentUnavailableView(Words.ui("req.empty"), systemImage: "list.bullet.rectangle",
                                               description: Text(Words.ui(model.running ? "req.emptyOn" : "req.emptyOff")))
                    } else {
                        ContentUnavailableView(Words.ui("req.noMatch"), systemImage: "line.3.horizontal.decrease.circle",
                                               description: Text(Words.ui("req.noMatchHint")))
                    }
                }
            }
            .quietSearch(text: $query, prompt: Words.ui("req.filter"))
            .contentMargins(.bottom, tabBarClearance, for: .scrollContent)
            .navigationTitle(Words.ui("req.title"))
            .refreshable { await model.loadRequests() }
            // The history outlives the core: shown even when Linker is off.
            .task {
                while !Task.isCancelled {
                    model.loadRequests()
                    try? await Task.sleep(for: .seconds(2))
                }
            }
            .sheet(item: $selected) { r in
                RequestDetail(r: model.requests.first { $0.id == r.id } ?? r)
                    .presentationDetents([.medium, .large])
            }
        }
    }

    @ViewBuilder private var filterMenus: some View {
        let states = Dictionary(uniqueKeysWithValues: facet("state", \.state))
        FilterPicker(label: Words.ui("req.fState"), value: $state,
                     options: ["active", "closed", "failed"].map { (key: $0, label: stateLabel($0), count: states[$0] ?? 0) })
        FilterPicker(label: Words.ui("req.fLine"), value: $line,
                     options: facet("line", \.line).map { (key: $0.0, label: lineName($0.0), count: $0.1) })
        FilterPicker(label: Words.ui("req.fRule"), value: $rule,
                     options: facet("rule", \.rule).map { (key: $0.0, label: $0.0.isEmpty ? "—" : $0.0, count: $0.1) })
    }

    private func clear() {
        query = ""
        state = "all"
        line = "all"
        rule = "all"
    }
}

/// One filter: "All", or one choice with how many requests it has.
private struct FilterPicker: View {
    let label: String
    @Binding var value: String
    let options: [(key: String, label: String, count: Int)]

    var body: some View {
        Picker(label, selection: $value) {
            Text(String(localized: "All")).tag("all")
            ForEach(options, id: \.key) { o in
                Text("\(o.label) (\(o.count))").tag(o.key)
            }
            // A remembered choice that no request has now stays selectable.
            if value != "all" && !options.contains(where: { $0.key == value }) {
                Text(value).tag(value)
            }
        }
    }
}

private struct RequestRow: View {
    let r: RequestEntry

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            HStack(spacing: 6) {
                Text(r.host.isEmpty ? (r.destIp ?? "—") : r.host).font(.body).lineLimit(1)
                Spacer()
                if r.state == "failed" {
                    Text(Words.ui("req.failed"))
                        .font(.caption2)
                        .padding(.horizontal, 4)
                        .background(Color.red.opacity(0.15), in: RoundedRectangle(cornerRadius: 3))
                        .foregroundStyle(.red)
                } else if r.active == true {
                    Circle().fill(.green).frame(width: 6, height: 6)
                }
            }
            Text("\(r.rule) → \(lineName(r.line))")
                .font(.caption)
                .foregroundStyle(.secondary)
                .lineLimit(1)
            Text("↑ \(formatBytes(r.upload))  ↓ \(formatBytes(r.download))")
                .font(.caption2.monospacedDigit())
                .foregroundStyle(.secondary)
        }
        .contentShape(Rectangle())
    }
}

/// A request's details, as the desktop's side panel.
private struct RequestDetail: View {
    @EnvironmentObject private var model: AppModel
    @Environment(\.dismiss) private var dismiss
    let r: RequestEntry

    var body: some View {
        NavigationStack {
            List {
                LabeledContent(Words.ui("req.rule"), value: r.rule)
                LabeledContent(Words.ui("req.fLine"), value: (r.chain ?? []).map(lineName).joined(separator: " → "))
                LabeledContent(Words.ui("req.state"), value: Words.ui(r.active == true ? "req.openFor" : "req.closedAfter", ["d": r.duration]))
                if let start = r.start { LabeledContent(Words.ui("req.started"), value: clock(start)) }
                if let end = r.end { LabeledContent(Words.ui("req.ended"), value: clock(end)) }
                LabeledContent(Words.ui("req.traffic"), value: "↑ \(formatBytes(r.upload))  ↓ \(formatBytes(r.download))")
                LabeledContent(Words.ui("req.target"), value: target)
                if let inbound = r.inbound, !inbound.isEmpty { LabeledContent(Words.ui("req.inbound"), value: inbound) }
                if let error = r.error, !error.isEmpty {
                    LabeledContent(Words.ui("req.error")) { Text(error).foregroundStyle(.red) }
                }
                if r.active == true {
                    Button(Words.ui("req.close"), role: .destructive) {
                        model.closeConnection(r.id)
                        dismiss()
                    }
                }
            }
            .navigationTitle(r.host.isEmpty ? (r.destIp ?? "") : r.host)
            .navigationBarTitleDisplayMode(.inline)
        }
    }

    private var target: String {
        let addr = [r.destIp, r.destPort].compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: ":")
        return (addr.isEmpty ? "—" : addr) + (r.network.map { " · \($0)" } ?? "")
    }
}

private func stateLabel(_ s: String) -> String {
    switch s {
    case "active": return Words.ui("req.active")
    case "failed": return Words.ui("req.failed")
    default: return Words.ui("req.closed")
    }
}

/// DIRECT and REJECT in words, as the desktop shows them.
private func lineName(_ n: String) -> String {
    switch n {
    case "DIRECT": return Words.ui("req.viaDirect")
    case "REJECT": return Words.ui("sites.r.reject")
    case "": return "—"
    default: return n
    }
}

private func clock(_ iso: String) -> String {
    let f = ISO8601DateFormatter()
    f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
    guard let d = f.date(from: iso) ?? ISO8601DateFormatter().date(from: iso) else { return iso }
    return d.formatted(date: .omitted, time: .standard)
}
