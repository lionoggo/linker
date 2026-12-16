import SwiftUI

/// Lines: the main group's lines, as the desktop's Lines page
/// (web/src/pages/Locations.tsx, v0.3.9). One row of controls: the most
/// used regions as chips, search and a filter menu (source, grouping, sort,
/// list or cards) in the navigation bar. The line in use is marked in the
/// list, a button finds it, and the page scrolls to it when it opens.
struct LinesView: View {
    @EnvironmentObject private var model: AppModel
    @AppStorage("linker.loc.src") private var src = "all"
    @AppStorage("linker.loc.region") private var region = "all"
    @AppStorage("linker.loc.by") private var by = "place"
    @AppStorage("linker.loc.sort") private var sort = "default"
    @AppStorage("linker.loc.view") private var view = "list"
    @State private var query = ""
    @State private var flash: String?
    @State private var shownOnce = false
    @State private var renaming: Row?
    @State private var draft = ""

    private static let manual = "manual"
    private static let unknown = "?"

    struct Row: Identifiable {
        var name: String
        var nick: String?
        var place: Place
        var region: String
        var regionLabel: String
        var source: String
        var sourceLabel: String
        var text: String
        var id: String { name }
    }

    // MARK: What the page shows

    private var group: GroupState? { model.mainGroup }
    private var groupNames: Set<String> { Set((model.status?.groups ?? []).map(\.name)) }

    /// The main group's url-test member: "Auto".
    private var auto: String? {
        group?.members.first { m in model.status?.groups?.contains { $0.name == m && $0.type == "url-test" } == true }
    }

    private var choices: [String] {
        (group?.members ?? []).filter { $0 != auto && $0 != "DIRECT" && $0 != "REJECT" }
    }

    /// Nested groups other than Auto: choices of their own, above the list.
    private var subGroups: [String] { choices.filter { groupNames.contains($0) } }
    private var members: [String] { choices.filter { !groupNames.contains($0) } }

    private var all: [Row] {
        let nicks = model.status?.nicknames ?? [:]
        return members.map { m in
            let r = model.regions[m]
            let p = placeOf(m, country: r?.country, city: r?.city)
            let s = model.nodes[m]?.source ?? "profile"
            let sub = s.hasPrefix("subscription:") ? String(s.dropFirst("subscription:".count)) : ""
            return Row(
                name: m, nick: nicks[m], place: p,
                region: p.code.isEmpty ? Self.unknown : p.code,
                regionLabel: p.code.isEmpty ? p.place : countryName(p.code),
                source: sub.isEmpty ? Self.manual : "sub:\(sub)",
                sourceLabel: sub.isEmpty ? Words.ui("loc.manual") : sub,
                text: "\(m) \(nicks[m] ?? "") \(p.place) \(p.label) \(r?.ip ?? "")".lowercased()
            )
        }
    }

    private func bySearch(_ all: [Row]) -> [Row] {
        let needle = query.trimmingCharacters(in: .whitespaces).lowercased()
        return needle.isEmpty ? all : all.filter { $0.text.contains(needle) }
    }

    private func sourceOptions(_ all: [Row]) -> [(String, String)] {
        var subs: [String: String] = [:]
        for r in all where r.source != Self.manual { subs[r.source] = r.sourceLabel }
        let sorted = subs.sorted { $0.value.localizedCompare($1.value) == .orderedAscending }.map { ($0.key, $0.value) }
        return (all.contains { $0.source == Self.manual } ? [(Self.manual, Words.ui("loc.manual"))] : []) + sorted
    }

    /// Regions by how many lines (with the other filters), unknown last.
    private func regionOptions(_ all: [Row], counts: [String: Int]) -> [(String, String)] {
        var labels: [String: String] = [:]
        for r in all { labels[r.region] = r.regionLabel }
        return labels.sorted { a, b in
            let ua = a.key == Self.unknown ? 1 : 0, ub = b.key == Self.unknown ? 1 : 0
            if ua != ub { return ua < ub }
            let ca = counts[a.key] ?? 0, cb = counts[b.key] ?? 0
            if ca != cb { return ca > cb }
            return a.value.localizedCompare(b.value) == .orderedAscending
        }.map { ($0.key, $0.value) }
    }

