import SwiftUI

/// Settings > Rules: the rules in the order they are checked, read only
/// (web/src/pages/Rules.tsx edits them on the desktop).
struct RulesView: View {
    @EnvironmentObject private var model: AppModel
    @State private var query = ""

    /// A row of the list: a rule (numbered by its place in the rules) or
    /// a rule an override adds, in the place it goes (no number).
    private enum Row {
        case rule(Int, RuleInfo)
        case added(OverrideRuleInfo)
    }

    /// The rules in order, each override rule before the rule it goes
    /// before (several keep their order), the ones going at the end last;
    /// filtered by the search.
    private var shown: [Row] {
        guard let rules = model.rules else { return [] }
        let added = Dictionary(grouping: model.ruleOverrides) { min(max($0.before, 0), rules.count) }
        var rows: [Row] = []
        for (i, rule) in rules.enumerated() {
            rows += (added[i] ?? []).map(Row.added)
            rows.append(.rule(i + 1, rule))
        }
        rows += (added[rules.count] ?? []).map(Row.added)
        let needle = query.trimmingCharacters(in: .whitespaces).lowercased()
        guard !needle.isEmpty else { return rows }
        return rows.filter { row in
            switch row {
            case let .rule(_, r): return "\(r.line) \(r.policy)".lowercased().contains(needle)
            case let .added(o): return "\(o.line) \(o.policy) \(o.override)".lowercased().contains(needle)
            }
        }
    }

    var body: some View {
        List {
            if model.rules == nil {
                ProgressView().frame(maxWidth: .infinity)
            } else {
                Section {
                    ForEach(Array(shown.enumerated()), id: \.offset) { _, row in
                        switch row {
                        case let .rule(n, rule): RuleRow(index: n, rule: rule)
                        case let .added(o): OverrideRuleRow(rule: o)
                        }
                    }
                } footer: {
                    Text("Read only here. Edit rules in Linker on your computer.")
                }
            }
        }
        .quietSearch(text: $query, prompt: String(localized: "Search rules"))
        .contentMargins(.bottom, tabBarClearance, for: .scrollContent)
        .navigationTitle(Words.ui("rules.title"))
        .refreshable { await model.loadRules() }
        .onAppear { model.loadRules() }
    }
}

private struct RuleRow: View {
    let index: Int
    let rule: RuleInfo

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Text("\(index)").font(.caption2.monospacedDigit()).foregroundStyle(.secondary).frame(minWidth: 20, alignment: .trailing)
            VStack(alignment: .leading, spacing: 2) {
                // The tag stays on the first line, whole; a long rule wraps.
                HStack(alignment: .firstTextBaseline, spacing: 6) {
                    Text(what).font(.callout).lineLimit(2)
                    if let tag = sourceTag {
                        Text(tag)
                            .font(.caption2)
                            .lineLimit(1)
                            .fixedSize()
                            .padding(.horizontal, 4)
                            .overlay(RoundedRectangle(cornerRadius: 3).stroke(Color.secondary.opacity(0.4)))
                            .foregroundStyle(.secondary)
                    }
                }
                if let error = rule.error, !error.isEmpty {
                    Text(Words.ui("rules.unreadable") + ": " + error).font(.caption2).foregroundStyle(.red)
                }
                if let by = rule.removedBy, !by.isEmpty {
                    Text(Words.ui("ovr.mark.removed", ["name": by])).font(.caption2).foregroundStyle(.secondary)
                }
            }
            Spacer()
            Text(rule.policy).font(.caption.weight(.medium)).foregroundStyle(.secondary).lineLimit(1)
        }
        // An override takes it out: dimmed and struck through, in place.
        .strikethrough(rule.removedBy?.isEmpty == false, color: .secondary)
        .opacity(rule.removedBy?.isEmpty == false ? 0.55 : 1)
    }

    /// "DOMAIN-SUFFIX google.com", or "Everything else" for the final rule.
    private var what: String {
        let type = rule.type.uppercased()
        if type == "MATCH" || type == "FINAL" { return Words.ui("rules.everythingElse") }
        if let value = rule.value, !value.isEmpty, rule.conditions == nil { return "\(type) \(value)" }
        return rule.line
    }

    /// Where a rule comes from (module, devices, temporary), as the
    /// desktop tags it; the person's own rules have no tag.
    private var sourceTag: String? {
        guard let s = rule.source, !s.isEmpty, s != "manual", s != "final" else { return nil }
        return Words.text("rules.src.\(s)") ?? s
    }
}

