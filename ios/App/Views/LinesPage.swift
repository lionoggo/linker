import SwiftUI

/// Lines: the main group's lines, as the desktop's Lines page
/// (web/src/pages/Locations.tsx, v0.3.9). One row of controls: the most
/// used regions as chips, search and a filter menu (source, grouping, sort,
/// list or cards) in the navigation bar. The line in use is marked in the
/// list, a button finds it, and the page scrolls to it when it opens.
struct LinesView: View {
    @EnvironmentObject private var model: AppModel
    @Environment(\.linkerAccent) private var accent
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
    @State private var adding: AddSheet?
    @State private var scanning = false

    private enum AddSheet: String, Identifiable {
        case subscription, paste
        var id: String { rawValue }
    }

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

    /// The main group's automatic member (url-test or smart): "Auto".
    private var auto: String? { model.autoMember }

    private var choices: [String] {
        (group?.members ?? []).filter { $0 != auto && $0 != "DIRECT" && $0 != "REJECT" }
    }

    /// Nested groups other than Auto: choices of their own, above the list.
    private var subGroups: [String] { choices.filter { groupNames.contains($0) } }
    private var members: [String] { choices.filter { !groupNames.contains($0) } }

    /// Without an automatic group, one can be added; it needs lines to pick from
    /// (an imported Clash config often has none, as on the desktop).
    private var offerAuto: Bool { auto == nil && group != nil && members.count >= 2 }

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
                    LazyVStack(alignment: .leading, spacing: Space.m) {
                        if model.lostMainGroup {
                            LostLinesCard(busy: model.busy) { model.addAutoGroup() }
                        }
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
                                        .font(.lkCaption.monospacedDigit()).foregroundStyle(Palette.muted)
                                    Spacer()
                                    Button(Words.ui("loc.clear"), action: clear)
                                        .font(.lkCaption.weight(.medium))
                                        .foregroundStyle(accent.ink)
                                }
                                .padding(.horizontal, Space.xs)
                            }
                            if rows.isEmpty {
                                VStack(spacing: Space.s) {
                                    Image(systemName: "line.3.horizontal.decrease.circle")
                                        .font(.title2)
                                        .foregroundStyle(Palette.muted)
                                    Text(Words.ui("loc.noMatch")).font(.lkBody).foregroundStyle(Palette.muted)
                                    Button(Words.ui("loc.clear"), action: clear)
                                        .font(.lkBodyEmphasis)
                                        .foregroundStyle(accent.ink)
                                }
                                .frame(maxWidth: .infinity)
                                .padding(Space.l)
                                .card()
                            }
                            ForEach(sections(rows), id: \.key) { s in
                                section(s)
                            }
                        }
                    }
                    .padding(.horizontal, Space.l)
                    .padding(.top, Space.xs)
                    .padding(.bottom, tabBarClearance + Space.m)
                }
                .background(Palette.bg)
                .sensoryFeedback(.selection, trigger: group?.selected)
                // A standard search field under the title, and one group of
                // toolbar actions: test, more (find the current line,
                // filters), add.
                .searchable(text: $query, placement: .navigationBarDrawer(displayMode: .automatic), prompt: Words.ui("loc.search"))
                // Pull down to test the lines shown (a phone tests only
                // while Linker is on: that is the VPN).
                .refreshable {
                    if model.running, !rows.isEmpty { model.test(names: rows.map(\.name)) }
                }
                .toolbar {
                    // Test speed on the leading side, filters and Add on the
                    // trailing side: with all three trailing there is no
                    // room for a centred title, and iOS 26 moves it to the
                    // leading edge (Lines only, unlike every other page).
                    ToolbarItem(placement: .topBarLeading) {
                        Button {
                            model.test(names: rows.map(\.name))
                        } label: {
                            Label(isFiltered ? Words.ui("loc.testN", ["n": String(rows.count)]) : Words.ui("loc.test"), systemImage: "speedometer")
                        }
                        .disabled(model.busy || !model.running || rows.isEmpty)
                    }
                    ToolbarItemGroup(placement: .topBarTrailing) {
                        filterMenu(srcOpts: srcOpts, srcOn: srcOn, locate: current == nil ? nil : { locate(proxy, all: lines, rows: rows, auto: false) })
                        addMenu
                    }
                }
                .navigationTitle(Words.ui("loc.title"))
                .navigationBarTitleDisplayMode(.inline)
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
                    Button(Words.ui("phone.cancel"), role: .cancel) {}
                    Button(Words.ui("phone.ok")) { saveNickname() }
                }
                .sheet(item: $adding) { which in
                    switch which {
                    case .subscription: AddSubscriptionView().presentationDetents([.medium, .large])
                    case .paste: PasteLinesView().presentationDetents([.medium, .large])
                    }
                }
                .fullScreenCover(isPresented: $scanning) {
                    ScanQRView { model.addText($0) }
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
        VStack(alignment: .leading, spacing: Space.s) {
            if !s.label.isEmpty {
                SectionLabel(text: s.label, count: s.rows.count, flag: s.code.isEmpty ? nil : s.code)
                    .padding(.top, Space.s)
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
                        if i > 0 { Divider().overlay(Palette.line).padding(.leading, 58) }
                        LineRow(row: r, tag: currentTag(for: r.name), flash: flash == r.name, showSource: by != "sub")
                            .id(r.name)
                            .onTapGesture { model.choose(r.name) }
                            .contextMenu { renameButton(r) }
                    }
                }
                .clipShape(RoundedRectangle(cornerRadius: Radius.card, style: .continuous))
                .card(padding: 0)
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
                Rectangle().fill(accent.color).frame(width: 3)
                VStack(alignment: .leading, spacing: 2) {
                    Text(Words.ui("loc.directNow")).font(.lkBodyEmphasis).foregroundStyle(Palette.fg)
                    Text(Words.ui("loc.directNowHint")).font(.lkCaption).foregroundStyle(Palette.muted)
                }
                .padding(Space.m)
                Spacer(minLength: 0)
            }
            .background(accent.color.opacity(0.08))
            .clipShape(RoundedRectangle(cornerRadius: Radius.card, style: .continuous))
            .card(padding: 0)
        }
        if auto != nil || offerAuto || !subGroups.isEmpty {
            VStack(spacing: 0) {
                if let auto {
                    ChoiceRow(icon: "sparkles", title: Words.ui("home.auto"), detail: Words.ui("loc.autoBody"), on: group?.selected == auto)
                        .onTapGesture { model.choose(auto) }
                } else if offerAuto {
                    ChoiceRow(icon: "sparkles", title: Words.ui("home.auto"), detail: Words.ui("loc.autoBody"), add: model.addAutoGroup)
                }
                ForEach(Array(subGroups.enumerated()), id: \.element) { i, name in
                    if i > 0 || auto != nil || offerAuto { Divider().overlay(Palette.line).padding(.leading, 58) }
                    let g = model.status?.groups?.first { $0.name == name }
                    let using = g.flatMap { ($0.now?.isEmpty == false ? $0.now : nil) ?? ($0.selected.isEmpty ? nil : $0.selected) }
                    let nick = using.flatMap { model.status?.nicknames?[$0] } ?? using
                    ChoiceRow(icon: "square.stack.3d.up", title: name,
                              detail: Words.ui("loc.groupChoice") + (nick.map { " · " + Words.ui("loc.groupUsing", ["name": $0]) } ?? ""),
                              on: group?.selected == name)
                        .onTapGesture { model.choose(name) }
                }
            }
            .clipShape(RoundedRectangle(cornerRadius: Radius.card, style: .continuous))
            .card(padding: 0)
        }
    }

    /// Lines > Add, as the desktop's: a subscription, pasted links or a
    /// config, or a scanned QR code.
    private var addMenu: some View {
        Menu {
            Button {
                adding = .subscription
            } label: {
                Label(Words.ui("home.addSub"), systemImage: "dot.radiowaves.up.forward")
            }
            Button {
                adding = .paste
            } label: {
                Label(Words.ui("imp.title"), systemImage: "doc.on.clipboard")
            }
            Button {
                scanning = true
            } label: {
                Label(Words.ui("phone.scanQR"), systemImage: "qrcode.viewfinder")
            }
        } label: {
            Label(Words.ui("loc.add"), systemImage: "plus")
        }
        .disabled(model.busy)
    }

    private func filterMenu(srcOpts: [(String, String)], srcOn: String, locate: (() -> Void)?) -> some View {
        Menu {
            if let locate {
                Button(action: locate) {
                    Label(Words.ui("loc.locate"), systemImage: "scope")
                }
            }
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
            Label(Words.ui("phone.filter"), systemImage: srcOn == "all" ? "line.3.horizontal.decrease" : "line.3.horizontal.decrease.circle.fill")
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
/// The line in use has the desktop's accent bar and tint.
private struct LineRow: View {
    @EnvironmentObject private var model: AppModel
    @Environment(\.linkerAccent) private var accent
    let row: LinesView.Row
    let tag: String?
    let flash: Bool
    let showSource: Bool

    var body: some View {
        HStack(spacing: Space.m) {
            FlagView(code: row.place.code, size: .title2)
                .frame(width: 30)
            VStack(alignment: .leading, spacing: 2) {
                HStack(spacing: 6) {
                    // The whole name, on as many lines as it needs: similar
                    // lines often differ only at the end (V2EX #346).
                    Text(row.nick ?? row.place.label)
                        .font(.lkBodyEmphasis)
                        .foregroundStyle(Palette.fg)
                        .fixedSize(horizontal: false, vertical: true)
                    if let tag { Badge(text: tag, tone: .accent, filled: true) }
                }
                // A renamed line's own name is here, whole too.
                Text(detail).font(.lkCaption).foregroundStyle(Palette.muted).lineLimit(row.nick == nil ? 1 : nil)
            }
            Spacer(minLength: Space.xs)
            LatencyView(delay: model.delays[row.name], bars: true)
        }
        .padding(.horizontal, 14)
        .padding(.vertical, Space.m - 1)
        .background(flash ? accent.color.opacity(0.2) : tag != nil ? accent.color.opacity(0.08) : Color.clear)
        .overlay(alignment: .leading) {
            if tag != nil { Rectangle().fill(accent.color).frame(width: 3) }
        }
        .animation(.easeOut(duration: 0.3), value: flash)
        .contentShape(Rectangle())
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(tag != nil ? [.isButton, .isSelected] : .isButton)
    }

    private var detail: String {
        // Short enough for one line: the place, then the exit IP when it
        // was measured (else that the place is guessed from the name).
        // A renamed line shows its own name first and drops the IP.
        var parts = [row.place.place]
        if row.nick != nil {
            parts.insert(row.place.label, at: 0)
        } else if row.place.measured, let ip = model.regions[row.name]?.ip, !ip.isEmpty {
            parts.append(ip)
        } else if !row.place.measured {
            parts.append(Words.ui("loc.guessed"))
        }
        if let d = model.delays[row.name], let cause = Words.delayFailure(d)?.cause { parts.append(cause) }
        return parts.joined(separator: " · ")
    }
}

/// A line as a card (the Cards view): ringed in the accent when in use.
private struct LineCard: View {
    @EnvironmentObject private var model: AppModel
    @Environment(\.linkerAccent) private var accent
    @Environment(\.displayScale) private var scale
    let row: LinesView.Row
    let tag: String?
    let flash: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: Space.xs) {
            HStack {
                FlagView(code: row.place.code, size: .title3)
                Spacer()
                if let tag { Badge(text: tag, tone: .accent, filled: true) }
            }
            Text(row.nick ?? row.place.label)
                .font(.lkBodyEmphasis)
                .foregroundStyle(Palette.fg)
                .fixedSize(horizontal: false, vertical: true)
            Text(row.place.place).font(.lkCaption).foregroundStyle(Palette.muted).lineLimit(1)
            LatencyView(delay: model.delays[row.name], bars: true)
                .padding(.top, 2)
        }
        .padding(Space.m)
        // Names grow; the two cards of a row stay the same height.
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(Palette.panel, in: RoundedRectangle(cornerRadius: Radius.card, style: .continuous))
        .background {
            if flash || tag != nil {
                RoundedRectangle(cornerRadius: Radius.card, style: .continuous)
                    .fill(accent.color.opacity(flash ? 0.2 : 0.08))
            }
        }
        .overlay {
            RoundedRectangle(cornerRadius: Radius.card, style: .continuous)
                .strokeBorder(tag != nil ? accent.color : Palette.line, lineWidth: tag != nil ? 1.5 : 1 / scale)
        }
        .contentShape(Rectangle())
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(tag != nil ? [.isButton, .isSelected] : .isButton)
    }
}

