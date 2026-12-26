import SwiftUI

/// Sites & services: where kinds of sites (AI tools, streaming, ...), the
/// person's own sites, subscribed rule lists and everything else go, as the
/// desktop's Sites page (web/src/pages/Sites.tsx) with the same API. A
/// Packet Tunnel is not told which app made a connection, so on iPhone this
/// page takes the place of the desktop's per-app choices.
struct SitesView: View {
    @EnvironmentObject private var model: AppModel
    @Environment(\.linkerAccent) private var accent
    @State private var domain = ""
    @State private var listURL = ""
    /// "Where does it go?": the site typed and what the rules say.
    @State private var whereHost = ""
    @State private var explanation: Explanation?

    /// Rules decide only in Rule mode: Global and Direct set them aside.
    private var setAside: Bool {
        model.running && (model.status?.mode ?? "rule") != "rule"
    }

    var body: some View {
        List {
            // Only when Global or Direct mode sets the routes aside.
            if setAside, let mode = model.status?.mode {
                Section {
                    VStack(alignment: .leading, spacing: Space.s) {
                        Text(Words.ui("sites.modeNotice.\(mode == "direct" ? "direct" : "global")"))
                            .font(.lkBody)
                            .foregroundStyle(Palette.fg)
                        Button(Words.ui("apps.backToRule")) { model.setMode("rule") }
                            .font(.lkBodyEmphasis)
                            .buttonStyle(.borderless)
                    }
                    .padding(.vertical, Space.xs)
                }
                .listRowBackground(Palette.warn.opacity(0.12))
            }

            whereSection

            if let s = model.sites {
                Group {
                    categories(s)
                    mine(s)
                    lists(s)
                }
                .opacity(setAside ? 0.55 : 1)
            } else {
                PageLoad(error: model.loadErrors["sites"]) { model.loadSites() }
            }
        }
        .linkerList()
        .contentMargins(.bottom, tabBarClearance, for: .scrollContent)
        .navigationTitle(Words.ui("sites.title"))
        .navigationBarTitleDisplayMode(.inline)
        .refreshable { model.loadSites() }
        .onAppear {
            model.loadSites()
            model.loadRegions()
        }
    }

    // MARK: Kinds of sites and everything else

    private func categories(_ s: SitesInfo) -> some View {
        Section {
            ForEach(s.categories) { c in
                let name = Words.ui("sites.cat.\(c.id)")
                SiteRow(tile: .symbol(Self.icon(c.id)), title: name, detail: Words.ui("sites.catEx.\(c.id)"),
                        route: c.route, overriddenBy: c.overriddenBy) {
                    RouteMenu(route: c.route, kind: c.id == "ads" ? .ads : .category, what: name) { via in
                        model.routeSite(SiteRouteRequest(category: c.id, via: via), notice: notice(name, via))
                    }
                }
            }
            let finalName = Words.ui("sites.final")
            SiteRow(tile: .symbol("globe"), title: finalName, detail: Words.ui("sites.finalHint"),
                    route: s.final.route, overriddenBy: s.final.overriddenBy) {
                RouteMenu(route: s.final.route, kind: .final, what: finalName) { via in
                    model.routeSite(SiteRouteRequest(final: true, via: via), notice: notice(finalName, via))
                }
            }
        } header: {
            Text(Words.ui("sites.categories"))
        } footer: {
            Text(Words.ui("sites.categoriesHint"))
        }
        .panelRows()
    }

    // MARK: Where does it go?

    /// A site in, the rule and line it would use out: the desktop's route
    /// tester (Overview), by the rules alone, so it works with Linker off.
    private var whereSection: some View {
        Section {
            HStack(spacing: Space.s) {
                TextField("api.openai.com", text: $whereHost)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .keyboardType(.URL)
                    .submitLabel(.search)
                    .onSubmit(explain)
                Button(Words.ui("ov.check"), action: explain)
                    .font(.lkBodyEmphasis)
                    .buttonStyle(.borderless)
                    .disabled(whereHost.trimmingCharacters(in: .whitespaces).isEmpty || model.busy)
            }
            if let explanation {
                ExplainResult(ex: explanation, modeName: modeName(explanation.mode))
            }
        } header: {
            Text(Words.ui("ov.where"))
        } footer: {
            Text(Words.ui("phone.whereHint"))
        }
        .panelRows()
        .onChange(of: whereHost) { _, _ in explanation = nil }
    }

    private func explain() {
        let host = Self.hostOnly(whereHost)
        guard !host.isEmpty, !model.busy else { return }
        model.explain(host) { ex in explanation = ex }
    }

