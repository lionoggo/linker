import SwiftUI

@main
struct LinkerApp: App {
    @StateObject private var model = AppModel()
    @Environment(\.scenePhase) private var scenePhase

    /// Hosting the screenshot tests (ios/Screenshots): no Linker is
    /// opened; the tests render screens from fixture data.
    private static let testing = ProcessInfo.processInfo.environment["XCTestConfigurationFilePath"] != nil

    var body: some Scene {
        WindowGroup {
            ContentView()
                .environmentObject(model)
                .onChange(of: scenePhase) { _, phase in
                    if !Self.testing { model.setActive(phase == .active) }
                }
                .onAppear { if !Self.testing { model.setActive(true) } }
        }
    }
}
