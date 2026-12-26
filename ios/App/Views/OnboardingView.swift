import SwiftUI

/// The first-run guide on Home, as web/src/components/Onboarding.tsx on the
/// desktop: add lines, pick a line, turn on. Linker must be on to test
/// speed on a phone (that is the VPN), so step 2 picks a line without a
/// speed test; the Lines page tests once Linker is on.
struct OnboardingView: View {
    @EnvironmentObject private var model: AppModel
    @AppStorage(OnboardingView.key) private var state = ""
    @State private var sheet: Sheet?
    @State private var scanning = false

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
            .panelRows()
            Group {
                switch step {
                case 1: addLines
                case 2: pickAndTurnOn
                default: turnedOn
                }
            }
            .panelRows()
        }
        .linkerList()
        .contentMargins(.bottom, tabBarClearance, for: .scrollContent)
        .navigationTitle(Words.ui("onb.title"))
        .navigationBarTitleDisplayMode(.inline)
        .toolbar {
            Button(Words.ui("onb.skip")) { state = "skipped" }
        }
        .onAppear { if state.isEmpty { state = "active" } }
        .fullScreenCover(isPresented: $scanning) {
            ScanQRView { model.addText($0) }
        }
        .sheet(item: $sheet) { which in
            switch which {
            case .subscription: AddSubscriptionView().presentationDetents([.medium, .large])
            case .paste: PasteLinesView().presentationDetents([.medium, .large])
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
            Button {
                scanning = true
            } label: {
                GuideCard(icon: "qrcode.viewfinder", title: Words.ui("phone.scanQR"), detail: Words.ui("phone.scanQRBody"))
            }
            // PasteButton reads the clipboard without iOS asking each time.
            HStack(alignment: .center, spacing: 12) {
                GuideCard(icon: "list.clipboard", title: Words.ui("phone.addCopied"), detail: Words.ui("phone.addCopiedBody"))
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
                    Text(Words.ui("home.noLine")).foregroundStyle(Palette.muted)
                }
            } header: {
                Text(Words.ui("onb.step2"))
            } footer: {
                // A phone tests speed only while Linker is on (the VPN).
                Text(Words.ui("phone.testWhenOn"))
            }
            Section {
                Button {
                    model.toggle()
                } label: {
                    Label(Words.ui("onb.step3"), systemImage: "power")
                }
                .buttonStyle(PrimaryButtonStyle(fullWidth: true))
                .disabled(model.busy)
                .listRowBackground(Color.clear)
                .listRowInsets(EdgeInsets())
            } footer: {
                Text(Words.ui("phone.vpnOnce"))
            }
        }
    }

    // MARK: Step 3: on

    private var turnedOn: some View {
        Group {
            Section {
                Label {
                    Text(Words.ui("onb.turnedOn")).foregroundStyle(Palette.fg)
                } icon: {
                    Image(systemName: "checkmark.circle.fill").foregroundStyle(Palette.good)
                }
                .font(.lkHeadline)
                if let group = model.mainGroup {
                    LabeledContent(Words.ui("loc.current"), value: model.lineName(group.now ?? group.selected))
                }
            }
            Section {
                Button(Words.ui("onb.finish")) { state = "done" }
                    .buttonStyle(PrimaryButtonStyle(fullWidth: true))
                    .listRowBackground(Color.clear)
                    .listRowInsets(EdgeInsets())
            }
        }
    }
}

/// "1 Add lines  2 Pick a line  3 Turn on", the current step in colour.
private struct StepsRow: View {
    let current: Int
    @Environment(\.linkerAccent) private var accent

    var body: some View {
        HStack(spacing: 6) {
            ForEach(1 ... 3, id: \.self) { n in
                let on = n == current
                let past = n < current
                HStack(spacing: 4) {
                    ZStack {
                        Circle().fill(on || past ? accent.color : Palette.fg.opacity(0.08))
                        if past {
                            Image(systemName: "checkmark").font(.caption2.weight(.bold)).foregroundStyle(accent.onAccent)
                        } else {
                            Text("\(n)").font(.caption2.weight(.semibold)).foregroundStyle(on ? accent.onAccent : Palette.muted)
                        }
                    }
                    .frame(width: 20, height: 20)
                    Text(Words.ui("onb.step\(n)"))
                        .font(.caption.weight(on ? .semibold : .regular))
                        .foregroundStyle(on ? Palette.fg : Palette.muted)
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

    @Environment(\.linkerAccent) private var accent

    var body: some View {
        HStack(alignment: .top, spacing: Space.m) {
            Image(systemName: icon)
                .font(.body.weight(.medium))
                .foregroundStyle(accent.ink)
                .frame(width: 36, height: 36)
                .background(accent.color.opacity(0.14), in: RoundedRectangle(cornerRadius: Radius.control, style: .continuous))
            VStack(alignment: .leading, spacing: 3) {
                HStack(spacing: 6) {
                    Text(title).font(.body.weight(.medium)).foregroundStyle(Palette.fg)
                    if let badge {
                        Badge(text: badge, tone: .accent)
                    }
                }
                Text(detail).font(.lkCaption).foregroundStyle(Palette.muted)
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
                    Button {
                        text = UIPasteboard.general.string ?? text
                    } label: {
                        Label(Words.ui("phone.paste"), systemImage: "doc.on.clipboard")
                    }
                } footer: {
                    Text(Words.ui("imp.body"))
                }
                .panelRows()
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
                    .panelRows()
                }
            }
            .linkerList()
            .toastHost()
            .navigationTitle(Words.ui("imp.title"))
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) {
                    Button(Words.ui("phone.cancel")) { dismiss() }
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