    /// "https://chat.openai.com/c/1" → "chat.openai.com": people paste
    /// addresses, the rules match hosts.
    static func hostOnly(_ text: String) -> String {
        let t = text.trimmingCharacters(in: .whitespacesAndNewlines)
        if t.contains("://"), let host = URL(string: t)?.host() { return host }
        let cut = t.split(separator: "/", maxSplits: 1).first.map(String.init) ?? t
        return cut
    }

    private func modeName(_ mode: String) -> String {
        switch mode {
        case "global": return Words.ui("home.mode.allShort")
        case "direct": return Words.ui("home.mode.pause")
        default: return Words.ui("home.mode.smart")
        }
    }

    // MARK: My sites

    private func mine(_ s: SitesInfo) -> some View {
        Section {
            HStack(spacing: Space.s) {
                TextField(Words.ui("sites.sitePlaceholder"), text: $domain)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .keyboardType(.URL)
                    .submitLabel(.done)
                    .onSubmit(addSite)
                Button(Words.ui("sites.addSite"), action: addSite)
                    .font(.lkBodyEmphasis)
                    .buttonStyle(.borderless)
                    .disabled(domain.trimmingCharacters(in: .whitespaces).isEmpty || model.busy)
            }
            ForEach(s.sites) { site in
                SiteRow(tile: .letter(site.domain), title: site.domain,
                        detail: Words.ui(site.exact == true ? "sites.exact" : "sites.withSub"),
                        route: site.route, overriddenBy: site.overriddenBy) {
                    RouteMenu(route: site.route, kind: .site, what: site.domain) { via in
                        model.routeSite(SiteRouteRequest(domain: site.domain, exact: site.exact, via: via), notice: notice(site.domain, via))
                    }
                }
                .swipeActions(edge: .trailing) {
                    Button(role: .destructive) {
                        model.routeSite(SiteRouteRequest(domain: site.domain, exact: site.exact, via: "off"),
                                        notice: Words.ui("sites.removed", ["what": site.domain]))
                    } label: {
                        Label(Words.ui("sites.remove", ["what": site.domain]), systemImage: "trash")
                    }
                }
            }
        } header: {
            Text(Words.ui("sites.mine"))
        } footer: {
            Text(Words.ui("sites.mineHint"))
        }
        .panelRows()
    }

    private func addSite() {
        let d = domain.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !d.isEmpty, !model.busy else { return }
        model.routeSite(SiteRouteRequest(domain: d, via: "proxy"), notice: Words.ui("sites.siteAdded", ["site": d]))
        domain = ""
    }

    // MARK: Rule lists

    private func lists(_ s: SitesInfo) -> some View {
        Section {
            HStack(spacing: Space.s) {
                TextField(Words.ui("sites.listPlaceholder"), text: $listURL)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
                    .keyboardType(.URL)
                    .submitLabel(.done)
                    .onSubmit(addList)
                Button(Words.ui("sites.addList"), action: addList)
                    .font(.lkBodyEmphasis)
                    .buttonStyle(.borderless)
                    .disabled(listURL.trimmingCharacters(in: .whitespaces).isEmpty || model.busy)
            }
            ForEach(s.lists) { l in
                SiteRow(tile: .symbol("list.bullet.rectangle"), title: l.name, detail: listDetail(l), bad: !(l.error ?? "").isEmpty,
                        route: l.route, overriddenBy: l.overriddenBy) {
                    RouteMenu(route: l.route, kind: .list, what: l.name) { via in
                        model.routeSite(SiteRouteRequest(list: l.name, via: via), notice: notice(l.name, via))
                    }
                }
                .swipeActions(edge: .trailing) {
                    Button(role: .destructive) {
                        model.removeRuleList(l.name)
                    } label: {
                        Label(Words.ui("sites.remove", ["what": l.name]), systemImage: "trash")
                    }
                    Button {
                        model.updateRuleList(l.name)
                    } label: {
                        Label(Words.ui("sites.updateList", ["what": l.name]), systemImage: "arrow.clockwise")
                    }
                    .tint(accent.solid)
                }
            }
        } header: {
            Text(Words.ui("sites.lists"))
        } footer: {
            Text(Words.ui("sites.listsHint"))
        }
        .panelRows()
    }

    private func addList() {
        let u = listURL.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !u.isEmpty, !model.busy else { return }
        model.addRuleList(u) { listURL = "" }
    }

    /// "1,234 rules · updated 3 hours ago", the error, or "waiting for the
    /// first download".
    private func listDetail(_ l: RuleListInfo) -> String {
        if let e = l.error, !e.isEmpty { return Words.ui("sites.listError", ["error": e]) }
        guard let at = l.updatedAt, !at.hasPrefix("0001") else { return Words.ui("sites.listPending") }
        let n = (l.rules ?? 0) > 0 ? String(l.rules ?? 0) : "—"
        return Words.ui("sites.listInfo", ["n": n, "when": ago(at)])
    }

