import SwiftUI

/// A group in the list: its name, kind and current member.
struct GroupSummaryRow: View {
    let group: GroupState

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            HStack(spacing: 6) {
                Text(group.name).font(.lkBodyEmphasis).foregroundStyle(Palette.fg)
                Badge(text: groupKind(group))
            }
            if let current = currentText(group) {
                Text(current).font(.lkCaption).foregroundStyle(Palette.muted)
            }
        }
    }
}

/// Settings > Advanced > Policy groups: every group, each opening its page
/// (the desktop's Policy groups page).
struct PolicyGroupsView: View {
    @EnvironmentObject private var model: AppModel

    var body: some View {
        List {
            let groups = model.status?.groups ?? []
            if groups.isEmpty {
                Text(Words.ui("pol.empty")).font(.lkBody).foregroundStyle(Palette.muted)
                    .panelRows()
            } else {
                Section {
                    ForEach(groups) { g in
                        NavigationLink {
                            GroupView(name: g.name)
                        } label: {
                            GroupSummaryRow(group: g)
                        }
                    }
                }
                .panelRows()
            }
        }
        .linkerList()
        .contentMargins(.bottom, tabBarClearance, for: .scrollContent)
        .navigationTitle(Words.ui("nav.policies"))
        .navigationBarTitleDisplayMode(.inline)
    }
}

/// One policy group, as a card on the desktop's Policies page: kind,
/// members, the current member and the exit it leads to, why a fallback
/// group is on a backup, a smart group's last switch and member scores.
struct GroupView: View {
    @EnvironmentObject private var model: AppModel
    let name: String
    @State private var query = ""
    /// "default" or "speed", as the Lines page's sort.
    @State private var sort = "default"

    private var group: GroupState? { model.status?.groups?.first { $0.name == name } }

    var body: some View {
        List {
            if let g = group {
                Section {
                    LabeledContent(Words.ui("pol.members", ["n": String(g.members.count)]), value: groupKind(g))
                    if let current = currentText(g) {
                        LabeledContent(Words.ui("loc.current"), value: current)
                    }
                    if g.type == "fallback", !g.members.isEmpty, g.selected != g.members[0] {
                        VStack(alignment: .leading, spacing: 4) {
                            Badge(text: Words.ui("pol.onBackup"), tone: .warn)
                            Text(fallbackWhy(g)).font(.lkCaption).foregroundStyle(Palette.muted)
                        }
                    }
                    if let sw = g.lastSwitch {
                        // The move, then why on its own line: in one run the
                        // names wrap in the middle.
                        Text(Words.ui(sw.from.isEmpty ? "pol.firstPick" : "pol.lastSwitch", ["time": shortTime(sw.at), "from": sw.from, "to": sw.to]) + "\n" + switchWhy(sw))
                            .font(.lkCaption)
                            .foregroundStyle(Palette.muted)
                    }
                }
                .panelRows()
                GroupMembers(group: g, query: query, byLatency: sort == "speed")
                    .panelRows()
            } else {
                Text(Words.ui("pol.empty")).foregroundStyle(Palette.muted)
                    .panelRows()
            }
        }
        .linkerList()
        .sensoryFeedback(.selection, trigger: group?.selected)
        .quietSearch(text: $query, prompt: Words.ui("pol.searchGroup", ["group": name]))
        .contentMargins(.bottom, tabBarClearance, for: .scrollContent)
        .navigationTitle(name)
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            ToolbarItemGroup(placement: .topBarTrailing) {
                Menu {
                    Picker(Words.ui("loc.sort"), selection: $sort) {
                        Text(Words.ui("loc.sortDefault")).tag("default")
                        Text(Words.ui("loc.sortSpeed")).tag("speed")
                    }
                    .pickerStyle(.inline)
                } label: {
                    Label(Words.ui("loc.sort"), systemImage: "arrow.up.arrow.down")
                }
                Button(Words.ui("pol.test")) { model.test(group: name) }
                    .disabled(model.busy)
            }
        }
        .onAppear { model.loadNodes() }
    }

    /// Why a fallback group is not on its first member.
    private func fallbackWhy(_ g: GroupState) -> String {
        let ahead = g.members.prefix(while: { $0 != g.selected })
        var lines = [Words.ui("pol.backupUsing", ["name": g.selected])]
        for m in ahead {
            lines.append(Words.ui("pol.backupWhy", ["name": m, "reason": downReason(g.unhealthy?[m])]))
        }
        return lines.joined(separator: "\n")
    }

    /// The core's reason, worded again from its parts (it is English).
    private func downReason(_ r: String?) -> String {
        guard let r, !r.isEmpty else { return Words.ui("pol.backupUnknown") }
        if let m = matches(#"^health check failed: (.*)$"#, r) {
            return Words.ui("pol.downCheck", ["err": m[0]])
        }
        if let m = matches(#"^(\d+) connection failures in a row: (.*)$"#, r) {
            return Words.ui("pol.downFailures", ["n": m[0], "err": m[1]])
        }
        return r
    }

    /// Why a smart group last moved, or made its first choice (from is empty).
    private func switchWhy(_ sw: GroupSwitch) -> String {
        if sw.reason.contains(" was fastest in a speed test") { return Words.ui("pol.switchSpeedTest", ["to": sw.to]) }
        if sw.from.isEmpty { return Words.ui(sw.reason.contains("first to connect") ? "pol.firstConnect" : "pol.firstHealth") }
        if sw.reason.contains("is not tested yet") { return Words.ui("pol.switchTested", ["from": sw.from, "to": sw.to]) }
        guard sw.failover == true else { return Words.ui("pol.switchBetter", ["from": sw.from, "to": sw.to]) }
        if let m = matches(#"is down \((\d+) connection failures in a row\)"#, sw.reason) {
            return Words.ui("pol.switchDownFailures", ["from": sw.from, "n": m[0]])
        }
        if sw.reason.contains("is down (health check failed)") {
            return Words.ui("pol.switchDownCheck", ["from": sw.from])
        }
        return Words.ui("pol.switchDown", ["from": sw.from])
    }
}