/// A choice above the list (Auto, a nested group), as a row like a line's:
/// chosen, it has the same tint and bar. With add it is the offer to add an
/// automatic group, and only its button acts.
private struct ChoiceRow: View {
    @EnvironmentObject private var model: AppModel
    @Environment(\.linkerAccent) private var accent
    let icon: String
    let title: String
    let detail: String
    var on = false
    var add: (() -> Void)?

    var body: some View {
        if let add {
            HStack(spacing: Space.m) {
                label.accessibilityElement(children: .combine)
                Button(Words.ui("loc.autoAdd"), action: add)
                    .buttonStyle(.bordered)
                    .disabled(model.busy)
                    .accessibilityLabel(Words.ui("loc.autoAddLabel"))
            }
            .padding(.horizontal, 14)
            .padding(.vertical, Space.m - 1)
        } else {
            HStack(spacing: Space.m) {
                label
                if on {
                    Image(systemName: "checkmark.circle.fill")
                        .font(.title3)
                        .foregroundStyle(accent.color)
                        .accessibilityHidden(true)
                }
            }
            .padding(.horizontal, 14)
            .padding(.vertical, Space.m - 1)
            .background(on ? accent.color.opacity(0.08) : Color.clear)
            .overlay(alignment: .leading) {
                if on { Rectangle().fill(accent.color).frame(width: 3) }
            }
            .contentShape(Rectangle())
            .accessibilityElement(children: .combine)
            .accessibilityAddTraits(on ? [.isButton, .isSelected] : .isButton)
        }
    }