    /// The line traffic leaves from, following nested groups; the groups on
    /// the way when the main group's choice is itself a group.
    private var exitPath: (path: [String], exit: String?) {
        guard let g = group else { return ([], nil) }
        let groups = Dictionary((model.status?.groups ?? []).map { ($0.name, $0) }, uniquingKeysWith: { a, _ in a })
        var path = [g.name]
        var cur = g.selected
        for _ in 0 ..< 8 {
            guard let x = groups[cur] else { break }
            path.append(cur)
            cur = x.selected.isEmpty ? (x.now ?? "") : x.selected
        }
        let exit = (g.now?.isEmpty == false ? g.now : nil) ?? (cur.isEmpty ? nil : cur)
        return (path, exit)
    }

    private var current: String? {
        guard let e = exitPath.exit, e != "DIRECT", e != "REJECT" else { return nil }
        return e
    }

    private func currentTag(for name: String) -> String? {
        guard name == current else { return nil }
        if group?.selected == name { return Words.ui("loc.current") }
        if let auto, group?.selected == auto { return Words.ui("loc.autoUsing") }
        return Words.ui("loc.exitNow")
    }

    // MARK: Body

    var body: some View {
        NavigationStack {
            let lines = self.all
            let searched = bySearch(lines)
            let srcOpts = sourceOptions(lines)
            let srcOn = src != "all" && srcOpts.contains { $0.0 == src } ? src : "all"
            let regionCounts = Dictionary(grouping: searched.filter { srcOn == "all" || $0.source == srcOn }, by: \.region).mapValues(\.count)
            let regionOpts = regionOptions(lines, counts: regionCounts)
            let regionOn = region != "all" && regionOpts.contains { $0.0 == region } ? region : "all"
            let rows = filtered(searched, srcOn: srcOn, regionOn: regionOn)
            let isFiltered = rows.count != lines.count

            ScrollViewReader { proxy in
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 12) {
                        choiceCards
                        if !members.isEmpty {
                            if regionOpts.count > 1 {
                                RegionChips(options: regionOpts.filter { (regionCounts[$0.0] ?? 0) > 0 || $0.0 == regionOn },
                                            counts: regionCounts, total: regionCounts.values.reduce(0, +),
                                            selected: regionOn) { region = $0 }
                            }
                            if isFiltered || !query.isEmpty {
                                HStack {
                                    Text(Words.ui("loc.shown", ["n": String(rows.count), "total": String(lines.count)]))
                                        .font(.caption).foregroundStyle(.secondary)
                                    Spacer()
                                    Button(Words.ui("loc.clear"), action: clear).font(.caption)
                                }
                                .padding(.horizontal, 4)
                            }
                            if rows.isEmpty {
                                VStack(spacing: 8) {
                                    Text(Words.ui("loc.noMatch")).foregroundStyle(.secondary)
                                    Button(Words.ui("loc.clear"), action: clear)
                                }
                                .frame(maxWidth: .infinity)
                                .padding(24)
                                .background(.background, in: RoundedRectangle(cornerRadius: 14))
                            }
                            ForEach(sections(rows), id: \.key) { s in
                                section(s)
                            }
                        }
                        policyGroupsLink
                    }
                    .padding(.horizontal, 16)
                    .padding(.top, 4)
                    .padding(.bottom, tabBarClearance + 12)
                }
                .background(Color(.systemGroupedBackground))
                .quietSearch(text: $query, prompt: Words.ui("loc.search"))
                .toolbar {
                    ToolbarItem(placement: .topBarLeading) {
                        Button(isFiltered ? Words.ui("loc.testN", ["n": String(rows.count)]) : Words.ui("loc.test")) {
                            model.test(names: rows.map(\.name))
                        }
                        .disabled(model.busy || !model.running || rows.isEmpty)
                    }
                    ToolbarItemGroup(placement: .topBarTrailing) {
                        if current != nil {
                            Button {
                                locate(proxy, all: lines, rows: rows, auto: false)
                            } label: {
                                Label(Words.ui("loc.locate"), systemImage: "scope")
                            }
                        }
                        filterMenu(srcOpts: srcOpts, srcOn: srcOn)
                    }
                }
                .navigationTitle(Words.ui("loc.title"))
                .onAppear {
                    model.loadNodes()
                    model.loadRegions()
                    model.loadDelays()
                }
                // Opening the page shows the current line, once it is there.
                .onChange(of: lines.contains { $0.name == current }, initial: true) { _, there in
                    guard there, !shownOnce else { return }
                    shownOnce = true
                    locate(proxy, all: lines, rows: rows, auto: true)
                }
                .alert(Words.ui("loc.nickname"), isPresented: Binding(get: { renaming != nil }, set: { if !$0 { renaming = nil } })) {
                    TextField(renaming?.place.label ?? "", text: $draft)
                    Button("Cancel", role: .cancel) {}
                    Button("OK") { saveNickname() }
                }
            }
        }
    }

    // MARK: Parts

    private func filtered(_ searched: [Row], srcOn: String, regionOn: String) -> [Row] {
        var out = searched.filter { (srcOn == "all" || $0.source == srcOn) && (regionOn == "all" || $0.region == regionOn) }
        if sort == "speed" {
            func speed(_ name: String) -> Int {
                guard let d = model.delays[name] else { return 100_000_000 }
                if let e = d.error, !e.isEmpty { return 1_000_000_000 }
                return d.ms ?? 100_000_000
            }
            out.sort { speed($0.name) < speed($1.name) }
        }
        return out
    }

    private struct LineSection {
        var key: String
        var label: String
        var code: String
        var rows: [Row]
    }

    private func sections(_ rows: [Row]) -> [LineSection] {
        var order: [String] = []
        var map: [String: LineSection] = [:]
        for r in rows {
            let key = by == "sub" ? r.source : by == "place" ? r.region : ""
            if map[key] == nil {
                order.append(key)
                map[key] = LineSection(key: key, label: by == "sub" ? r.sourceLabel : by == "place" ? r.regionLabel : "",
                                   code: by == "place" && r.region != Self.unknown ? r.region : "", rows: [])
            }
            map[key]?.rows.append(r)
        }
        var list = order.compactMap { map[$0] }
        if by == "sub", sort == "default" {
            list.sort { a, b in
                if a.key == Self.manual { return false }
                if b.key == Self.manual { return true }
                return a.label.localizedCompare(b.label) == .orderedAscending
            }
        }
        return list
    }

    @ViewBuilder
    private func section(_ s: LineSection) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            if !s.label.isEmpty {
                HStack(spacing: 6) {
                    if !s.code.isEmpty { Text(flagEmoji(s.code)) }
                    Text(s.label).font(.footnote.weight(.semibold))
                    Text("\(s.rows.count)").font(.footnote).foregroundStyle(.secondary)
                }
                .padding(.horizontal, 4)
                .padding(.top, 6)
            }
            if view == "card" {
                LazyVGrid(columns: [GridItem(.flexible(), spacing: 10), GridItem(.flexible(), spacing: 10)], spacing: 10) {
                    ForEach(s.rows) { r in
                        LineCard(row: r, tag: currentTag(for: r.name), flash: flash == r.name)
                            .id(r.name)
                            .onTapGesture { model.choose(r.name) }
                            .contextMenu { renameButton(r) }
                    }
                }
            } else {
                VStack(spacing: 0) {
                    ForEach(Array(s.rows.enumerated()), id: \.element.id) { i, r in
                        if i > 0 { Divider().padding(.leading, 56) }
                        LineRow(row: r, tag: currentTag(for: r.name), flash: flash == r.name, showSource: by != "sub")
                            .id(r.name)
                            .onTapGesture { model.choose(r.name) }
                            .contextMenu { renameButton(r) }
                    }
                }
                .background(.background, in: RoundedRectangle(cornerRadius: 14))
                .clipShape(RoundedRectangle(cornerRadius: 14))
            }
        }
    }

    private func renameButton(_ r: Row) -> some View {
        Button {
            draft = r.nick ?? r.place.label
            renaming = r
        } label: {
            Label(Words.ui("loc.nickname"), systemImage: "pencil")
        }
    }

    private func saveNickname() {
        guard let r = renaming else { return }
        renaming = nil
        let v = draft.trimmingCharacters(in: .whitespaces)
        let next = v.isEmpty || v == r.place.label || v == r.name ? "" : v
        guard next != (r.nick ?? "") else { return }
        model.setNickname(r.name, next)
    }

    /// "Connecting directly", Auto and nested groups: choices above the list.
    @ViewBuilder
    private var choiceCards: some View {
        if group?.selected == "DIRECT", !members.isEmpty {
            HStack(spacing: 0) {
                Rectangle().fill(Color.accentColor).frame(width: 3)
                VStack(alignment: .leading, spacing: 2) {
                    Text(Words.ui("loc.directNow")).font(.subheadline.weight(.medium))
                    Text(Words.ui("loc.directNowHint")).font(.caption).foregroundStyle(.secondary)
                }
                .padding(12)
                Spacer(minLength: 0)
            }
            .background(.background, in: RoundedRectangle(cornerRadius: 14))
            .clipShape(RoundedRectangle(cornerRadius: 14))
        }
        if let auto {
            ChoiceCard(icon: "sparkles", title: Words.ui("home.auto"), detail: Words.ui("loc.autoBody"), on: group?.selected == auto, large: true)
                .onTapGesture { model.choose(auto) }
        }
        ForEach(subGroups, id: \.self) { name in
            let g = model.status?.groups?.first { $0.name == name }
            let using = g.flatMap { ($0.now?.isEmpty == false ? $0.now : nil) ?? ($0.selected.isEmpty ? nil : $0.selected) }
            let nick = using.flatMap { model.status?.nicknames?[$0] } ?? using
            ChoiceCard(icon: "square.stack.3d.up", title: name,
                       detail: Words.ui("loc.groupChoice") + (nick.map { " · " + Words.ui("loc.groupUsing", ["name": $0]) } ?? ""),
                       on: group?.selected == name, large: false)
                .onTapGesture { model.choose(name) }
        }
    }

    /// Every policy group (Advanced), as before.
    @ViewBuilder
    private var policyGroupsLink: some View {
        let others = (model.status?.groups ?? []).filter { $0.name != group?.name }
        if !others.isEmpty {
            VStack(alignment: .leading, spacing: 6) {
                Text("Advanced: policy groups").font(.footnote.weight(.semibold)).padding(.horizontal, 4).padding(.top, 10)
                VStack(spacing: 0) {
                    ForEach(Array(others.enumerated()), id: \.element.id) { i, g in
                        if i > 0 { Divider().padding(.leading, 16) }
                        NavigationLink {
                            GroupView(name: g.name)
                        } label: {
                            HStack {
                                GroupSummaryRow(group: g)
                                Spacer()
                                Image(systemName: "chevron.right").font(.caption.weight(.semibold)).foregroundStyle(.tertiary)
                            }
                            .padding(.horizontal, 16)
                            .padding(.vertical, 10)
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                    }
                }
                .background(.background, in: RoundedRectangle(cornerRadius: 14))
            }
        }
    }

    private func filterMenu(srcOpts: [(String, String)], srcOn: String) -> some View {
        Menu {
            if srcOpts.count > 1 {
                Picker(Words.ui("loc.filterSource"), selection: $src) {
                    Text(Words.ui("loc.all")).tag("all")
                    ForEach(srcOpts, id: \.0) { Text($0.1).tag($0.0) }
                }
                .pickerStyle(.menu)
            }
            Picker(Words.ui("loc.group"), selection: $by) {
                Text(Words.ui("loc.byPlace")).tag("place")
                Text(Words.ui("loc.bySub")).tag("sub")
                Text(Words.ui("loc.noGroup")).tag("none")
            }
            .pickerStyle(.menu)
            Picker(Words.ui("loc.sort"), selection: $sort) {
                Text(Words.ui("loc.sortDefault")).tag("default")
                Text(Words.ui("loc.sortSpeed")).tag("speed")
            }
            .pickerStyle(.menu)
            Picker(Words.ui("loc.view"), selection: $view) {
                Label(Words.ui("loc.viewList"), systemImage: "list.bullet").tag("list")
                Label(Words.ui("loc.viewCards"), systemImage: "square.grid.2x2").tag("card")
            }
            .pickerStyle(.inline)
        } label: {
            Label("Filter", systemImage: srcOn == "all" ? "line.3.horizontal.decrease.circle" : "line.3.horizontal.decrease.circle.fill")
        }
    }

    private func clear() {
        src = "all"
        region = "all"
        query = ""
    }

    /// Shows the current line: clears filters that hide it, scrolls to it
    /// and highlights it for a moment. On the first look (auto) it only
    /// scrolls, and not when filters hide it.
    private func locate(_ proxy: ScrollViewProxy, all: [Row], rows: [Row], auto: Bool) {
        guard let current, all.contains(where: { $0.name == current }) else { return }
        if !rows.contains(where: { $0.name == current }) {
            if auto { return }
            clear()
        }
        Task { @MainActor in
            try? await Task.sleep(for: .milliseconds(60))
            if auto {
                proxy.scrollTo(current, anchor: .center)
            } else {
                withAnimation { proxy.scrollTo(current, anchor: .center) }
                flash = current
                try? await Task.sleep(for: .milliseconds(1800))
                if flash == current { flash = nil }
            }
        }
    }
}