/// A group's members: current marker, smart score, kind, latency; a tap
/// picks the member in a select group.
private struct GroupMembers: View {
    @EnvironmentObject private var model: AppModel
    let group: GroupState
    let query: String
    let byLatency: Bool

    private var members: [String] {
        let needle = query.trimmingCharacters(in: .whitespaces).lowercased()
        var ms = needle.isEmpty ? group.members : group.members.filter { $0.lowercased().contains(needle) }
        if byLatency {
            func rank(_ m: String) -> Int {
                guard let d = model.delays[m] else { return 1_000_000_000 }
                if let e = d.error, !e.isEmpty { return 10_000_000_000 }
                return d.ms ?? 1_000_000_000
            }
            ms.sort { rank($0) < rank($1) }
        }
        return ms
    }

    var body: some View {
        // A load balancer has no one choice: each connection picks.
        let current = group.type == "load-balance" ? nil : group.selected
        Section {
            ForEach(members, id: \.self) { m in
                // Only a select group is picked by hand. Other groups'
                // rows are plain (not disabled, which would grey them out).
                if group.type == "select" {
                    Button {
                        if m != group.selected {
                            model.select(group: group.name, member: m)
                        }
                    } label: {
                        MemberRow(group: group, member: m, current: m == current)
                    }
                    .buttonStyle(.plain)
                } else {
                    MemberRow(group: group, member: m, current: m == current)
                }
            }
        } header: {
            Text(group.name)
        } footer: {
            if !query.isEmpty, members.count != group.members.count {
                Text(Words.ui("pol.shown", ["n": String(members.count), "total": String(group.members.count)]))
            }
        }
    }
}

private struct MemberRow: View {
    @EnvironmentObject private var model: AppModel
    let group: GroupState
    let member: String
    let current: Bool

    var body: some View {
        HStack(spacing: 8) {
            VStack(alignment: .leading, spacing: 2) {
                // The badges go under a name that leaves them no room, rather
                // than squeeze it into a narrow column.
                ViewThatFits(in: .horizontal) {
                    HStack(spacing: 6) { name; badges }
                    VStack(alignment: .leading, spacing: 4) {
                        name
                        HStack(spacing: 6) { badges }
                    }
                }
                Text(subtitle).font(.caption2).foregroundStyle(Palette.muted).lineLimit(1)
                if let scores = group.scores, let line = scoreLine(scores[member]) {
                    Text(line).font(.lkNumber(.caption2)).foregroundStyle(Palette.muted).lineLimit(1)
                }
            }
            Spacer()
            LatencyView(delay: model.delays[member])
        }
        .contentShape(Rectangle())
        .accessibilityElement(children: .combine)
        .accessibilityHint(group.scores.map { scoreDetail($0[member]) } ?? "")
    }

    private var name: some View {
        Text(member)
            .font(current ? .lkBody.weight(.semibold) : .lkBody)
            .foregroundStyle(Palette.fg)
            .fixedSize(horizontal: false, vertical: true)
    }

    @ViewBuilder
    private var badges: some View {
        if current {
            Badge(text: Words.ui("loc.current"), tone: .accent, filled: true)
        }
        if let scores = group.scores {
            ScoreBadge(score: scores[member])
        }
    }

