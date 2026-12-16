import SwiftUI

/// The first-run guide on Home, as web/src/components/Onboarding.tsx on the
/// desktop: add lines, pick a line, turn on. Linker must be on to test
/// speed on a phone (that is the VPN), so step 2 picks a line without a
/// speed test; the Lines page tests once Linker is on.
struct OnboardingView: View {
    @EnvironmentObject private var model: AppModel
    @AppStorage(OnboardingView.key) private var state = ""
    @State private var sheet: Sheet?

    /// UserDefaults key: "active" while the guide runs (or after Settings
    /// reopens it), "done" or "skipped" afterwards; never set before.
    static let key = "linker.onboarding"

    /// Shown while it runs, or to someone with no lines who never saw it.
    /// People who already have lines never see it unasked.
    static func shows(state: String, nodes: Int?) -> Bool {
        state == "active" || (state.isEmpty && nodes == 0)
    }

    private enum Sheet: String, Identifiable {
        case subscription, paste
        var id: String { rawValue }
    }

    private var step: Int {
        if (model.status?.nodes ?? 0) == 0 { return 1 }
        return model.running ? 3 : 2
    }

    var body: some View {
        List {
            Section {
                StepsRow(current: step)
            }
            switch step {
            case 1: addLines
            case 2: pickAndTurnOn
            default: turnedOn
            }
        }
        .contentMargins(.bottom, tabBarClearance, for: .scrollContent)
        .navigationTitle(Words.ui("onb.title"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            Button(Words.ui("onb.skip")) { state = "skipped" }
        }
        .onAppear { if state.isEmpty { state = "active" } }
        .sheet(item: $sheet) { which in
            switch which {
            case .subscription: AddSubscriptionView()
            case .paste: PasteLinesView()
            }
        }
    }

    // MARK: Step 1: add lines

    private var addLines: some View {
        Section {
            Button {
                sheet = .subscription
            } label: {
                GuideCard(icon: "dot.radiowaves.up.forward", title: Words.ui("home.addSub"), detail: Words.ui("onb.subBody"), badge: Words.ui("onb.recommended"))
            }
            Button {
                sheet = .paste
            } label: {
                GuideCard(icon: "doc.on.clipboard", title: Words.ui("onb.paste"), detail: Words.ui("onb.pasteBody"))
            }
            // PasteButton reads the clipboard without iOS asking each time.
            HStack(alignment: .center, spacing: 12) {
                GuideCard(icon: "list.clipboard", title: String(localized: "Add what you copied"), detail: String(localized: "A subscription address, share links or a config you copied."))
                PasteButton(payloadType: String.self) { strings in
                    let text = strings.joined(separator: "\n")
                    Task { @MainActor in model.addFromClipboard(text) }
                }
                .labelStyle(.iconOnly)
                .buttonBorderShape(.capsule)
                .disabled(model.busy)
            }
        } header: {
            Text(Words.ui("onb.step1"))
        } footer: {
            Text(Words.ui("onb.importBody"))
        }
        .buttonStyle(.plain)
        .disabled(model.busy)
    }

    // MARK: Step 2: pick a line, turn on

    private var pickAndTurnOn: some View {
        Group {
            Section {
                if let group = model.mainGroup {
                    NavigationLink {
                        GroupView(name: group.name)
                    } label: {
                        LabeledContent(Words.ui("onb.chosen"), value: model.lineName(group.selected))
                    }
                } else {
                    Text(Words.ui("home.noLine")).foregroundStyle(.secondary)
                }
            } header: {
                Text(Words.ui("onb.step2"))
            } footer: {
                // A phone tests speed only while Linker is on (the VPN).
                Text("Once Linker is on, you can test each line's speed on the Lines page.")
            }
            Section {
                Button {
                    model.toggle()
                } label: {
                    Text(Words.ui("onb.step3")).frame(maxWidth: .infinity)
                }
                .buttonStyle(.borderedProminent)
                .controlSize(.large)
                .disabled(model.busy)
                .listRowBackground(Color.clear)
                .listRowInsets(EdgeInsets())
            } footer: {
                Text("iOS asks once to allow Linker's VPN configuration.")
            }
        }
    }

    // MARK: Step 3: on

    private var turnedOn: some View {
        Section {
            Label(Words.ui("onb.turnedOn"), systemImage: "checkmark.circle.fill")
                .font(.headline)
                .foregroundStyle(.green)
            if let group = model.mainGroup {
                LabeledContent(Words.ui("loc.current"), value: model.lineName(group.now ?? group.selected))
            }
            Button(Words.ui("onb.finish")) { state = "done" }
                .buttonStyle(.borderedProminent)
        }
    }
}

/// "1 Add lines  2 Pick a line  3 Turn on", the current step in colour.
private struct StepsRow: View {
    let current: Int

