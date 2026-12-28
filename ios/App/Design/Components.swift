import SwiftUI

// Reusable pieces in the desktop app's style (web/src/index.css .card,
// web/src/components/ui.tsx, web/src/components/filters.tsx), built from
// the tokens in Theme.swift.

// MARK: Surfaces

/// The desktop's .card: the panel colour, rounded 16, a hairline border and
/// a very light shadow.
private struct CardStyle: ViewModifier {
    var padding: CGFloat
    @Environment(\.displayScale) private var scale

    func body(content: Content) -> some View {
        content
            .padding(padding)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(Palette.panel, in: RoundedRectangle(cornerRadius: Radius.card, style: .continuous))
            .overlay {
                RoundedRectangle(cornerRadius: Radius.card, style: .continuous)
                    .strokeBorder(Palette.line, lineWidth: 1 / scale)
            }
            .shadow(color: .black.opacity(0.04), radius: 1, x: 0, y: 1)
    }
}

extension View {
    /// A card, with padding inside (0 for a card of rows).
    func card(padding: CGFloat = Space.l) -> some View {
        modifier(CardStyle(padding: padding))
    }

    /// A List or Form on the desktop's page colour; give its sections
    /// panelRows() so rows sit on cards.
    func linkerList() -> some View {
        scrollContentBackground(.hidden)
            .background(Palette.bg)
    }

    /// List rows on the panel colour with hairlines in the line colour.
    func panelRows() -> some View {
        listRowBackground(Palette.panel)
            .listRowSeparatorTint(Palette.line)
    }
}

// MARK: Labels

/// A card's header as on the desktop's Home: a small muted title and, on
/// the right, an action in the accent ("Change ›").
struct CardHeader: View {
    let title: String
    var action: String?

    @Environment(\.linkerAccent) private var accent

    var body: some View {
        HStack(spacing: Space.xs) {
            Text(title)
                .font(.lkLabel)
                .foregroundStyle(Palette.muted)
            Spacer(minLength: Space.s)
            if let action {
                HStack(spacing: 2) {
                    Text(action)
                    Image(systemName: "chevron.right").imageScale(.small)
                }
                .font(.footnote.weight(.medium))
                .foregroundStyle(accent.ink)
            }
        }
    }
}

/// A section's title above a group of cards or rows.
struct SectionLabel: View {
    let text: String
    var count: Int?
    var flag: String?

    var body: some View {
        HStack(spacing: Space.xs + 2) {
            if let flag { FlagView(code: flag, size: .footnote) }
            Text(text).font(.lkLabel).foregroundStyle(Palette.fg)
            if let count {
                Text("\(count)").font(.lkNumber(.footnote)).foregroundStyle(Palette.muted)
            }
        }
        .padding(.horizontal, Space.xs)
        .accessibilityElement(children: .combine)
        .accessibilityAddTraits(.isHeader)
    }
}

// MARK: Badges and chips

/// What a badge says by its colour.
enum Tone {
    case accent, neutral, good, warn, bad

    func color(_ accent: AccentChoice) -> Color {
        switch self {
        case .accent: return accent.color
        case .neutral: return Palette.muted
        case .good: return Palette.good
        case .warn: return Palette.warn
        case .bad: return Palette.bad
        }
    }

    /// Text on the tone's tint: the accent's ink (4.5:1 on a tint), else
    /// the tone itself.
    func ink(_ accent: AccentChoice) -> Color {
        self == .accent ? accent.ink : color(accent)
    }
}

/// A small label on a tint ("Recommended", "Failed", "score 87"); filled
/// is the desktop's CurrentTag: a capsule in the accent.
struct Badge: View {
    let text: String
    var tone: Tone = .neutral
    var filled = false

    @Environment(\.linkerAccent) private var accent

    var body: some View {
        Group {
            if filled {
                Text(text)
                    .padding(.horizontal, 7)
                    .padding(.vertical, 1)
                    .background(tone.color(accent), in: Capsule())
                    .foregroundStyle(accent.onAccent)
            } else {
                Text(text)
                    .padding(.horizontal, 5)
                    .padding(.vertical, 1)
                    .background(tone.color(accent).opacity(tone == .neutral ? 0.12 : 0.15), in: RoundedRectangle(cornerRadius: Radius.badge - 1, style: .continuous))
                    .foregroundStyle(tone.ink(accent))
            }
        }
        .font(.lkBadge)
        .lineLimit(1)
        .fixedSize()
    }
}

