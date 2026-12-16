import AppIntents
import SwiftUI
import WidgetKit

@main
struct LinkerWidgets: WidgetBundle {
    var body: some Widget {
        StatusWidget()
        if #available(iOSApplicationExtension 18.0, *) {
            LinkerControl()
        }
    }
}

// MARK: State

struct StatusEntry: TimelineEntry {
    var date: Date
    var on: Bool
    var line: String?
    var mode: String?
}

/// The VPN's state from the system; the line and mode as the app last wrote
/// them.
func currentEntry() async -> StatusEntry {
    let saved = WidgetState.read()
    return StatusEntry(date: .now, on: await TunnelSwitch.isOn(), line: saved?.line, mode: saved?.mode)
}

struct StatusProvider: TimelineProvider {
    func placeholder(in context: Context) -> StatusEntry {
        StatusEntry(date: .now, on: true, line: "Auto", mode: "rule")
    }

    func getSnapshot(in context: Context, completion: @escaping (StatusEntry) -> Void) {
        if context.isPreview {
            completion(placeholder(in: context))
            return
        }
        Task { completion(await currentEntry()) }
    }

    func getTimeline(in context: Context, completion: @escaping (Timeline<StatusEntry>) -> Void) {
        // The app and the toggle reload the timeline when something changes;
        // this only catches changes made elsewhere (Settings > VPN).
        Task {
            let entry = await currentEntry()
            completion(Timeline(entries: [entry], policy: .after(.now.addingTimeInterval(15 * 60))))
        }
    }
}

// MARK: Toggle

/// The widget's and the control's switch. Runs in the widget extension and
/// starts the tunnel directly; the app picks the change up when it opens.
struct SetLinkerOnIntent: SetValueIntent {
    static var title: LocalizedStringResource = "Turn Linker On or Off"
    static var isDiscoverable = false

    @Parameter(title: "On")
    var value: Bool

    init() {}

    init(_ on: Bool) {
        value = on
    }

    func perform() async throws -> some IntentResult {
        // Read the state again whatever happens: a widget shows no error,
        // so a switch that could not turn Linker on snaps back to off.
        defer {
            WidgetCenter.shared.reloadAllTimelines()
            if #available(iOSApplicationExtension 18.0, *) {
                ControlCenter.shared.reloadAllControls()
            }
        }
        try await TunnelSwitch.set(value)
        if var saved = WidgetState.read() {
            saved.on = value
            saved.write()
        }
        return .result()
    }
}

// MARK: Home screen widget

struct StatusWidget: Widget {
    var body: some WidgetConfiguration {
        StaticConfiguration(kind: "dev.linker.ios.status", provider: StatusProvider()) { entry in
            StatusView(entry: entry)
                .containerBackground(.fill.tertiary, for: .widget)
        }
        .configurationDisplayName("Linker")
        .description("Whether Linker is on, and its line. Tap the switch to turn it on or off.")
        .supportedFamilies([.systemSmall, .systemMedium])
    }
}

struct StatusView: View {
    @Environment(\.widgetFamily) private var family
    let entry: StatusEntry

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack {
                Image(systemName: entry.on ? "checkmark.shield.fill" : "shield.slash")
                    .font(.title2)
                    .foregroundStyle(entry.on ? Color.green : Color.secondary)
                Spacer()
                Toggle(isOn: entry.on, intent: SetLinkerOnIntent(!entry.on)) {
                    EmptyView()
                }
                .labelsHidden()
            }
            Spacer(minLength: 0)
            Text(entry.on ? LocalizedStringKey("Connected") : LocalizedStringKey("Not connected"))
                .font(.headline)
            Text(entry.line ?? String(localized: "No line chosen"))
                .font(.caption)
                .foregroundStyle(.secondary)
                .lineLimit(1)
            if family != .systemSmall, let mode = entry.mode {
                Text(modeName(mode))
                    .font(.caption2)
                    .foregroundStyle(.secondary)
            }
        }
    }
}

func modeName(_ mode: String) -> String {
    switch mode {
    case "global": return String(localized: "Global")
    case "direct": return String(localized: "Direct")
    default: return String(localized: "Rule")
    }
}

// MARK: Control Center (iOS 18)

@available(iOSApplicationExtension 18.0, *)
struct LinkerControl: ControlWidget {
    var body: some ControlWidgetConfiguration {
        StaticControlConfiguration(kind: "dev.linker.ios.control", provider: ControlState()) { on in
            ControlWidgetToggle("Linker", isOn: on, action: SetLinkerOnIntent()) { on in
                Label(on ? (WidgetState.read()?.line ?? String(localized: "Connected")) : String(localized: "Not connected"),
                      systemImage: on ? "checkmark.shield.fill" : "shield.slash")
            }
        }
        .displayName("Linker")
        .description("Turns Linker on or off.")
    }
}

@available(iOSApplicationExtension 18.0, *)
struct ControlState: ControlValueProvider {
    var previewValue: Bool { false }

    func currentValue() async throws -> Bool {
        await TunnelSwitch.isOn()
    }
}
