import SwiftUI

/// A group in the list: its name, kind and current member.
struct GroupSummaryRow: View {
    let group: GroupState

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            HStack {
                Text(group.name)
                Text(groupKind(group))
                    .font(.caption2)
                    .padding(.horizontal, 5)
                    .padding(.vertical, 1)
                    .background(Color.secondary.opacity(0.12), in: RoundedRectangle(cornerRadius: 4))
                    .foregroundStyle(.secondary)
            }
            if let current = currentText(group) {
                Text(current).font(.caption).foregroundStyle(.secondary).lineLimit(1)
            }
        }
    }
}

/// One policy group, as a card on the desktop's Policies page: kind,
/// members, the current member and the exit it leads to, why a fallback
/// group is on a backup, a smart group's last switch and member scores.
struct GroupView: View {
    @EnvironmentObject private var model: AppModel
    let name: String
    @State private var query = ""
    @State private var byLatency = false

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
                            Text(Words.ui("pol.onBackup"))
                                .font(.caption.weight(.medium))
                                .foregroundStyle(.orange)
                            Text(fallbackWhy(g)).font(.caption).foregroundStyle(.secondary)
                        }
                    }
                    if let sw = g.lastSwitch {
                        Text(Words.ui("pol.lastSwitch", ["time": shortTime(sw.at), "from": sw.from, "to": sw.to]) + " · " + switchWhy(sw))
                            .font(.caption)
                            .foregroundStyle(.secondary)
                    }
                }
                GroupMembers(group: g, query: query, byLatency: byLatency)
            } else {
                Text(Words.ui("pol.empty"))
            }
        }
        .quietSearch(text: $query, prompt: Words.ui("pol.searchGroup", ["group": name]))
        .contentMargins(.bottom, tabBarClearance, for: .scrollContent)
        .navigationTitle(name)
        .toolbar {
            Toggle(isOn: $byLatency) {
                Label(Words.ui("pol.sort"), systemImage: "arrow.up.arrow.down")
            }
            Button(Words.ui("pol.test")) { model.test(group: name) }
                .disabled(model.busy)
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

    /// Why a smart group last moved.
    private func switchWhy(_ sw: GroupSwitch) -> String {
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
                HStack(spacing: 6) {
                    Text(member).fontWeight(current ? .semibold : .regular).lineLimit(1)
                    if current {
                        Text(Words.ui("loc.current"))
                            .font(.caption2.weight(.medium))
                            .padding(.horizontal, 5)
                            .padding(.vertical, 1)
                            .background(Color.accentColor.opacity(0.15), in: RoundedRectangle(cornerRadius: 4))
                            .foregroundStyle(Color.accentColor)
                    }
                    if let scores = group.scores {
                        ScoreBadge(score: scores[member])
                    }
                }
                Text(subtitle).font(.caption2).foregroundStyle(.secondary).lineLimit(1)
                if let scores = group.scores, let line = scoreLine(scores[member]) {
                    Text(line).font(.caption2.monospacedDigit()).foregroundStyle(.secondary).lineLimit(1)
                }
            }
            Spacer()
            DelayLabel(delay: model.delays[member])
        }
        .contentShape(Rectangle())
        .accessibilityElement(children: .combine)
        .accessibilityHint(group.scores.map { scoreDetail($0[member]) } ?? "")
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
        let tone: Color = down ? .red : untested || few ? .secondary : .accentColor
        Text(text)
            .font(.caption2.weight(.medium).monospacedDigit())
            .padding(.horizontal, 5)
            .padding(.vertical, 1)
            .background(tone.opacity(0.12), in: RoundedRectangle(cornerRadius: 4))
            .foregroundStyle(tone)
    }
}

/// A latency result: "82 ms" in green, yellow or red, or why it failed.
struct DelayLabel: View {
    let delay: Delay?

    var body: some View {
        if let d = delay {
            if let ms = d.ms {
                Text("\(ms) ms").font(.caption.monospacedDigit()).foregroundStyle(latencyColor(ms))
            } else {
                Text(Words.delayFailure(d)?.label ?? String(localized: "Timeout"))
                    .font(.caption)
                    .foregroundStyle(.red)
            }
        }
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
