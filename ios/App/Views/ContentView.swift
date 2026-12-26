import SwiftUI

/// The tab bar: the desktop's main pages, Home, Lines, Sites and Settings
/// (docs/design/ui-standard.md §5.2; Requests and the other Advanced pages
/// are rows in Settings), in the accent colour Linker keeps.
struct ContentView: View {
    @EnvironmentObject private var model: AppModel
    @AppStorage(ThemeChoice.key) private var theme = ThemeChoice.system.rawValue

    var body: some View {
        let accent = model.accent
        TabView(selection: $model.tab) {
            HomeView()
                .tabItem { Label(Words.ui("nav.home"), systemImage: "house") }
                .tag(AppTab.home)
            LinesView()
                .tabItem { Label(Words.ui("nav.locations"), systemImage: "globe") }
                .tag(AppTab.lines)
            NavigationStack { SitesView() }
                .tabItem { Label(Words.ui("nav.sites"), systemImage: "signpost.right.and.left") }
                .tag(AppTab.sites)
            SettingsView()
                .tabItem { Label(Words.ui("nav.settings"), systemImage: "gearshape") }
                // Subscriptions that need a look (a row in Settings).
                .badge(model.subscriptionTroubles)
                .tag(AppTab.settings)
        }
        // Above the tab bar, clear of every page's navigation bar buttons.
        .toastHost(bottom: tabBarClearance + Space.s, haptics: true)
        .environment(\.linkerAccent, accent)
        .tint(accent.color)
        .preferredColorScheme(ThemeChoice(rawValue: theme)?.colorScheme)
    }
}

/// Bytes per second, e.g. "1.3 MB/s".
func formatSpeed(_ bps: Int64) -> String {
    formatBytes(bps) + "/s"
}

/// Bytes, e.g. "1.3 MB"; "0 bytes" rather than the formatter's "Zero KB".
func formatBytes(_ n: Int64) -> String {
    byteFormatter.string(fromByteCount: n)
}

private let byteFormatter: ByteCountFormatter = {
    let f = ByteCountFormatter()
    f.countStyle = .binary
    f.allowsNonnumericFormatting = false
    return f
}()

/// Room below scrolling content for the floating tab bar (iOS 26), so the
/// last rows can be scrolled clear of it.
let tabBarClearance: CGFloat = 72
