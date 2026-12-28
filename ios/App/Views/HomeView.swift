import SwiftUI

/// Home, as docs/design/ui-standard.md §5.4 specifies after the desktop's
/// Home (web/src/pages/Home.tsx): a status card (state, a small Turn on /
/// Turn off button, one status sentence, speeds and a sparkline), the line
/// in use, the mode, and as many of the fastest lines as fit. No navigation
/// title, no big controls, no shortcut cards; it does not scroll at the
/// default text size. The button turns the VPN on and off.
struct HomeView: View {
    @EnvironmentObject private var model: AppModel
    @AppStorage(OnboardingView.key) private var guide = ""
    /// The tap that turned Linker on or off is in progress (the control
    /// shows a spinner only for its own action).
    @State private var toggling = false
    /// A mode just picked, shown until the status says it.
    @State private var pendingMode: String?
    /// Heights for fitting Fastest lines: the page and the cards above it.
    @State private var pageHeight: CGFloat = 0
    @State private var topHeight: CGFloat = 0

    var body: some View {
        NavigationStack {
            if model.status != nil, OnboardingView.shows(state: guide, nodes: model.status?.nodes) {
                OnboardingView()
            } else {
                home
            }
        }
    }

    // MARK: State, as the desktop works it out

    private var group: GroupState? { model.mainGroup }

    /// The line traffic leaves from now, following nested groups.
    private var node: String? {
        guard let g = group else { return nil }
        let n = (g.now?.isEmpty == false ? g.now : nil) ?? g.selected
        return n.isEmpty ? nil : n
    }

    private var isAuto: Bool {
        guard let g = group else { return false }
        return AppModel.isAutoGroup(g.selected, in: model.status)
    }

    /// DIRECT is no line at all: Home says so instead of naming a place.
    private var direct: Bool { node == "DIRECT" }

    private var place: Place? {
        guard let n = node, !direct else { return nil }
        let r = model.regions[n]
        return placeOf(n, country: r?.country, city: r?.city)
    }

    private var paused: Bool { model.running && model.status?.mode == "direct" }
    private var active: Bool { model.running && !paused }

    // MARK: Page

    private var home: some View {
        GeometryReader { geo in
            ScrollView {
                VStack(spacing: Space.m) {
                    VStack(spacing: Space.m) {
                        hero
                        lineCard
                        modeCard
                    }
                    .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { topHeight = $0 }
                    lowerCard
                }
                .padding(.horizontal, Space.l)
                .padding(.top, Space.s)
                .padding(.bottom, Space.l)
            }
            // Scrolls only when it must (accessibility text sizes).
            .scrollBounceBehavior(.basedOnSize)
            .onAppear { pageHeight = geo.size.height }
            .onChange(of: geo.size.height) { _, h in pageHeight = h }
        }
        .background(Palette.bg)
        // The status title is Home's header: no navigation title.
        .toolbar(.hidden, for: .navigationBar)
        .onAppear {
            model.loadRegions()
            model.loadDelays()
        }
        // Sites online: the requests, every 2 s while Linker is on.
        .task(id: model.running) {
            while model.running, !Task.isCancelled {
                model.loadRequests()
                try? await Task.sleep(for: .seconds(2))
            }
        }
        // The exit IP is measured once the line carries traffic.
        .onChange(of: model.running) { _, on in
            if on { model.loadRegions() }
        }
        .onChange(of: model.busy) { _, busy in
            if !busy { toggling = false }
        }
        .onChange(of: model.status?.mode) { _, _ in pendingMode = nil }
        .onChange(of: model.errorMessage) { _, e in
            if e != nil { pendingMode = nil }
        }
        .sensoryFeedback(trigger: model.running) { _, on in
            on ? SensoryFeedback.success : SensoryFeedback.impact(weight: .light)
        }
    }

    // MARK: Status card