/// The desktop's filter chip: a capsule with a hairline; chosen, it takes
/// the accent's border and a light accent tint.
struct Chip<Label: View>: View {
    let on: Bool
    var count: Int?
    let action: () -> Void
    let label: Label

    init(on: Bool, count: Int? = nil, action: @escaping () -> Void, @ViewBuilder label: () -> Label) {
        self.on = on
        self.count = count
        self.action = action
        self.label = label()
    }

    var body: some View {
        Button(action: action) {
            ChipFace(on: on, count: count) { label }
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(on ? .isSelected : [])
    }
}

/// A chip's look, for chips that are a Menu's label rather than a button.
struct ChipFace<Label: View>: View {
    let on: Bool
    var count: Int?
    let label: Label

    init(on: Bool, count: Int? = nil, @ViewBuilder label: () -> Label) {
        self.on = on
        self.count = count
        self.label = label()
    }

    @Environment(\.linkerAccent) private var accent
    @Environment(\.displayScale) private var scale

    var body: some View {
        HStack(spacing: 5) {
            label.lineLimit(1)
            if let count {
                Text("\(count)").font(.lkNumber(.caption)).opacity(0.7)
            }
        }
        .font(.subheadline.weight(on ? .medium : .regular))
        .foregroundStyle(on ? Palette.fg : Palette.muted)
        .padding(.horizontal, Space.m)
        .frame(minHeight: 32)
        .background(on ? accent.color.opacity(0.12) : Palette.panel, in: Capsule())
        .overlay(Capsule().strokeBorder(on ? accent.color : Palette.line, lineWidth: on ? 1 : 1 / scale))
        .contentShape(Capsule())
    }
}

// MARK: Status

/// A country flag, softened as the desktop's .flag filter does, so flags
/// sit quietly in the grey interface; a globe when the place is unknown.
struct FlagView: View {
    let code: String?
    var size: Font = .title3

    var body: some View {
        Text(code.map { $0.isEmpty || $0 == "?" ? "🌐" : flagEmoji($0) } ?? "🌐")
            .font(size)
            .saturation(0.42)
            .contrast(0.92)
            .accessibilityHidden(true)
    }
}

/// The connection dot: green and breathing while connected, amber in
/// direct mode, grey when off.
struct StatusDot: View {
    enum Kind { case on, paused, off }
    let state: Kind

    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var pulse = false

    private var color: Color {
        switch state {
        case .on: return Palette.good
        case .paused: return Palette.warn
        case .off: return Palette.fg.opacity(0.25)
        }
    }

    var body: some View {
        ZStack {
            if state == .on, !reduceMotion {
                Circle()
                    .fill(Palette.good.opacity(0.4))
                    .scaleEffect(pulse ? 2.4 : 1)
                    .opacity(pulse ? 0 : 1)
                    .animation(.easeOut(duration: 1.6).repeatForever(autoreverses: false), value: pulse)
            }
            Circle().fill(color)
        }
        .frame(width: 10, height: 10)
        .onAppear { pulse = true }
        .accessibilityHidden(true)
    }
}

/// A latency result: "82 ms" in the latency colours, why the test failed,
/// or a dash; a result over a day old is greyed out. bars adds the
/// three-step signal the Lines page shows.
struct LatencyView: View {
    let delay: Delay?
    var bars = false
    var font: Font = .lkNumber(.caption)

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
            if bars {
                HStack(alignment: .bottom, spacing: 2) {
                    ForEach(1 ... 3, id: \.self) { i in
                        Capsule()
                            .fill(i <= q.bars ? (stale ? Palette.muted : tone(q)) : Palette.fg.opacity(0.12))
                            .frame(width: 3, height: CGFloat(4 + i * 3))
                    }
                }
                .accessibilityHidden(true)
            }
            if let d = delay {
                if let ms = d.ms {
                    Text("\(ms) ms").font(font).foregroundStyle(stale ? Palette.muted : latencyColor(ms))
                } else {
                    Text(Words.delayFailure(d)?.label ?? Words.ui("q.timeout"))
                        .font(.lkCaption)
                        .foregroundStyle(stale ? Palette.muted : Palette.bad)
                }
            } else if bars {
                Text("—").font(.lkCaption).foregroundStyle(Palette.muted.opacity(0.6))
            }
        }
        .accessibilityHint(stale ? Words.ui("loc.stale") : "")
    }

    private func tone(_ q: Quality) -> Color {
        switch q {
        case .great: return Palette.good
        case .ok: return Palette.warn
        default: return Palette.bad
        }
    }
}