    var body: some View {
        HStack(spacing: 6) {
            ForEach(1 ... 3, id: \.self) { n in
                let on = n == current
                let past = n < current
                HStack(spacing: 4) {
                    ZStack {
                        Circle().fill(on || past ? Color.accentColor : Color.secondary.opacity(0.2))
                        if past {
                            Image(systemName: "checkmark").font(.caption2.weight(.bold)).foregroundStyle(.white)
                        } else {
                            Text("\(n)").font(.caption2.weight(.semibold)).foregroundStyle(on ? .white : .secondary)
                        }
                    }
                    .frame(width: 20, height: 20)
                    Text(Words.ui("onb.step\(n)"))
                        .font(.caption.weight(on ? .semibold : .regular))
                        .foregroundStyle(on ? .primary : .secondary)
                        .lineLimit(1)
                        .minimumScaleFactor(0.8)
                }
                if n < 3 { Spacer(minLength: 2) }
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(Words.ui("onb.step\(current)"))
        .accessibilityValue("\(current) / 3")
    }
}

/// One way to add lines: icon, title, a line of explanation.
private struct GuideCard: View {
    let icon: String
    let title: String
    let detail: String
    var badge: String?

    var body: some View {
        HStack(alignment: .top, spacing: 12) {
            Image(systemName: icon)
                .font(.body)
                .foregroundStyle(Color.accentColor)
                .frame(width: 24)
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 6) {
                    Text(title).fontWeight(.medium)
                    if let badge {
                        Text(badge)
                            .font(.caption2.weight(.medium))
                            .padding(.horizontal, 5)
                            .padding(.vertical, 1)
                            .background(Color.accentColor.opacity(0.15), in: RoundedRectangle(cornerRadius: 4))
                            .foregroundStyle(Color.accentColor)
                    }
                }
                Text(detail).font(.caption).foregroundStyle(.secondary)
            }
            Spacer(minLength: 0)
        }
        .padding(.vertical, 4)
        .contentShape(Rectangle())
    }
}

/// Paste share links or a config (web/src/components/dialogs.tsx
/// ImportDialog); a subscription address is offered as a subscription.
struct PasteLinesView: View {
    @EnvironmentObject private var model: AppModel
    @Environment(\.dismiss) private var dismiss
    @State private var text = ""

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    TextEditor(text: $text)
                        .frame(minHeight: 160)
                        .font(.footnote.monospaced())
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                } footer: {
                    Text(Words.ui("imp.body"))
                }
                if let url = AppModel.subscriptionURL(text) {
                    Section {
                        Button {
                            model.addSubscription(name: "", url: url) { dismiss() }
                        } label: {
                            Label(Words.ui("imp.addAsSub"), systemImage: "dot.radiowaves.up.forward")
                        }
                    } header: {
                        Text(Words.ui("imp.looksLikeSub"))
                    } footer: {
                        Text(Words.ui("imp.looksLikeSubHint"))
                    }
                }
            }
            .navigationTitle(Words.ui("imp.title"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button("Cancel") { dismiss() }
                }
                ToolbarItem(placement: .confirmationAction) {
                    Button(Words.ui("imp.import")) {
                        model.importText(text) { dismiss() }
                    }
                    .disabled(text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty || model.busy)
                }
            }
        }
    }
}