/// A rule an override adds, in its place: like a rule, without a number,
/// with the override's name. Read only; it is edited in its override.
private struct OverrideRuleRow: View {
    let rule: OverrideRuleInfo

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 8) {
            Image(systemName: "plus")
                .font(.caption2.weight(.semibold))
                .foregroundStyle(Color.accentColor)
                .frame(minWidth: 20, alignment: .trailing)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 2) {
                Text(what).font(.callout).lineLimit(2)
                Text(Words.ui("ovr.mark.from", ["name": rule.override])).font(.caption2).foregroundStyle(Color.accentColor)
                if let error = rule.error, !error.isEmpty {
                    Text(Words.ui("rules.unreadable") + ": " + error).font(.caption2).foregroundStyle(.red)
                }
            }
            Spacer()
            Text(rule.policy).font(.caption.weight(.medium)).foregroundStyle(.secondary).lineLimit(1)
        }
        .accessibilityElement(children: .combine)
    }

    private var what: String {
        let type = rule.type.uppercased()
        if let value = rule.value, !value.isEmpty, rule.conditions == nil { return "\(type) \(value)" }
        return rule.line
    }
}

/// Settings > Modules: each module, read only (web/src/components/Modules.tsx
/// adds, switches and removes them on the desktop).
struct ModulesView: View {
    @EnvironmentObject private var model: AppModel

    var body: some View {
        List {
            if let modules = model.modules {
                if modules.isEmpty {
                    Text(Words.ui("mod.none")).foregroundStyle(.secondary)
                } else {
                    Section {
                        ForEach(modules, id: \.name) { m in
                            NavigationLink {
                                ModuleDetail(module: m)
                            } label: {
                                ModuleRow(module: m)
                            }
                        }
                    } footer: {
                        Text(Words.ui("mod.hint") + "\n" + Words.ui("mod.neverRun"))
                    }
                }
            } else {
                ProgressView().frame(maxWidth: .infinity)
            }
        }
        .contentMargins(.bottom, tabBarClearance, for: .scrollContent)
        .navigationTitle(Words.ui("mod.title"))
        .refreshable { await model.loadModules() }
        .onAppear { model.loadModules() }
    }
}

private struct ModuleRow: View {
    let module: ModuleInfo

    var body: some View {
        VStack(alignment: .leading, spacing: 3) {
            HStack {
                Text(module.name).fontWeight(.medium)
                Spacer()
                Image(systemName: module.enabled ? "checkmark.circle.fill" : "circle")
                    .foregroundStyle(module.enabled ? Color.accentColor : Color.secondary)
                    .accessibilityLabel(module.enabled ? "On" : "Off")
            }
            if let d = module.description, !d.isEmpty {
                Text(d).font(.caption).foregroundStyle(.secondary).lineLimit(2)
            }
            Text(counts(module) + " · " + (module.remote ? module.source : Words.ui("mod.pasted")))
                .font(.caption2)
                .foregroundStyle(.secondary)
                .lineLimit(1)
            if let error = module.lastError, !error.isEmpty {
                Text(error).font(.caption2).foregroundStyle(.red).lineLimit(2)
            }
            if module.update != nil {
                Text(Words.ui("mod.updateAvailable")).font(.caption2.weight(.medium)).foregroundStyle(.orange)
            }
        }
    }
}

private struct ModuleDetail: View {
    let module: ModuleInfo

    var body: some View {
        List {
            Section {
                LabeledContent(Words.ui("mod.via"), value: viaText(module.via))
                Text(counts(module)).font(.callout)
                if let d = module.description, !d.isEmpty { Text(d).font(.callout) }
            }
            Section(Words.ui("mod.showRules", ["name": module.name])) {
                ForEach(Array(module.rules.enumerated()), id: \.offset) { _, line in
                    Text(line).font(.caption.monospaced())
                }
            }
            if let left = module.leftOut, !left.isEmpty {
                Section(Words.ui("mod.leftOut", ["n": String(left.count)])) {
                    ForEach(Array(left.enumerated()), id: \.offset) { _, line in
                        Text(line).font(.caption.monospaced()).foregroundStyle(.secondary)
                    }
                }
            }
            if let skipped = module.skipped, !skipped.isEmpty {
                Section(Words.ui("mod.skipped")) {
                    ForEach(Array(skipped.enumerated()), id: \.offset) { _, s in
                        Text(s.text).font(.caption)
                    }
                }
            }
        }
        .contentMargins(.bottom, tabBarClearance, for: .scrollContent)
        .navigationTitle(module.name)
    }

    /// Where rules naming a policy Linker does not have go.
    private func viaText(_ via: String) -> String {
        switch via {
        case "proxy", "auto", "direct": return Words.ui("mod.via.\(via)")
        default: return via.hasPrefix("node:") ? String(via.dropFirst(5)) : via
        }
    }
}

/// "12 rules · 3 hosts · 1 DNS server", as the desktop counts a module.
private func counts(_ m: ModuleInfo) -> String {
    Words.ui("mod.counts", ["rules": String(m.rules.count), "hosts": String(m.hosts), "dns": String(m.dnsPolicy)])
}