// MARK: Controls

/// The desktop's Segmented control: a grey track with the chosen option on
/// a raised panel that slides.
struct SegmentOption<Value: Hashable>: Identifiable {
    let value: Value
    let label: String
    var id: Value { value }
}

struct LinkerSegmented<Value: Hashable>: View {
    let options: [SegmentOption<Value>]
    let selection: Value
    let onChange: (Value) -> Void

    @Namespace private var thumb

    var body: some View {
        HStack(spacing: 2) {
            ForEach(options) { o in
                let on = o.value == selection
                Button {
                    guard !on else { return }
                    withAnimation(.snappy(duration: 0.25)) { onChange(o.value) }
                } label: {
                    Text(o.label)
                        .font(.subheadline.weight(.medium))
                        .lineLimit(1)
                        .minimumScaleFactor(0.8)
                        .foregroundStyle(on ? Palette.fg : Palette.muted)
                        .frame(maxWidth: .infinity, minHeight: 32)
                        .background {
                            if on {
                                RoundedRectangle(cornerRadius: Radius.control - 2, style: .continuous)
                                    .fill(Palette.panel)
                                    .shadow(color: .black.opacity(0.08), radius: 1.5, x: 0, y: 1)
                                    .matchedGeometryEffect(id: "thumb", in: thumb)
                            }
                        }
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityAddTraits(on ? .isSelected : [])
            }
        }
        .padding(2)
        .background(Palette.fg.opacity(0.06), in: RoundedRectangle(cornerRadius: Radius.control, style: .continuous))
        .sensoryFeedback(.selection, trigger: selection)
    }
}

/// The desktop's btn-primary: the accent with page-coloured text, radius
/// 10. 36 pt and as wide as its label by default; fullWidth (44 pt, the
/// whole width) only for the single action of a sheet, an empty state or
/// the guide (ui-standard.md, Buttons).
struct PrimaryButtonStyle: ButtonStyle {
    var fullWidth = false

    @Environment(\.linkerAccent) private var accent
    @Environment(\.isEnabled) private var enabled

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(fullWidth ? .body.weight(.semibold) : .subheadline.weight(.semibold))
            .foregroundStyle(accent.onAccent)
            .padding(.horizontal, fullWidth ? 0 : Space.l)
            .frame(maxWidth: fullWidth ? .infinity : nil, minHeight: fullWidth ? 44 : 36)
            .background(configuration.isPressed ? accent.color2 : accent.color,
                        in: RoundedRectangle(cornerRadius: Radius.control, style: .continuous))
            .contentShape(RoundedRectangle(cornerRadius: Radius.control, style: .continuous))
            .opacity(enabled ? 1 : 0.5)
    }
}

/// The desktop's btn-ghost: the panel with a hairline.
struct SecondaryButtonStyle: ButtonStyle {
    @Environment(\.isEnabled) private var enabled
    @Environment(\.displayScale) private var scale

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.subheadline.weight(.medium))
            .foregroundStyle(Palette.fg)
            .padding(.horizontal, Space.l)
            .frame(minHeight: 36)
            .background(configuration.isPressed ? Palette.inset : Palette.panel,
                        in: RoundedRectangle(cornerRadius: Radius.control, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: Radius.control, style: .continuous).strokeBorder(Palette.line, lineWidth: 1 / scale))
            .opacity(enabled ? 1 : 0.5)
    }
}

/// A card or row that dims a little under the finger.
struct PressableStyle: ButtonStyle {
    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .opacity(configuration.isPressed ? 0.7 : 1)
            .scaleEffect(configuration.isPressed ? 0.985 : 1)
            .animation(.easeOut(duration: 0.12), value: configuration.isPressed)
    }
}

/// A small button as the desktop's btn (h-8): prominent is btn-primary (the
/// accent with page-coloured text), otherwise btn-ghost (the panel with a
/// hairline). Home's Turn on / Disconnect.
struct SmallButtonStyle: ButtonStyle {
    var prominent = true

    @Environment(\.linkerAccent) private var accent
    @Environment(\.isEnabled) private var enabled
    @Environment(\.displayScale) private var scale