    // MARK: Words

    private func notice(_ what: String, _ via: String) -> String {
        Words.ui("sites.set", ["what": what, "how": model.routeLabel(via)])
    }

    static func icon(_ id: String) -> String {
        switch id {
        case "ai": return "sparkles"
        case "google": return "magnifyingglass"
        case "streaming": return "film"
        case "social": return "bubble.left.and.bubble.right"
        case "telegram": return "paperplane"
        case "github": return "chevron.left.forwardslash.chevron.right"
        case "microsoft": return "square.grid.2x2"
        case "apple": return "applelogo"
        case "games": return "gamecontroller"
        case "ads": return "nosign"
        case "cn", "ru", "ir": return "building.columns"
        default: return "globe"
        }
    }
}

extension AppModel {
    /// A route in words: "Default", "Home choice", "Fastest", "Japan", a
    /// line, "Direct", "Block", "custom".
    func routeLabel(_ via: String) -> String {
        switch via {
        case "off": return Words.ui("sites.r.off")
        case "proxy", "follow": return Words.ui("apps.follow")
        case "auto": return Words.ui("apps.fastest")
        case "direct": return Words.ui("apps.direct")
        case "reject": return Words.ui("sites.r.reject")
        case "custom": return Words.ui("sites.custom")
        default:
            if via.hasPrefix("node:") {
                let name = String(via.dropFirst(5))
                return status?.nicknames?[name] ?? placeOf(name).label
            }
            return via.count == 2 ? countryName(via) : via
        }
    }
}

// MARK: Row

private enum SiteTile {
    case symbol(String)
    case letter(String)
}

/// A tile, the name, a line under it (with "decided by module" or
/// "custom"), and the route menu on the right.
private struct SiteRow<Trailing: View>: View {
    let tile: SiteTile
    let title: String
    let detail: String
    var bad = false
    let route: String
    let overriddenBy: String?
    let menu: Trailing

    init(tile: SiteTile, title: String, detail: String, bad: Bool = false, route: String, overriddenBy: String?, @ViewBuilder menu: () -> Trailing) {
        self.tile = tile
        self.title = title
        self.detail = detail
        self.bad = bad
        self.route = route
        self.overriddenBy = overriddenBy
        self.menu = menu()
    }

    var body: some View {
        HStack(spacing: Space.m) {
            Group {
                switch tile {
                case let .symbol(name):
                    Image(systemName: name).font(.body)
                case let .letter(domain):
                    Text(domain.prefix(1).uppercased()).font(.body.weight(.semibold))
                }
            }
            .foregroundStyle(Palette.fg.opacity(0.7))
            .frame(width: 36, height: 36)
            .background(Palette.fg.opacity(0.06), in: RoundedRectangle(cornerRadius: Radius.control, style: .continuous))
            .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 3) {
                Text(title)
                    .font(.lkBodyEmphasis)
                    .foregroundStyle(Palette.fg)
                    .lineLimit(1)
                if let by = overriddenBy, !by.isEmpty {
                    Badge(text: Words.ui("sites.byModule", ["name": by]), tone: .accent)
                } else if route == "custom" {
                    Badge(text: Words.ui("sites.custom"), tone: .warn)
                }
                Text(detail)
                    .font(.lkCaption)
                    .foregroundStyle(bad ? Palette.bad : Palette.muted)
                    .lineLimit(2)
            }
            Spacer(minLength: Space.xs)
            menu
        }
        .padding(.vertical, 2)
    }
}

// MARK: Route menu

/// Where a site goes, picked from a menu: the desktop's route control
/// (web/src/pages/Apps.tsx RouteControl) as a native iOS menu. Default and
/// Block only where the desktop offers them; ads is Allow or Block.
struct RouteMenu: View {
    enum Kind { case category, site, list, final, ads }

    @EnvironmentObject private var model: AppModel
    @Environment(\.linkerAccent) private var accent
    let route: String
    let kind: Kind
    /// What is routed, for VoiceOver.
    let what: String
    let onChange: (String) -> Void

    /// Countries the main group's lines leave from, most lines first.
    private var countries: [(code: String, lines: Int)] {
        var n: [String: Int] = [:]
        for m in model.mainGroup?.members ?? [] {
            if let c = model.regions[m]?.country?.uppercased(), c.count == 2 { n[c, default: 0] += 1 }
        }
        return n.sorted { $0.value != $1.value ? $0.value > $1.value : $0.key < $1.key }.map { (code: $0.key, lines: $0.value) }
    }

