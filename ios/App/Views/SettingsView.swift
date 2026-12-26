import SwiftUI

/// Settings: lines and rules, import, appearance, and about.
struct SettingsView: View {
    @EnvironmentObject private var model: AppModel
    @AppStorage(OnboardingView.key) private var guide = ""
    @AppStorage(ThemeChoice.key) private var theme = ThemeChoice.system.rawValue

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    LinkerSegmented(
                        options: ThemeChoice.allCases.map { SegmentOption(value: $0.rawValue, label: $0.name) },
                        selection: ThemeChoice(rawValue: theme)?.rawValue ?? ThemeChoice.system.rawValue
                    ) { theme = $0 }
                    .accessibilityElement(children: .contain)
                    .accessibilityLabel(Words.ui("set.theme"))
                    .listRowInsets(EdgeInsets(top: Space.m, leading: Space.l, bottom: Space.m, trailing: Space.l))
                    AccentPicker(selection: model.accent) { model.setAccent($0) }
                        .disabled(model.status == nil)
                } header: {
                    Text(Words.ui("set.theme"))
                }
                .panelRows()

                Section {
                    // A row that opens the guide on Home, like the rows that
                    // open pages: icon, title and a chevron.
                    Button {
                        guide = "active"
                        model.tab = .home
                    } label: {
                        HStack {
                            SettingsLabel(Words.ui("onb.reopenButton"), icon: "map")
                            Spacer()
                            Image(systemName: "chevron.right")
                                .font(.footnote.weight(.semibold))
                                .foregroundStyle(Palette.soft)
                        }
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .disabled(guide == "active")
                } header: {
                    Text(Words.ui("onb.reopen"))
                } footer: {
                    Text(Words.ui("onb.reopenHint"))
                }
                .panelRows()

                // The desktop's AI assistant page, as a row (docs/assistant.md).
                Section {
                    NavigationLink {
                        DataUsageView()
                    } label: {
                        SettingsLabel(Words.ui("nav.stats"), icon: "chart.bar")
                    }
                    NavigationLink {
                        AssistantView()
                    } label: {
                        SettingsLabel(Words.ui("ag.title"), icon: "sparkles")
                    }
                }
                .panelRows()

                // The desktop's Advanced pages (ui-standard.md §5.2, §5.5).
                Section {
                    NavigationLink {
                        SubscriptionsView()
                    } label: {
                        subscriptionsLabel
                    }
                    NavigationLink {
                        RequestsView()
                    } label: {
                        SettingsLabel(Words.ui("nav.requests"), icon: "dot.radiowaves.left.and.right")
                    }
                    NavigationLink {
                        PolicyGroupsView()
                    } label: {
                        SettingsLabel(Words.ui("nav.policies"), icon: "square.3.layers.3d")
                    }
                    NavigationLink {
                        RulesView()
                    } label: {
                        SettingsLabel(Words.ui("nav.rules"), icon: "list.number")
                    }
                    NavigationLink {
                        ModulesView()
                    } label: {
                        SettingsLabel(Words.ui("mod.title"), icon: "puzzlepiece.extension")
                    }
                } header: {
                    Text(Words.ui("nav.advanced"))
                }
                .panelRows()

                Section {
                    LabeledContent(Words.ui("phone.lineCount"), value: "\(model.status?.nodes ?? 0)")
                    #if targetEnvironment(simulator)
                    LabeledContent("Simulator", value: "proxy on 127.0.0.1:\(Shared.simulatorProxyPort)")
                    #endif
                    Link(Words.ui("phone.source"), destination: URL(string: "https://github.com/chenhg5/linker")!)
                } header: {
                    Text(Words.ui("phone.about"))
                }
                .panelRows()
            }
            .linkerList()
            .contentMargins(.bottom, tabBarClearance, for: .scrollContent)
            .navigationTitle(Words.ui("nav.settings"))
            .navigationBarTitleDisplayMode(.inline)
        }
    }
}

/// A settings row: a monochrome symbol in the accent and a title, as the
/// desktop's sidebar (no colourful icon tiles).
extension SettingsView {
    /// Subscriptions, with how many need a look (a plan alert, or updates
    /// that keep failing), as the desktop's dot in the sidebar.
    fileprivate var subscriptionsLabel: some View {
        let n = model.subscriptionTroubles
        return HStack {
            SettingsLabel(Words.ui("nav.subscriptions"), icon: "dot.radiowaves.up.forward")
            Spacer(minLength: Space.s)
            if n > 0 {
                Badge(text: String(n), tone: .warn)
                    .accessibilityLabel(Words.ui("phone.subTrouble", ["n": String(n)]))
            }
        }
    }
}

private struct SettingsLabel: View {
    let title: String
    let icon: String

    init(_ title: String, icon: String) {
        self.title = title
        self.icon = icon
    }

    @Environment(\.linkerAccent) private var accent

    var body: some View {
        Label {
            Text(title).foregroundStyle(Palette.fg)
        } icon: {
            Image(systemName: icon)
                .symbolRenderingMode(.hierarchical)
                .foregroundStyle(accent.ink)
        }
    }
}

/// The accent colours as swatches, each as it looks in the current mode,
/// with the chosen one ringed and named. Linker keeps the choice, so the
/// desktop app and the LAN web page show the same colour
/// (docs/appearance.md).
private struct AccentPicker: View {
    let selection: AccentChoice
    let pick: (AccentChoice) -> Void

    @Environment(\.isEnabled) private var enabled

    var body: some View {
        VStack(alignment: .leading, spacing: Space.s) {
            HStack {
                Text(Words.ui("set.accent")).foregroundStyle(Palette.fg)
                Spacer()
                Text(selection.name).foregroundStyle(Palette.muted)
            }
            HStack(spacing: Space.m) {
                ForEach(AccentChoice.allCases) { a in
                    Button {
                        pick(a)
                    } label: {
                        ZStack {
                            Circle().fill(a.color)
                            Circle().strokeBorder(Palette.line, lineWidth: 1)
                            if a == selection {
                                Image(systemName: "checkmark")
                                    .font(.caption.weight(.bold))
                                    .foregroundStyle(a.onAccent)
                            }
                        }
                        .frame(width: 30, height: 30)
                        .padding(3)
                        .overlay {
                            if a == selection {
                                Circle().strokeBorder(a.color, lineWidth: 2)
                            }
                        }
                        .frame(minWidth: 44, minHeight: 44)
                        .contentShape(Circle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel(a.name)
                    .accessibilityAddTraits(a == selection ? .isSelected : [])
                }
            }
            .opacity(enabled ? 1 : 0.5)
            .sensoryFeedback(.selection, trigger: selection)
        }
        .padding(.vertical, Space.xs)
    }
}