// MARK: Rows and cards

/// "🇯🇵 Japan 01  [Current]" / "Japan · 1.2.3.4 · Checked from its real exit IP · Sub" / bars and ms.
private struct LineRow: View {
    @EnvironmentObject private var model: AppModel
    let row: LinesView.Row
    let tag: String?
    let flash: Bool
    let showSource: Bool

    var body: some View {
        HStack(spacing: 12) {
            Text(row.place.flag).font(.title2).frame(width: 28)
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 6) {
                    Text(row.nick ?? row.place.label).font(.subheadline.weight(.medium)).lineLimit(1)
                    if let tag { CurrentTag(text: tag) }
                }
                Text(detail).font(.caption).foregroundStyle(.secondary).lineLimit(1)
            }
            Spacer(minLength: 4)
            DelayCell(delay: model.delays[row.name])
        }
        .padding(.horizontal, 14)
        .padding(.vertical, 10)
        .background(flash ? Color.accentColor.opacity(0.2) : tag != nil ? Color.accentColor.opacity(0.08) : Color.clear)
        .overlay(alignment: .leading) {
            if tag != nil { Rectangle().fill(Color.accentColor).frame(width: 3) }
        }
        .contentShape(Rectangle())
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(tag != nil ? [.isButton, .isSelected] : .isButton)
    }

    private var detail: String {
        var parts = [row.place.place]
        if row.place.measured, let ip = model.regions[row.name]?.ip, !ip.isEmpty { parts.append(ip) }
        parts.append(Words.ui(row.place.measured ? "loc.measured" : "loc.guessed"))
        if showSource { parts.append(row.sourceLabel) }
        if row.nick != nil { parts.append(row.place.label) }
        if let d = model.delays[row.name], let cause = Words.delayFailure(d)?.cause { parts.append(cause) }
        return parts.joined(separator: " · ")
    }
}