    func makeBody(configuration: Configuration) -> some View {
        let shape = RoundedRectangle(cornerRadius: Radius.control, style: .continuous)
        return configuration.label
            .font(.subheadline.weight(.semibold))
            .lineLimit(1)
            .foregroundStyle(prominent ? accent.onAccent : Palette.fg)
            .padding(.horizontal, Space.m + 2)
            .frame(minHeight: 34)
            .background(prominent
                ? (configuration.isPressed ? accent.color2 : accent.color)
                : (configuration.isPressed ? Palette.inset : Palette.panel), in: shape)
            .overlay(shape.strokeBorder(prominent ? Color.clear : Palette.line, lineWidth: 1 / scale))
            .contentShape(shape)
            .opacity(enabled ? 1 : 0.5)
    }
}

/// Home's traffic sparkline, as the desktop's Spark: download as a line in
/// the accent over a light fill, upload as a muted line, scaled to the
/// busiest second shown; a flat dashed line when there is nothing (off).
struct Sparkline: View {
    let points: [TrafficPoint]

    @Environment(\.linkerAccent) private var accent

    var body: some View {
        GeometryReader { g in
            let w = g.size.width, h = g.size.height
            if points.count < 2 {
                Path { p in
                    p.move(to: CGPoint(x: 0, y: h - 1))
                    p.addLine(to: CGPoint(x: w, y: h - 1))
                }
                .stroke(Palette.line, style: StrokeStyle(lineWidth: 1, dash: [3, 3]))
            } else {
                let peak = max(1, points.map { max($0.up, $0.down) }.max() ?? 1)
                let down = line(points.map(\.down), peak: peak, w: w, h: h)
                let up = line(points.map(\.up), peak: peak, w: w, h: h)
                ZStack {
                    area(points.map(\.down), peak: peak, w: w, h: h)
                        .fill(LinearGradient(colors: [accent.color.opacity(0.18), accent.color.opacity(0)], startPoint: .top, endPoint: .bottom))
                    up.stroke(Palette.muted.opacity(0.7), style: StrokeStyle(lineWidth: 1, lineJoin: .round))
                    down.stroke(accent.color, style: StrokeStyle(lineWidth: 1.5, lineJoin: .round))
                }
            }
        }
        .accessibilityHidden(true)
    }

    private func y(_ v: Int64, peak: Int64, h: CGFloat) -> CGFloat {
        h - 1 - (h - 2) * CGFloat(Double(v) / Double(peak))
    }

    private func line(_ values: [Int64], peak: Int64, w: CGFloat, h: CGFloat) -> Path {
        Path { p in
            let step = w / CGFloat(max(values.count - 1, 1))
            for (i, v) in values.enumerated() {
                let pt = CGPoint(x: CGFloat(i) * step, y: y(v, peak: peak, h: h))
                if i == 0 { p.move(to: pt) } else { p.addLine(to: pt) }
            }
        }
    }

    private func area(_ values: [Int64], peak: Int64, w: CGFloat, h: CGFloat) -> Path {
        var p = line(values, peak: peak, w: w, h: h)
        p.addLine(to: CGPoint(x: w, y: h))
        p.addLine(to: CGPoint(x: 0, y: h))
        p.closeSubpath()
        return p
    }
}

// MARK: Page states

/// While a page's data loads, one muted "Loading…" line; when it failed, a
/// card with the reason and Try again (ui-standard.md, Empty, loading and
/// error states). For a List row: no row background.
struct PageLoad: View {
    let error: String?
    let retry: () -> Void

    var body: some View {
        Group {
            if let error {
                VStack(alignment: .leading, spacing: Space.s) {
                    Text(Words.ui("page.loadFailed", ["reason": error]))
                        .font(.lkBody)
                        .foregroundStyle(Palette.fg)
                    Button(Words.ui("page.retry"), action: retry)
                        .buttonStyle(SecondaryButtonStyle())
                }
                .card()
                .accessibilityElement(children: .contain)
            } else {
                Text(Words.ui("page.loading"))
                    .font(.lkBody)
                    .foregroundStyle(Palette.muted)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
        }
        .listRowBackground(Color.clear)
        .listRowInsets(EdgeInsets(top: Space.s, leading: Space.l, bottom: Space.s, trailing: Space.l))
    }
}

// MARK: Toasts

/// Toasts as the desktop's: a panel card above the tab bar. Success: one
/// line with a tick, 2.5 s. Error: red title with a 3 pt bad edge and the
/// hint below, 6 s. Failed actions are toasts, not system alerts; alerts are
/// kept for confirming destruction.
private struct ToastHost: ViewModifier {
    @EnvironmentObject private var model: AppModel
    let bottom: CGFloat
    let haptics: Bool

