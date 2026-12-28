import SwiftUI
import UIKit
import XCTest
@testable import Linker

/// Renders every screen with fixture data at iPhone 16 size (393 × 852 pt,
/// the simulator's scale), light and dark, and writes PNGs: the design is
/// checked by looking at them (ios/README.md, Screenshots). No UI
/// automation: each screen is hosted in a window and drawn.
///
/// The PNGs go to $SCREENSHOTS_DIR (xcodebuild passes
/// TEST_RUNNER_SCREENSHOTS_DIR), else to a temporary folder, and are also
/// attached to the test result.
@MainActor
final class Screenshots: XCTestCase {
    private let size = CGSize(width: 393, height: 852)
    /// The narrowest iPhone (SE).
    private let small = CGSize(width: 375, height: 667)

    private var outDir: URL {
        let env = ProcessInfo.processInfo.environment["SCREENSHOTS_DIR"]
        let url = env.map { URL(fileURLWithPath: $0, isDirectory: true) }
            ?? FileManager.default.temporaryDirectory.appendingPathComponent("linker-screenshots", isDirectory: true)
        try? FileManager.default.createDirectory(at: url, withIntermediateDirectories: true)
        return url
    }

    private enum Fixture {
        case connected, untested, off, alert, noLines, direct, global, switched, noAuto, longNames
    }

    private func model(_ f: Fixture, tab: AppTab = .home) -> AppModel {
        let m = AppModel()
        switch f {
        case .connected:
            m.useFixture(status: Fixtures.status(running: true), traffic: Fixtures.traffic(running: true), delays: Fixtures.delays,
                         regions: Fixtures.regions, nodes: Fixtures.nodes, subscriptions: Fixtures.subscriptions, requests: Fixtures.requests,
                         sites: Fixtures.sites, rules: Fixtures.rules, modules: [], usage: Fixtures.usage,
                         usageSeries: Fixtures.usageSeries, tab: tab)
        case .untested:
            m.useFixture(status: Fixtures.status(running: true), traffic: Fixtures.traffic(running: true), regions: Fixtures.regions,
                         nodes: Fixtures.nodes, tab: tab)
        case .direct:
            m.useFixture(status: Fixtures.status(running: true, mode: "direct"), traffic: Fixtures.traffic(running: true),
                         delays: Fixtures.delays, regions: Fixtures.regions, nodes: Fixtures.nodes, tab: tab)
        // Wide speeds too: the narrowest phone must still fit them.
        case .global:
            m.useFixture(status: Fixtures.switched(mode: "global"), traffic: Fixtures.traffic(running: true, up: 12_400_000, down: 118_600_000),
                         delays: Fixtures.delays, regions: Fixtures.regions, nodes: Fixtures.nodes, tab: tab)
        case .switched:
            m.useFixture(status: Fixtures.switched(), traffic: Fixtures.traffic(running: true, up: 12_400_000, down: 118_600_000),
                         delays: Fixtures.delays, regions: Fixtures.regions, nodes: Fixtures.nodes, tab: tab)
        case .off:
            m.useFixture(status: Fixtures.status(running: false), traffic: Fixtures.traffic(running: false), delays: Fixtures.delays,
                         regions: Fixtures.regions, nodes: Fixtures.nodes, tab: tab)
        case .alert:
            m.useFixture(status: Fixtures.status(running: false, error: "listen tcp 127.0.0.1:17890: bind: address already in use"),
                         traffic: Fixtures.traffic(running: false), delays: Fixtures.delays, regions: Fixtures.regions, nodes: Fixtures.nodes, tab: tab)
        case .noAuto:
            m.useFixture(status: Fixtures.status(running: true, auto: false), traffic: Fixtures.traffic(running: true), delays: Fixtures.delays,
                         regions: Fixtures.regions, nodes: Fixtures.nodes, tab: tab)
        case .longNames:
            m.useFixture(status: Fixtures.status(running: true, auto: false, lines: Fixtures.longLines), traffic: Fixtures.traffic(running: true),
                         delays: Fixtures.delaysFor(Fixtures.longLines), tab: tab)
        case .noLines:
            m.useFixture(status: Fixtures.noLines, traffic: Fixtures.traffic(running: false), tab: tab)
        }
        return m
    }