private struct LineCard: View {
    @EnvironmentObject private var model: AppModel
    let row: LinesView.Row
    let tag: String?
    let flash: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack {
                Text(row.place.flag).font(.title3)
                Spacer()
                if let tag { CurrentTag(text: tag) }
            }
            Text(row.nick ?? row.place.label).font(.subheadline.weight(.medium)).lineLimit(1)
            Text(row.place.place).font(.caption).foregroundStyle(.secondary).lineLimit(1)
            DelayCell(delay: model.delays[row.name])
        }
        .padding(12)
        .frame(maxWidth: .infinity, alignment: .leading)
        .background(flash ? Color.accentColor.opacity(0.2) : Color(.systemBackground), in: RoundedRectangle(cornerRadius: 14))
        .overlay {
            if tag != nil { RoundedRectangle(cornerRadius: 14).stroke(Color.accentColor, lineWidth: 1.5) }
        }
        .contentShape(Rectangle())
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(tag != nil ? [.isButton, .isSelected] : .isButton)
    }
}

private struct CurrentTag: View {
    let text: String

    var body: some View {
        Text(text)
            .font(.caption2.weight(.medium))
            .padding(.horizontal, 7)
            .padding(.vertical, 1)
            .background(Color.accentColor, in: Capsule())
            .foregroundStyle(.white)
            .lineLimit(1)
            .fixedSize()
    }
}

