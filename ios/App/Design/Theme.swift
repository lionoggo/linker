import SwiftUI
import UIKit

// The design tokens of the desktop app (web/src/index.css, web/src/theme.ts,
// docs/appearance.md), for SwiftUI: black, white and neutral greys with one
// low-saturation accent colour. Every colour has a light and a dark value
// and follows the system appearance (or Settings > Appearance).
// docs/ios-design.md maps each desktop token to these.

/// A colour as the desktop writes it: red, green and blue from 0 to 255.
struct RGB: Equatable {
    var r: Double
    var g: Double
    var b: Double

    init(_ r: Double, _ g: Double, _ b: Double) {
        self.r = r
        self.g = g
        self.b = b
    }

    var uiColor: UIColor { UIColor(red: r / 255, green: g / 255, blue: b / 255, alpha: 1) }
}

extension Color {
    /// A colour with a value for light mode and one for dark mode.
    init(light: RGB, dark: RGB) {
        self.init(uiColor: UIColor { traits in
            traits.userInterfaceStyle == .dark ? dark.uiColor : light.uiColor
        })
    }
}

/// The neutral base, as the desktop's CSS variables (--bg, --panel, ...).
enum Palette {
    /// The page behind cards and lists (--bg).
    static let bg = Color(light: RGB(246, 246, 247), dark: RGB(10, 10, 11))
    /// Cards, list rows, sheets (--panel).
    static let panel = Color(light: RGB(255, 255, 255), dark: RGB(22, 22, 24))
    /// A recessed surface: the segmented control's track, idle chips (--sidebar).
    static let inset = Color(light: RGB(239, 239, 241), dark: RGB(15, 15, 17))
    /// Hairlines and card borders (--line).
    static let line = Color(light: RGB(226, 226, 230), dark: RGB(40, 40, 44))
    /// Text (--fg).
    static let fg = Color(light: RGB(18, 18, 20), dark: RGB(236, 236, 238))
    /// Secondary text (--muted).
    static let muted = Color(light: RGB(113, 113, 122), dark: RGB(142, 142, 150))
    /// A neutral highlight, used at low opacity (--soft).
    static let soft = Color(light: RGB(161, 161, 170), dark: RGB(90, 90, 98))
    /// Fast, connected, working (--good).
    static let good = Color(light: RGB(92, 150, 112), dark: RGB(132, 186, 150))
    /// Slower, expiring, on a backup (--warn).
    static let warn = Color(light: RGB(190, 146, 80), dark: RGB(218, 182, 118))
    /// Down, failed, an error (--bad).
    static let bad = Color(light: RGB(192, 98, 88), dark: RGB(222, 136, 124))
}

/// The accent colour, chosen in Linker's settings (status.accent) and shared
/// with the desktop app and the LAN web page. Values from web/src/index.css.
enum AccentChoice: String, CaseIterable, Identifiable {
    case mist, sage, mint, clay, mono

    var id: String { rawValue }

    private var tones: (light: RGB, dark: RGB, light2: RGB, dark2: RGB)? {
        switch self {
        case .mist: return (RGB(95, 115, 134), RGB(152, 174, 198), RGB(78, 94, 110), RGB(178, 196, 216))
        case .sage: return (RGB(94, 118, 101), RGB(150, 182, 158), RGB(77, 97, 83), RGB(176, 204, 182))
        case .mint: return (RGB(83, 119, 116), RGB(142, 186, 180), RGB(69, 98, 96), RGB(170, 206, 200))
        case .clay: return (RGB(138, 105, 88), RGB(212, 170, 148), RGB(113, 86, 72), RGB(226, 192, 174))
        case .mono: return nil // the text colour
        }
    }

    /// The accent (--accent): primary buttons, the current item, links.
    var color: Color {
        guard let t = tones else { return Palette.fg }
        return Color(light: t.light, dark: t.dark)
    }