    func body(content: Content) -> some View {
        content
            .overlay(alignment: .bottom) {
                Group {
                    if let error = model.errorMessage {
                        ToastCard(text: error, error: true)
                            .task(id: error) {
                                try? await Task.sleep(for: .seconds(6))
                                if model.errorMessage == error { model.errorMessage = nil }
                            }
                            .onTapGesture { model.errorMessage = nil }
                    } else if let notice = model.notice {
                        noticeCard(notice)
                    }
                }
                .padding(.horizontal, Space.l)
                .padding(.bottom, bottom)
                .transition(.move(edge: .bottom).combined(with: .opacity))
            }
            .animation(.snappy, value: model.notice)
            .animation(.snappy, value: model.errorMessage)
            .sensoryFeedback(.success, trigger: haptics ? model.notice : nil) { _, new in new != nil }
            .sensoryFeedback(.error, trigger: haptics ? model.errorMessage : nil) { _, new in new != nil }
    }

    /// A notice; with a button (Undo) it stays 6 s instead of 2.5 s, as the
    /// desktop's toasts with an action do.
    private func noticeCard(_ notice: String) -> some View {
        let action = model.noticeAction?.text == notice ? model.noticeAction : nil
        let seconds: Double = action == nil ? 2.5 : 6
        return ToastCard(text: notice, error: false, actionLabel: action?.label) {
            model.notice = nil
            action?.run()
        }
        .task(id: notice) {
            try? await Task.sleep(for: .seconds(seconds))
            if model.notice == notice { model.notice = nil }
        }
        .onTapGesture { model.notice = nil }
    }
}

extension View {
    /// Shows the model's notice and error as toasts. The tab view hosts
    /// them above the tab bar; a sheet hosts its own, since a sheet covers
    /// the tab view's.
    func toastHost(bottom: CGFloat = Space.l, haptics: Bool = false) -> some View {
        modifier(ToastHost(bottom: bottom, haptics: haptics))
    }
}

private struct ToastCard: View {
    let text: String
    let error: Bool
    /// A button at the end (Undo), with what it does.
    var actionLabel: String? = nil
    var onAction: @MainActor () -> Void = {}

    @Environment(\.linkerAccent) private var accent

    var body: some View {
        // An error's first line is what failed, the rest its next step.
        let lines = text.split(separator: "\n", maxSplits: 1).map(String.init)
        HStack(alignment: .firstTextBaseline, spacing: Space.s) {
            if !error {
                Image(systemName: "checkmark.circle.fill")
                    .foregroundStyle(Palette.good)
                    .accessibilityHidden(true)
            }
            VStack(alignment: .leading, spacing: 2) {
                Text(lines.first ?? text)
                    .font(.callout.weight(error ? .medium : .regular))
                    .foregroundStyle(error ? Palette.bad : Palette.fg)
                if error, lines.count > 1 {
                    Text(lines[1]).font(.lkCaption).foregroundStyle(Palette.muted)
                }
            }
            .multilineTextAlignment(.leading)
            Spacer(minLength: 0)
            if let actionLabel {
                Button(actionLabel) { onAction() }
                    .font(.callout.weight(.semibold))
                    .foregroundStyle(accent.ink)
                    .buttonStyle(.plain)
            }
        }
        .padding(.horizontal, Space.l)
        .padding(.vertical, Space.m)
        .background(Palette.panel, in: RoundedRectangle(cornerRadius: Radius.card, style: .continuous))
        .overlay(alignment: .leading) {
            if error {
                Rectangle()
                    .fill(Palette.bad)
                    .frame(width: 3)
            }
        }
        .overlay(RoundedRectangle(cornerRadius: Radius.card, style: .continuous).strokeBorder(Palette.line, lineWidth: 0.5))
        .clipShape(RoundedRectangle(cornerRadius: Radius.card, style: .continuous))
        .shadow(color: .black.opacity(0.12), radius: 16, x: 0, y: 6)
        // With a button, VoiceOver reaches it on its own.
        .accessibilityElement(children: actionLabel == nil ? .combine : .contain)
    }
}