    private var label: some View {
        HStack(spacing: Space.m) {
            Image(systemName: icon)
                .font(.subheadline)
                .foregroundStyle(Palette.muted)
                .frame(width: 30, height: 30)
                .background(Palette.fg.opacity(0.06), in: Circle())
            VStack(alignment: .leading, spacing: 2) {
                Text(title).font(.lkBodyEmphasis).foregroundStyle(Palette.fg).lineLimit(1)
                Text(detail).font(.lkCaption).foregroundStyle(Palette.muted).fixedSize(horizontal: false, vertical: true)
            }
            Spacer(minLength: 0)
        }
    }
}

/// The main group was made automatic, so there is no line to choose here:
/// the lines are all still there, and one tap brings the list back (the
/// desktop's data-lines-lost card).
private struct LostLinesCard: View {
    let busy: Bool
    let restore: () -> Void

    var body: some View {
        VStack(spacing: Space.s) {
            Text(Words.ui("loc.lostTitle"))
                .font(.lkBodyEmphasis)
                .foregroundStyle(Palette.fg)
            Text(Words.ui("loc.lostBody"))
                .font(.lkCaption)
                .foregroundStyle(Palette.muted)
                .multilineTextAlignment(.center)
            Button(Words.ui("loc.lostAction"), action: restore)
                .buttonStyle(PrimaryButtonStyle())
                .fixedSize()
                .disabled(busy)
                .padding(.top, Space.xs)
        }
        .frame(maxWidth: .infinity)
        .padding(Space.l)
        .card()
    }
}