    /// The second tone (--accent2): darker in light mode, lighter in dark.
    var color2: Color {
        guard let t = tones else { return Palette.fg }
        return Color(light: t.light2, dark: t.dark2)
    }

    /// Text on an accent tint, such as a badge (--accent-ink): accent2 in
    /// light mode, where the accent falls short of 4.5:1 on a tint; the
    /// accent itself in dark mode.
    var ink: Color {
        guard let t = tones else { return Palette.fg }
        return Color(light: t.light2, dark: t.dark)
    }

    /// Text and icons on a solid accent fill: the page colour, as the
    /// desktop's primary button (text-bg). White on a dark-mode accent
    /// would be too faint.
    var onAccent: Color { Palette.bg }

    /// The light-mode tone in both modes, for fills iOS draws white text on
    /// (swipe actions).
    var solid: Color {
        guard let t = tones else { return Color(light: RGB(18, 18, 20), dark: RGB(18, 18, 20)) }
        return Color(uiColor: t.light.uiColor)
    }

    /// "Mist blue", in the person's language.
    var name: String { Words.ui("set.accent.\(rawValue)") }
}

private struct AccentKey: EnvironmentKey {
    static let defaultValue = AccentChoice.mist
}

extension EnvironmentValues {
    /// The accent colour in use (set once, at the top of ContentView).
    var linkerAccent: AccentChoice {
        get { self[AccentKey.self] }
        set { self[AccentKey.self] = newValue }
    }
}

/// Light, dark or the system's choice, kept on this phone as the desktop
/// keeps it per window (Settings > Appearance).
enum ThemeChoice: String, CaseIterable, Identifiable {
    case system, light, dark

    var id: String { rawValue }
    static let key = "linker.theme"

    var colorScheme: ColorScheme? {
        switch self {
        case .system: return nil
        case .light: return .light
        case .dark: return .dark
        }
    }

    var name: String { Words.ui("set.theme.\(rawValue)") }
}

/// Spacing, on a 4-point grid as the desktop's Tailwind scale.
enum Space {
    static let xxs: CGFloat = 2
    static let xs: CGFloat = 4
    static let s: CGFloat = 8
    static let m: CGFloat = 12
    static let l: CGFloat = 16
    static let xl: CGFloat = 20
    static let xxl: CGFloat = 28
}

/// Corner radii: cards are rounded-2xl on the desktop, controls rounded-lg,
/// small badges rounded-md.
enum Radius {
    static let card: CGFloat = 16
    static let control: CGFloat = 10
    static let badge: CGFloat = 6
}

/// The type scale. Text styles, so Dynamic Type works; figures that change
/// (speeds, latency) use monospaced digits as the desktop's font-mono
/// tabular-nums, so they do not jitter.
extension Font {
    /// The connection state on Home.
    static let lkTitle = Font.title2.weight(.semibold)
    /// A card's main value: the line in use.
    static let lkHeadline = Font.headline
    /// Rows: a line, a request, a subscription.
    static let lkBody = Font.subheadline
    static let lkBodyEmphasis = Font.subheadline.weight(.medium)
    /// Secondary lines under a row.
    static let lkCaption = Font.caption
    /// Section and card labels (the desktop's .label: small, semibold).
    static let lkLabel = Font.footnote.weight(.semibold)
    /// Badges and chips.
    static let lkBadge = Font.caption2.weight(.medium)

    /// A figure in a text style, in SF Mono as the desktop shows numbers.
    static func lkNumber(_ style: Font.TextStyle, weight: Font.Weight = .regular) -> Font {
        Font.system(style, design: .monospaced).weight(weight)
    }
}

/// Latency in the desktop's colours and steps (web/src/components/ui.tsx
/// latencyTone): good under 200 ms, warn under 500, bad above.
func latencyColor(_ ms: Int) -> Color {
    switch ms {
    case ..<200: return Palette.good
    case ..<500: return Palette.warn
    default: return Palette.bad
    }
}