/// Bars and milliseconds, or why the test failed; a day old is greyed out.
private struct DelayCell: View {
    let delay: Delay?

    private var stale: Bool {
        guard let at = delay?.at else { return false }
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        guard let d = f.date(from: at) ?? ISO8601DateFormatter().date(from: at) else { return false }
        return Date.now.timeIntervalSince(d) > 24 * 3600
    }

    var body: some View {
        let q = Quality(delay)
        HStack(spacing: 6) {
            HStack(alignment: .bottom, spacing: 2) {
                ForEach(1 ... 3, id: \.self) { i in
                    Capsule()
                        .fill(i <= q.bars ? (stale ? Color.secondary : barColor(q)) : Color.secondary.opacity(0.2))
                        .frame(width: 3, height: CGFloat(4 + i * 3))
                }
            }
            if let d = delay {
                if let ms = d.ms {
                    Text("\(ms) ms").font(.caption.monospacedDigit()).foregroundStyle(stale ? Color.secondary : latencyColor(ms))
                } else {
                    Text(Words.delayFailure(d)?.label ?? String(localized: "Timeout")).font(.caption).foregroundStyle(stale ? Color.secondary : Color.red)
                }
            } else {
                Text("—").font(.caption).foregroundStyle(.tertiary)
            }
        }
        .accessibilityHint(stale ? Words.ui("loc.stale") : "")
    }