/// "All 24  🇯🇵 Japan 8  🇭🇰 Hong Kong 6 …  3 more": the most used regions,
/// the rest in a menu. The desktop's filter chips.
private struct RegionChips: View {
    let options: [(String, String)]
    let counts: [String: Int]
    let total: Int
    let selected: String
    let pick: (String) -> Void

    private let max = 5

    var body: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: Space.s) {
                Chip(on: selected == "all", count: total, action: { pick("all") }) {
                    Text(Words.ui("loc.all"))
                }
                ForEach(Array(options.prefix(max)), id: \.0) { o in
                    Chip(on: selected == o.0, count: counts[o.0] ?? 0, action: { pick(o.0) }) {
                        HStack(spacing: Space.xs) {
                            FlagView(code: o.0, size: .subheadline)
                            Text(o.1)
                        }
                    }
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
                        ChipFace(on: on) {
                            HStack(spacing: 3) {
                                Text(on ? (rest.first { $0.0 == selected }?.1 ?? "") : Words.ui("loc.moreRegions", ["n": String(rest.count)]))
                                Image(systemName: "chevron.down").imageScale(.small)
                            }
                        }
                    }
                }
            }
            .padding(.horizontal, 1)
            .padding(.vertical, 1)
        }
        .accessibilityLabel(Words.ui("loc.filterRegion"))
    }
}