    /// "vless · grpc · reality", "built-in" or "group".
    private var subtitle: String {
        if let n = model.nodes[member] { return n.summary }
        if member == "DIRECT" || member == "REJECT" { return Words.ui("pol.builtin") }
        return Words.ui("pol.group")
    }

    /// A smart member's state in one line, by the desktop's rules: why it
    /// is down, "just started" when there are too few results for a rate,
    /// else the success rate; then the average time when something worked.
    /// The badge shows the score.
    private func scoreLine(_ sc: MemberScore?) -> String? {
        guard let sc, sc.samples > 0 else { return nil }
        var parts: [String] = []
        if sc.down == true, sc.downReason == "failures" {
            parts.append(Words.ui("pol.scoreDownFailures", ["n": String(sc.failures ?? 0)]))
        } else if sc.down == true, sc.downReason == "check" {
            parts.append(Words.ui("pol.scoreDownCheck"))
        } else if sc.down == true {
            parts.append(Words.ui("pol.scoreDown"))
        } else if sc.few == true {
            parts.append(Words.ui("pol.scoreFew"))
        } else {
            parts.append("\(Int((sc.successRate * 100).rounded()))%")
        }
        if let ms = sc.latencyMs, ms > 0 { parts.append("\(ms) ms") }
        return parts.joined(separator: " · ")
    }

    /// The desktop's full sentences, read out by VoiceOver: why it is down
    /// first; no percentage from too few results; no average time when
    /// nothing worked (as the desktop's Policy groups page).
    private func scoreDetail(_ sc: MemberScore?) -> String {
        guard let sc, sc.samples > 0 else { return Words.ui("pol.scoreDetailNone") }
        var lines: [String] = []
        if sc.down == true, sc.downReason == "failures" {
            lines.append(Words.ui("pol.detailDownFailures", ["n": String(sc.failures ?? 0)]))
        } else if sc.down == true, sc.downReason == "check" {
            lines.append(Words.ui("pol.detailDownCheck"))
        }
        lines.append(Words.ui("pol.detailScore", ["score": String(sc.score)]))
        lines.append(sc.few == true
            ? Words.ui("pol.detailFew")
            : Words.ui("pol.detailRate", ["rate": String(Int((sc.successRate * 100).rounded()))]))
        if let ms = sc.latencyMs, ms > 0 {
            lines.append(Words.ui("pol.detailMs", ["ms": String(ms)]))
        } else {
            lines.append(Words.ui("pol.detailNoMs"))
        }
        return lines.joined(separator: " ")
    }
}

/// A smart group member's score: "score 87" (red when down, grey when
/// there are too few results), or "not tested". The line under it says why.
private struct ScoreBadge: View {
    let score: MemberScore?

    var body: some View {
        let down = score?.down == true
        let untested = score == nil || score?.samples == 0
        let few = score?.few == true
        let text = untested ? Words.ui("pol.scoreUntested") : Words.ui("pol.score", ["n": String(score?.score ?? 0)])
        Badge(text: text, tone: down ? .bad : untested || few ? .neutral : .accent)
    }
}

/// "manual", "auto", "load balance · round-robin", ...
private func groupKind(_ g: GroupState) -> String {
    let kind = Words.ui("group.\(["url-test", "fallback", "load-balance", "smart"].contains(g.type) ? g.type : "select")")
    guard g.type == "load-balance" else { return kind }
    return kind + " · " + Words.ui(g.strategy == "consistent-hashing" ? "group.consistent-hashing" : "group.round-robin")
}

/// The current member, and the exit it leads to through nested groups.
private func currentText(_ g: GroupState) -> String? {
    guard g.type != "load-balance", !g.selected.isEmpty else { return nil }
    if let now = g.now, !now.isEmpty, now != g.selected { return "\(g.selected) → \(now)" }
    return g.selected
}

private func shortTime(_ iso: String) -> String {
    let f = ISO8601DateFormatter()
    f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
    guard let d = f.date(from: iso) ?? ISO8601DateFormatter().date(from: iso) else { return iso }
    return d.formatted(date: .omitted, time: .shortened)
}

/// The capture groups of pattern's first match in s, or nil.
private func matches(_ pattern: String, _ s: String) -> [String]? {
    guard let re = try? NSRegularExpression(pattern: pattern, options: [.dotMatchesLineSeparators]),
          let m = re.firstMatch(in: s, range: NSRange(s.startIndex..., in: s)) else { return nil }
    return (1 ..< m.numberOfRanges).map { i in
        Range(m.range(at: i), in: s).map { String(s[$0]) } ?? ""
    }
}