    /// The AI assistant's state: settings only (the setup card), or a chat
    /// with a pending or an applied card.
    private func chat(ready: Bool, applied: Bool = false) -> AssistantChat {
        let c = AssistantChat()
        c.useFixture(info: Fixtures.assistantInfo(ready: ready), events: ready ? Fixtures.assistantChat(applied: applied) : [])
        return c
    }

    /// Draws content in a window of the screen's size and writes name-light.png
    /// and name-dark.png.
    private func shoot<V: View>(_ name: String, guide: String = "done", size: CGSize? = nil, _ content: @escaping (AppModel) -> V, model makeModel: @escaping () -> AppModel) async throws {
        UserDefaults.standard.set(guide, forKey: OnboardingView.key)
        UserDefaults.standard.set(ThemeChoice.system.rawValue, forKey: ThemeChoice.key)
        for dark in [false, true] {
            let m = makeModel()
            let root = content(m)
                .environmentObject(m)
                .environment(\.linkerAccent, m.accent)
                .tint(m.accent.color)
            let host = UIHostingController(rootView: root)
            guard let scene = UIApplication.shared.connectedScenes.compactMap({ $0 as? UIWindowScene }).first else {
                throw XCTSkip("no window scene")
            }
            let window = UIWindow(windowScene: scene)
            window.frame = CGRect(origin: .zero, size: size ?? self.size)
            window.overrideUserInterfaceStyle = dark ? .dark : .light
            window.rootViewController = host
            window.makeKeyAndVisible()
            if size == small {
                // The SE's status bar, not this simulator's Dynamic Island.
                host.additionalSafeAreaInsets.top = 20 - window.safeAreaInsets.top
            }
            // Layout, onAppear and first animations.
            try await Task.sleep(for: .milliseconds(900))
            let image = UIGraphicsImageRenderer(bounds: window.bounds).image { _ in
                window.drawHierarchy(in: window.bounds, afterScreenUpdates: true)
            }
            window.isHidden = true
            let file = "\(name)-\(dark ? "dark" : "light").png"
            if let data = image.pngData() {
                try data.write(to: outDir.appendingPathComponent(file))
                let a = XCTAttachment(data: data, uniformTypeIdentifier: "public.png")
                a.name = file
                a.lifetime = .keepAlways
                add(a)
            }
        }
    }