    private func barColor(_ q: Quality) -> Color {
        switch q {
        case .great: return .green
        case .ok: return .yellow
        default: return .red
        }
    }
}

/// A choice above the list (Auto, a nested group), ringed when chosen.
private struct ChoiceCard: View {
    let icon: String
    let title: String
    let detail: String
    let on: Bool
    let large: Bool

    var body: some View {
        HStack(spacing: 12) {
            Image(systemName: icon)
                .font(large ? .body : .subheadline)
                .foregroundStyle(large ? Color.accentColor : Color.secondary)
                .frame(width: large ? 36 : 30, height: large ? 36 : 30)
                .background((large ? Color.accentColor : Color.secondary).opacity(0.12), in: Circle())
            VStack(alignment: .leading, spacing: 2) {
                Text(title).font(large ? .headline : .subheadline.weight(.medium)).lineLimit(1)
                Text(detail).font(.caption).foregroundStyle(.secondary).lineLimit(2)
            }
            Spacer(minLength: 0)
            if on {
                Image(systemName: "checkmark.circle.fill").foregroundStyle(Color.accentColor)
            }
        }
        .padding(large ? 14 : 12)
        .background(.background, in: RoundedRectangle(cornerRadius: 14))
        .overlay {
            if on { RoundedRectangle(cornerRadius: 14).stroke(Color.accentColor, lineWidth: 1.5) }
        }
        .contentShape(Rectangle())
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(on ? [.isButton, .isSelected] : .isButton)
    }
}

/// "All 24  🇯🇵 Japan 8  🇭🇰 Hong Kong 6 …  3 more": the most used regions,
/// the rest in a menu.
private struct RegionChips: View {
    let options: [(String, String)]
    let counts: [String: Int]
    let total: Int
    let selected: String
    let pick: (String) -> Void

    private let max = 5

    var body: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                chip("all", Words.ui("loc.all"), count: total)
                ForEach(Array(options.prefix(max)), id: \.0) { o in
                    chip(o.0, o.1, count: counts[o.0] ?? 0)
                }
                let rest = Array(options.dropFirst(max))
                if !rest.isEmpty {
                    Menu {
                        ForEach(rest, id: \.0) { o in
                            Button {
                                pick(o.0)
                            } label: {
                                Text("\(o.0 == "?" ? "🌐" : flagEmoji(o.0)) \(o.1)  \(counts[o.0] ?? 0)")
                            }
                        }
                    } label: {
                        let on = rest.contains { $0.0 == selected }
                        Text(on ? (rest.first { $0.0 == selected }?.1 ?? "") : Words.ui("loc.moreRegions", ["n": String(rest.count)]))
                            .font(.subheadline)
                            .padding(.horizontal, 12)
                            .padding(.vertical, 6)
                            .background(on ? Color.accentColor : Color(.secondarySystemGroupedBackground), in: Capsule())
                            .foregroundStyle(on ? Color.white : Color.primary)
                    }
                }
            }
            .padding(.horizontal, 2)
        }
        .accessibilityLabel(Words.ui("loc.filterRegion"))
    }

    private func chip(_ key: String, _ label: String, count: Int) -> some View {
        let on = key == selected
        return Button {
            pick(key)
        } label: {
            HStack(spacing: 4) {
                if key != "all" { Text(key == "?" ? "🌐" : flagEmoji(key)) }
                Text(label)
                Text("\(count)").foregroundStyle(on ? Color.white.opacity(0.8) : Color.secondary)
            }
            .font(.subheadline)
            .padding(.horizontal, 12)
            .padding(.vertical, 6)
            .background(on ? Color.accentColor : Color(.secondarySystemGroupedBackground), in: Capsule())
            .foregroundStyle(on ? Color.white : Color.primary)
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(on ? .isSelected : [])
    }
}
