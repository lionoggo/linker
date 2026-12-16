import Foundation

/// What the widgets and the Control Center control show: written by the app
/// whenever it changes, read by the widget extension (which runs no Linker
/// of its own). widget.json in the shared directory, mode 0600.
struct WidgetState: Codable, Equatable {
    /// Linker was on when the app last looked. On a device the widgets ask
    /// the system for the VPN's own state; this is for the Simulator.
    var on: Bool
    /// The line Home shows ("Auto" for a url-test group); nil when none.
    var line: String?
    /// rule, global or direct.
    var mode: String?

    static var file: URL { Shared.directory.appendingPathComponent("widget.json") }

    static func read() -> WidgetState? {
        guard let data = try? Data(contentsOf: file) else { return nil }
        return try? JSONDecoder().decode(WidgetState.self, from: data)
    }

    func write() {
        guard let data = try? JSONEncoder().encode(self) else { return }
        try? data.write(to: Self.file, options: .atomic)
        try? FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: Self.file.path)
    }
}