    func testScreens() async throws {
        try await shoot("01-home-connected", { _ in ContentView() }, model: { self.model(.connected) })
        try await shoot("02-home-untested", { _ in ContentView() }, model: { self.model(.untested) })
        try await shoot("03-home-off", { _ in ContentView() }, model: { self.model(.off) })
        try await shoot("04-home-alert", { _ in ContentView() }, model: { self.model(.alert) })
        try await shoot("05-home-direct", { _ in ContentView() }, model: { self.model(.direct) })
        try await shoot("06-home-no-lines", guide: "", { _ in ContentView() }, model: { self.model(.noLines) })
        try await shoot("07-lines", { _ in ContentView() }, model: { self.model(.connected, tab: .lines) })
        try await shoot("07-lines-add-auto", { _ in ContentView() }, model: { self.model(.noAuto, tab: .lines) })
        try await shoot("08-sites", { _ in ContentView() }, model: { self.model(.connected, tab: .sites) })
        try await shoot("09-settings", { _ in ContentView() }, model: { self.model(.connected, tab: .settings) })
        try await shoot("10-subscriptions", { _ in NavigationStack { SubscriptionsView() } }, model: { self.model(.connected) })
        try await shoot("11-requests", { _ in NavigationStack { RequestsView() } }, model: { self.model(.connected) })
        try await shoot("12-policy-groups", { _ in NavigationStack { PolicyGroupsView() } }, model: { self.model(.connected) })
        try await shoot("13-group", { _ in NavigationStack { GroupView(name: "Auto") } }, model: { self.model(.connected) })
        try await shoot("14-rules", { _ in NavigationStack { RulesView() } }, model: { self.model(.connected) })
        try await shoot("18-data-usage", { _ in NavigationStack { DataUsageView() } }, model: { self.model(.connected) })
        // Long names that differ only at the end (V2EX #346): whole in the
        // lists; Home's card cuts the middle.
        try await shoot("21-long-names-home", { _ in ContentView() }, model: { self.model(.longNames) })
        try await shoot("22-long-names-lines", { _ in ContentView() }, model: { self.model(.longNames, tab: .lines) })
        UserDefaults.standard.set("card", forKey: "linker.loc.view")
        try await shoot("23-long-names-cards", { _ in ContentView() }, model: { self.model(.longNames, tab: .lines) })
        UserDefaults.standard.removeObject(forKey: "linker.loc.view")
        try await shoot("24-long-names-group", { _ in NavigationStack { GroupView(name: "Proxy") } }, model: { self.model(.longNames) })
        // The README hero's Chinese phones (scripts/readme-hero.py).
        Words.useLanguage("zh-Hans")
        try await shoot("31-zh-home-connected", { _ in ContentView() }, model: { self.model(.connected) })
        try await shoot("32-zh-data-usage", { _ in NavigationStack { DataUsageView() } }, model: { self.model(.connected) })
        // Text must fit in both languages, on the SE and on a normal phone.
        for (lang, tag) in [(nil, "en"), ("zh-Hans", "zh")] as [(String?, String)] {
            Words.useLanguage(lang)
            try await shoot("41-se-home-rule-\(tag)", size: small, { _ in ContentView() }, model: { self.model(.switched) })
            try await shoot("42-se-home-global-\(tag)", size: small, { _ in ContentView() }, model: { self.model(.global) })
            try await shoot("43-se-home-direct-\(tag)", size: small, { _ in ContentView() }, model: { self.model(.direct) })
            try await shoot("44-se-home-off-\(tag)", size: small, { _ in ContentView() }, model: { self.model(.off) })
            try await shoot("45-se-group-switched-\(tag)", size: small, { _ in NavigationStack { GroupView(name: "Auto") } }, model: { self.model(.switched) })
            try await shoot("46-home-rule-\(tag)", { _ in ContentView() }, model: { self.model(.switched) })
            try await shoot("47-home-global-\(tag)", { _ in ContentView() }, model: { self.model(.global) })
            try await shoot("48-home-direct-\(tag)", { _ in ContentView() }, model: { self.model(.direct) })
            try await shoot("49-group-switched-\(tag)", { _ in NavigationStack { GroupView(name: "Auto") } }, model: { self.model(.switched) })
        }
        Words.useLanguage(nil)
        try await shoot("15-add-subscription", { _ in AddSubscriptionView() }, model: { self.model(.connected) })
        try await shoot("16-add-lines", { _ in PasteLinesView() }, model: { self.model(.connected) })
        try await shoot("17-scan-qr", { _ in ScanQRView { _ in } }, model: { self.model(.connected) })
        try await shoot("18-assistant-setup", { _ in NavigationStack { AssistantView(chat: self.chat(ready: false)) } }, model: { self.model(.connected) })
        try await shoot("19-assistant-chat", { _ in NavigationStack { AssistantView(chat: self.chat(ready: true)) } }, model: { self.model(.connected) })
        try await shoot("20-assistant-applied", { _ in NavigationStack { AssistantView(chat: self.chat(ready: true, applied: true)) } }, model: { self.model(.connected) })
    }
}