    /// The main group's lines (not groups, not DIRECT or REJECT).
    private var lines: [String] {
        let groups = Set((model.status?.groups ?? []).map(\.name))
        return (model.mainGroup?.members ?? []).filter { $0 != "DIRECT" && $0 != "REJECT" && !groups.contains($0) }
    }

    var body: some View {
        Menu {
            if kind == .ads {
                choice("off", Words.ui("sites.r.allow"), icon: "checkmark.shield")
                choice("reject", Words.ui("sites.r.reject"), icon: "nosign")
            } else {
                Section {
                    if kind == .category || kind == .list {
                        choice("off", Words.ui("sites.r.off"), icon: "circle.dashed")
                    }
                    choice("proxy", Words.ui("apps.follow"), icon: "house")
                    if !countries.isEmpty {
                        choice("auto", Words.ui("apps.fastest"), icon: "bolt")
                    }
                    choice("direct", Words.ui("apps.direct"), icon: "arrow.right")
                }
                if !countries.isEmpty {
                    Menu {
                        ForEach(countries, id: \.code) { c in
                            choice(c.code, "\(flagEmoji(c.code)) \(countryName(c.code)) · \(Words.ui("apps.nodes", ["n": String(c.lines)]))")
                        }
                    } label: {
                        Label(Words.ui("apps.pickCountry"), systemImage: "flag")
                    }
                }
                if !lines.isEmpty {
                    Menu {
                        ForEach(lines, id: \.self) { m in
                            let p = placeOf(m, country: model.regions[m]?.country, city: model.regions[m]?.city)
                            choice("node:\(m)", "\(p.flag) \(model.status?.nicknames?[m] ?? p.label)")
                        }
                    } label: {
                        Label(Words.ui("apps.pickLine"), systemImage: "point.topleft.down.to.point.bottomright.curvepath")
                    }
                }
                if kind != .final {
                    Section {
                        choice("reject", Words.ui("sites.r.rejectLong"), icon: "nosign", destructive: true)
                    }
                }
            }
        } label: {
            label
        }
        .disabled(model.busy)
        .accessibilityLabel(Text(what))
        .accessibilityValue(Text(model.routeLabel(route)))
    }

    private var label: some View {
        let set = route != "off" && route != "custom"
        let blocked = route == "reject"
        let tone: Color = blocked ? Palette.bad : set ? accent.ink : Palette.muted
        // One width for every row, so the menus line up in a column.
        return HStack(spacing: 4) {
            Text(model.routeLabel(route))
                .lineLimit(1)
                .truncationMode(.tail)
                .frame(maxWidth: .infinity, alignment: .leading)
            Image(systemName: "chevron.up.chevron.down")
                .font(.caption2.weight(.semibold))
        }
        .font(.footnote.weight(.medium))
        .foregroundStyle(tone)
        .padding(.horizontal, 10)
        .frame(width: 134, height: 30)
        .background((blocked ? Palette.bad : set ? accent.color : Palette.fg).opacity(set ? 0.12 : 0.06), in: Capsule())
        .contentShape(Capsule())
    }

    /// A choice with a check when it is the route now.
    @ViewBuilder
    private func choice(_ via: String, _ title: String, icon: String? = nil, destructive: Bool = false) -> some View {
        Button(role: destructive ? .destructive : nil) {
            if via != route { onChange(via) }
        } label: {
            if via == route {
                Label(title, systemImage: "checkmark")
            } else if let icon {
                Label(title, systemImage: icon)
            } else {
                Text(title)
            }
        }
    }
}

/// The way a site would go: "Proxy → Auto → 🇯🇵 Tokyo 01", the rule that
/// matched (or the mode), and how many earlier rules only decide live.
private struct ExplainResult: View {
    let ex: Explanation
    let modeName: String

    private var path: String {
        let steps = ex.chain ?? [ex.policy]
        return steps.joined(separator: " → ")
    }

    private var ruleText: String {
        if let rule = ex.rule, !rule.isEmpty { return Words.ui("ov.matched", ["rule": rule]) }
        return Words.ui("ov.modeOnly", ["mode": modeName])
    }

    private var unsure: Int { ex.uncertain?.count ?? 0 }

    var body: some View {
        VStack(alignment: .leading, spacing: Space.xs) {
            Text(path)
                .font(.lkBodyEmphasis)
                .foregroundStyle(Palette.fg)
            Text(ruleText)
                .font(.lkCaption)
                .monospaced()
                .foregroundStyle(Palette.muted)
            if unsure > 0 {
                Text(Words.ui("ov.uncertain", ["n": String(unsure)]))
                    .font(.lkCaption)
                    .foregroundStyle(Palette.warn)
            }
        }
        .padding(.vertical, Space.xs)
        .accessibilityElement(children: .combine)
    }
}