    /// Dot, state and the small button on one row; one muted sentence (or
    /// the start error and its hint); speeds and the total on one line; a
    /// 36 pt sparkline.
    private var hero: some View {
        VStack(alignment: .leading, spacing: Space.s + 2) {
            HStack(spacing: Space.s + 2) {
                StatusDot(state: active ? .on : paused ? .paused : .off)
                Text(Words.ui(paused ? "home.paused" : model.running ? "home.connected" : "home.notConnected"))
                    .font(.lkTitle)
                    .foregroundStyle(Palette.fg)
                    .lineLimit(1)
                    .minimumScaleFactor(0.8)
                    .accessibilityAddTraits(.isHeader)
                Spacer(minLength: Space.s)
                toggleButton
            }

            statusLine

            HStack(alignment: .firstTextBaseline, spacing: Space.m) {
                speed("arrow.up", Words.ui("ov.upload"), model.traffic?.upBps)
                speed("arrow.down", Words.ui("ov.download"), model.traffic?.downBps)
                Spacer(minLength: Space.s)
                // The total since Linker started; opens Data usage, as the
                // desktop's "Usage ›".
                NavigationLink {
                    DataUsageView()
                } label: {
                    HStack(spacing: 2) {
                        if let t = model.traffic, let up = t.upTotal, let down = t.downTotal {
                            Text(formatBytes(up + down)).font(.lkNumber(.caption))
                        } else {
                            Text(Words.ui("home.usage")).font(.lkCaption)
                        }
                        Image(systemName: "chevron.right").font(.caption2.weight(.semibold))
                    }
                    .foregroundStyle(Palette.muted)
                    .lineLimit(1)
                    .frame(minHeight: 32)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(Text(Words.ui("home.usage")))
            }

            Sparkline(points: model.running ? model.traffic?.history ?? [] : [])
                .frame(height: 36)
        }
        .card(padding: Space.l)
    }

    /// Turn on (primary) when off, Turn off (ghost) when on; a spinner while
    /// its own action runs. Turning off stops the VPN; Direct mode is the
    /// pause, as on the desktop.
    private var toggleButton: some View {
        let on = model.running
        return Button {
            guard !model.busy else { return }
            toggling = true
            model.toggle()
        } label: {
            HStack(spacing: 5) {
                if toggling && model.busy {
                    ProgressView().controlSize(.small)
                }
                Text(Words.ui(on ? "home.turnOff" : "home.turnOn"))
            }
        }
        .buttonStyle(SmallButtonStyle(prominent: !on))
        .disabled(model.status == nil)
    }

    /// One muted sentence, as the desktop's status line: where traffic goes
    /// out, or why the last start failed with its hint (two lines at most).
    /// The line's quality is in the line card's bars, not repeated here.
    @ViewBuilder
    private var statusLine: some View {
        Group {
            if paused {
                Text(Words.ui("home.pausedBodyMode"))
                    .foregroundStyle(Palette.muted)
                    .lineLimit(2)
            } else if model.running {
                Text(usingText)
                    .foregroundStyle(Palette.muted)
                    .lineLimit(2)
            } else if let error = model.status?.lastError, !error.isEmpty {
                let known = Words.reason(model.status?.lastErrorCode, model.status?.lastErrorArgs)
                (Text(known?.text ?? error).foregroundStyle(Palette.bad)
                    + Text((known?.hint).map { $0.isEmpty ? "" : " " + $0 } ?? "").foregroundStyle(Palette.muted))
                    .lineLimit(2)
            } else {
                Text(Words.ui("home.tapToConnect"))
                    .foregroundStyle(Palette.muted)
                    .lineLimit(1)
            }
        }
        .font(.lkBody)
        .truncationMode(.tail)
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private var usingText: String {
        if direct { return Words.ui("home.usingDirect") }
        guard let place else { return Words.ui("home.usingUnknown") }
        let name = isAuto ? Words.ui("home.autoPlace", ["place": place.place]) : place.place
        return Words.ui("home.using", ["place": name])
    }

    /// "↑ 1.2 MB/s" in mono 17 semibold.
    private func speed(_ icon: String, _ label: String, _ bps: Int64?) -> some View {
        let value = model.running && bps != nil ? formatSpeed(bps ?? 0) : "—"
        return HStack(alignment: .firstTextBaseline, spacing: 4) {
            Image(systemName: icon)
                .font(.caption.weight(.semibold))
                .foregroundStyle(Palette.muted)
            Text(value)
                .font(.lkNumber(.body, weight: .semibold))
                .foregroundStyle(Palette.fg)
                .lineLimit(1)
                .minimumScaleFactor(0.75)
                .contentTransition(.numericText())
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Text(label))
        .accessibilityValue(Text(verbatim: value))
    }

    // MARK: Line

    /// "Line · Change ›"; the flag, the place (or Automatic) and the line's
    /// name; signal bars and latency carry the quality. Opens Lines.
    private var lineCard: some View {
        Button {
            // No lines yet: Settings adds some. Lines that only look gone
            // (the main group was made automatic): Lines brings them back.
            model.tab = group == nil && !model.lostMainGroup ? .settings : .lines
        } label: {
            VStack(alignment: .leading, spacing: Space.s) {
                CardHeader(title: Words.ui("home.location"), action: Words.ui("home.change"))
                HStack(spacing: Space.m) {
                    FlagView(code: direct || group == nil ? nil : place?.code, size: .system(size: 28))
                    VStack(alignment: .leading, spacing: 1) {
                        Text(lineTitle)
                            .font(.lkHeadline)
                            .foregroundStyle(Palette.fg)
                            .lineLimit(1)
                        // Two lines keep the card compact; a longer name loses
                        // its middle, not the end that tells similar lines apart.
                        Text(lineSubtitle)
                            .font(.lkCaption)
                            .foregroundStyle(Palette.muted)
                            .lineLimit(2)
                            .truncationMode(.middle)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    Spacer(minLength: Space.s)
                    if let node, !direct {
                        LatencyView(delay: model.delays[node], bars: true)
                    }
                }
            }
            .card(padding: Space.m + 2)
        }
        .buttonStyle(PressableStyle())
        .accessibilityElement(children: .combine)
        .accessibilityHint(Words.ui("home.change"))
    }

    private var lineTitle: String {
        if group == nil, model.lostMainGroup { return Words.ui("loc.lostTitle") }
        guard group != nil else { return Words.ui("home.noLine") }
        if direct { return Words.ui("home.noLine") }
        if isAuto { return Words.ui("home.auto") }
        return place?.place ?? node ?? "—"
    }

    private var lineSubtitle: String {
        if group == nil, model.lostMainGroup { return Words.ui("loc.lostAction") }
        guard group != nil else { return Words.ui("phone.addLinesHint") }
        if direct { return Words.ui("home.noLineHint") }
        guard let node else { return "" }
        return model.status?.nicknames?[node] ?? place?.label ?? node
    }

    // MARK: Mode

    private var modeCard: some View {
        let mode = pendingMode ?? model.status?.mode ?? "rule"
        let options = [
            SegmentOption(value: "rule", label: Words.ui("home.mode.smart")),
            SegmentOption(value: "global", label: Words.ui("home.mode.allShort")),
            SegmentOption(value: "direct", label: Words.ui("home.mode.pause")),
        ]
        let explain = ["rule": "home.mode.smartBody", "global": "home.mode.allBody", "direct": "home.mode.pauseBody"][mode] ?? "home.mode.smartBody"
        return VStack(alignment: .leading, spacing: Space.s) {
            CardHeader(title: Words.ui("home.how"))
            LinkerSegmented(options: options, selection: mode) { m in
                pendingMode = m
                model.setMode(m)
            }
            Text(Words.ui(explain))
                .font(.lkCaption)
                .foregroundStyle(Palette.muted)
                .lineLimit(2)
                .fixedSize(horizontal: false, vertical: true)
        }
        .card(padding: Space.m + 2)
        .disabled(model.status == nil)
    }

    // MARK: Lower card

    private static let rowHeight: CGFloat = 40
    /// The card's padding and header.
    private static let cardChrome: CGFloat = 14 * 2 + 20 + Space.xs

    /// The height left below the line and mode cards: the lower card takes
    /// all of it, so Home has no empty half and does not scroll.
    private var freeHeight: CGFloat {
        guard pageHeight > 0, topHeight > 0 else { return 0 }
        return pageHeight - Space.s - topHeight - Space.m - Space.l
    }

    private func rowsFit(reserve: CGFloat = 0) -> Int {
        guard freeHeight > 0 else { return 3 }
        return max(1, Int((freeHeight - Self.cardChrome - reserve) / Self.rowHeight))
    }

    /// Never empty: the fastest tested lines; before any test, the sites in
    /// use while Linker is on, or the lines when it is off.
    @ViewBuilder
    private var lowerCard: some View {
        let tested = testedLines
        Group {
            if !tested.isEmpty {
                fastestCard(Array(tested.prefix(rowsFit())))
            } else if model.running, !model.requests.isEmpty {
                sitesOnlineCard
            } else {
                linesCard
            }
        }
    }

    /// The main group's lines (not groups, not DIRECT or REJECT).
    private var mainLines: [String] {
        let groups = Set((model.status?.groups ?? []).map(\.name))
        return (group?.members ?? []).filter { !groups.contains($0) && $0 != "DIRECT" && $0 != "REJECT" }
    }

    private var testedLines: [String] {
        mainLines
            .filter { model.delays[$0]?.ms != nil && (model.delays[$0]?.error ?? "").isEmpty }
            .sorted { (model.delays[$0]?.ms ?? 0) < (model.delays[$1]?.ms ?? 0) }
    }

    /// A card that fills the lower half, opening Lines (or the given page).
    private func lowerCardShell<Rows: View>(title: String, @ViewBuilder rows: () -> Rows) -> some View {
        VStack(alignment: .leading, spacing: Space.xs) {
            CardHeader(title: title, action: Words.ui("home.all"))
            rows()
        }
        // Down to the bottom of the screen (inside the card's padding).
        .frame(minHeight: max(0, freeHeight - 2 * (Space.m + 2)), alignment: .top)
        .card(padding: Space.m + 2)
    }

    /// The quickest tested lines, the current one on a soft tint. Display
    /// only, as on the desktop: the card opens Lines.
    private func fastestCard(_ lines: [String]) -> some View {
        Button {
            model.tab = .lines
        } label: {
            lowerCardShell(title: Words.ui("home.fastest")) {
                VStack(spacing: 0) {
                    ForEach(lines, id: \.self) { m in fastestRow(m) }
                }
            }
        }
        .buttonStyle(PressableStyle())
    }

    /// Before any speed test, while Linker is on: the sites in use now and
    /// the line each goes through (the phone's "Apps online": iOS does not
    /// say which app). Opens Requests.
    private var sitesOnlineCard: some View {
        var seen = Set<String>()
        let recent = model.requests
            .sorted { ($0.active == true ? 0 : 1) < ($1.active == true ? 0 : 1) }
            .filter { r in
                let host = r.host.isEmpty ? (r.destIp ?? "") : r.host
                return !host.isEmpty && seen.insert(host).inserted
            }
            .prefix(rowsFit())
        return NavigationLink {
            RequestsView()
        } label: {
            lowerCardShell(title: Words.ui("phone.sitesOnline")) {
                if recent.isEmpty {
                    Text(Words.ui("req.emptyOn"))
                        .font(.lkBody)
                        .foregroundStyle(Palette.muted)
                        .padding(.top, Space.xs)
                } else {
                    VStack(spacing: 0) {
                        ForEach(Array(recent)) { r in siteRow(r) }
                    }
                }
            }
        }
        .buttonStyle(PressableStyle())
    }

    private func siteRow(_ r: RequestEntry) -> some View {
        let host = r.host.isEmpty ? (r.destIp ?? "—") : r.host
        let via = r.line
        let line: String = via == "DIRECT" ? Words.ui("req.viaDirect") : via == "REJECT" ? Words.ui("sites.r.reject") : (model.status?.nicknames?[via] ?? placeOf(via, country: model.regions[via]?.country, city: model.regions[via]?.city).label)
        return HStack(spacing: Space.m) {
            Text(host.prefix(1).uppercased())
                .font(.footnote.weight(.semibold))
                .foregroundStyle(Palette.fg.opacity(0.7))
                .frame(width: 26, height: 26)
                .background(Palette.fg.opacity(0.06), in: RoundedRectangle(cornerRadius: 7, style: .continuous))
            VStack(alignment: .leading, spacing: 0) {
                Text(host)
                    .font(.lkBody)
                    .foregroundStyle(Palette.fg)
                    .lineLimit(1)
                Text(line)
                    .font(.lkCaption)
                    .foregroundStyle(Palette.muted)
                    .lineLimit(1)
            }
            Spacer(minLength: Space.s)
            Text(formatBytes(r.download))
                .font(.lkNumber(.caption))
                .foregroundStyle(Palette.muted)
        }
        .frame(height: Self.rowHeight)
        .accessibilityElement(children: .combine)
    }

    /// Off and not tested yet: the lines, with where each leaves from, and
    /// that speeds are tested once Linker is on.
    private var linesCard: some View {
        Button {
            model.tab = .lines
        } label: {
            lowerCardShell(title: Words.ui("loc.title")) {
                VStack(spacing: 0) {
                    ForEach(Array(mainLines.prefix(rowsFit(reserve: 36))), id: \.self) { m in fastestRow(m) }
                }
                if !mainLines.isEmpty {
                    Text(Words.ui(model.running ? "home.fastestEmpty" : "phone.testWhenOn"))
                        .font(.lkCaption)
                        .foregroundStyle(Palette.muted)
                        .padding(.top, Space.s)
                }
            }
        }
        .buttonStyle(PressableStyle())
    }

    private func fastestRow(_ m: String) -> some View {
        let r = model.regions[m]
        let p = placeOf(m, country: r?.country, city: r?.city)
        let current = node == m
        return HStack(spacing: Space.m) {
            FlagView(code: p.code, size: .body)
            Text(model.status?.nicknames?[m] ?? p.label)
                .font(.lkBody)
                .foregroundStyle(Palette.fg)
                .lineLimit(1)
                .truncationMode(.middle)
            Spacer(minLength: Space.s)
            Text(p.place)
                .font(.lkCaption)
                .foregroundStyle(Palette.muted)
                .lineLimit(1)
            // Neutral: Fastest has no bars, so the number is not coloured.
            Text(model.delays[m]?.ms.map { "\($0) ms" } ?? "—")
                .font(.lkNumber(.caption))
                .foregroundStyle(model.delays[m]?.ms == nil ? Palette.muted : Palette.fg)
                .frame(minWidth: 52, alignment: .trailing)
        }
        .padding(.horizontal, Space.s)
        .frame(height: Self.rowHeight)
        .background {
            if current {
                RoundedRectangle(cornerRadius: Radius.control - 2, style: .continuous)
                    .fill(Palette.soft.opacity(0.2))
            }
        }
        .padding(.horizontal, -Space.s)
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(current ? .isSelected : [])
    }
}
