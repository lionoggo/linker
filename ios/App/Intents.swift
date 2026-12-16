import AppIntents
import Foundation

// Shortcuts actions (App Intents): turn Linker on or off, switch the mode,
// choose a line. They are what the desktop's linker:// links do
// (docs/links.md: mode, select) plus on and off, and run without opening
// the app. Each says what changed in the desktop's words.

/// Runs an API call off the main thread on the app's one Linker, then
/// tells the widgets what changed (the app may not be open to do it).
private func linker<T>(_ work: @escaping (LinkerClient) throws -> T) async throws -> T {
    try await Task.detached {
        let client = try LinkerClient.shared()
        let result = try work(client)
        if let status = try? client.get("/v1/status", as: Status.self) {
            WidgetState(status: status).publish()
        }
        return result
    }.value
}

struct TurnOnIntent: AppIntent {
    static var title: LocalizedStringResource = "Turn On Linker"
    static var description = IntentDescription("Connects through Linker. The first time, iOS asks to allow the VPN configuration.")

    func perform() async throws -> some IntentResult & ProvidesDialog {
        let text = try await linker { client -> String in
            if try client.get("/v1/status", as: Status.self).running { return Words.ui("onb.turnedOn") }
            return try client.post("/v1/core/start", Empty()).text
        }
        return .result(dialog: IntentDialog(stringLiteral: text))
    }
}

struct TurnOffIntent: AppIntent {
    static var title: LocalizedStringResource = "Turn Off Linker"
    static var description = IntentDescription("Disconnects Linker.")

    func perform() async throws -> some IntentResult & ProvidesDialog {
        let text = try await linker { client -> String in
            let on = try client.get("/v1/status", as: Status.self).running
            if !on { return String(localized: "Linker is off") }
            return try client.post("/v1/core/stop", Empty()).text
        }
        return .result(dialog: IntentDialog(stringLiteral: text))
    }
}

/// On when off, off when on: for a single button (Action button, widget).
struct ToggleLinkerIntent: AppIntent {
    static var title: LocalizedStringResource = "Turn Linker On or Off"
    static var description = IntentDescription("Turns Linker on when it is off, and off when it is on.")

    func perform() async throws -> some IntentResult & ProvidesDialog {
        let text = try await linker { client -> String in
            let on = try client.get("/v1/status", as: Status.self).running
            return try client.post(on ? "/v1/core/stop" : "/v1/core/start", Empty()).text
        }
        return .result(dialog: IntentDialog(stringLiteral: text))
    }
}

enum LinkerMode: String, AppEnum {
    case rule, global, direct

    static var typeDisplayRepresentation: TypeDisplayRepresentation = "Mode"
    static var caseDisplayRepresentations: [LinkerMode: DisplayRepresentation] = [
        .rule: "Rule",
        .global: "Global",
        .direct: "Direct",
    ]
}

/// linker://mode/rule|global|direct
struct SetModeIntent: AppIntent {
    static var title: LocalizedStringResource = "Set Linker Mode"
    static var description = IntentDescription("Rule follows your rules; Global sends everything through the chosen line; Direct sends nothing through it.")

    @Parameter(title: "Mode")
    var mode: LinkerMode

    static var parameterSummary: some ParameterSummary {
        Summary("Set Linker mode to \(\.$mode)")
    }

    func perform() async throws -> some IntentResult & ProvidesDialog {
        let mode = self.mode.rawValue
        let text = try await linker { client in
            try client.post("/v1/mode", ModeRequest(mode: mode)).text
        }
        return .result(dialog: IntentDialog(stringLiteral: text))
    }
}

/// The lines of the main group (the first group picked by hand), for the
/// Choose Line action's list. Plain names, not an AppEntity: the system did
/// not register a line entity at run time ("not a registered AppEntity
/// identifier"), and a name is also what a saved shortcut keeps.
struct LineOptions: DynamicOptionsProvider {
    func results() async throws -> [String] {
        let status = try await linker { client in try client.get("/v1/status", as: Status.self) }
        return status.groups?.first { $0.type == "select" }?.members ?? []
    }
}

/// The groups picked by hand, for the optional Group.
struct GroupOptions: DynamicOptionsProvider {
    func results() async throws -> [String] {
        let status = try await linker { client in try client.get("/v1/status", as: Status.self) }
        return (status.groups ?? []).filter { $0.type == "select" }.map(\.name)
    }
}

/// linker://select?group=…&member=…
struct SelectLineIntent: AppIntent {
    static var title: LocalizedStringResource = "Choose Linker Line"
    static var description = IntentDescription("Chooses the line a group uses.")

    @Parameter(title: "Line", optionsProvider: LineOptions())
    var line: String

    /// The main group when empty.
    @Parameter(title: "Group", optionsProvider: GroupOptions())
    var group: String?

    static var parameterSummary: some ParameterSummary {
        Summary("Choose \(\.$line)") {
            \.$group
        }
    }

    func perform() async throws -> some IntentResult & ProvidesDialog {
        let member = line
        let named = group
        let text = try await linker { client -> String in
            var target = named ?? ""
            if target.isEmpty {
                let status = try client.get("/v1/status", as: Status.self)
                target = status.groups?.first { $0.type == "select" }?.name ?? ""
            }
            return try client.post("/v1/groups/select", SelectRequest(group: target, member: member)).text
        }
        return .result(dialog: IntentDialog(stringLiteral: text))
    }
}

/// Ready-made shortcuts: in Spotlight and Siri without setting anything up.
struct LinkerShortcuts: AppShortcutsProvider {
    static var appShortcuts: [AppShortcut] {
        AppShortcut(intent: TurnOnIntent(), phrases: ["Turn on \(.applicationName)", "Connect \(.applicationName)"], shortTitle: "Turn On", systemImageName: "power")
        AppShortcut(intent: TurnOffIntent(), phrases: ["Turn off \(.applicationName)", "Disconnect \(.applicationName)"], shortTitle: "Turn Off", systemImageName: "poweroff")
        AppShortcut(intent: SetModeIntent(), phrases: ["Set \(.applicationName) mode", "Switch \(.applicationName) to \(\.$mode)"], shortTitle: "Set Mode", systemImageName: "arrow.triangle.branch")
        AppShortcut(intent: SelectLineIntent(), phrases: ["Choose \(.applicationName) line"], shortTitle: "Choose Line", systemImageName: "globe")
    }
}
