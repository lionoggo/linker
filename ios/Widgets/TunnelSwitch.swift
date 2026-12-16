import Foundation
import NetworkExtension

/// Turns the Packet Tunnel on and off from the widget extension, without the
/// app: the tunnel starts from tunnel.json, which the app wrote. The VPN
/// configuration must exist already, so Linker has to have been turned on
/// once in the app (where iOS asks to allow it).
enum TunnelSwitch {
    struct NotSetUp: LocalizedError {
        var errorDescription: String? {
            String(localized: "Open Linker and turn it on once first: iOS asks there to allow its VPN.")
        }
    }

    struct Simulator: LocalizedError {
        var errorDescription: String? {
            String(localized: "The Simulator runs no VPN: turn Linker on in the app.")
        }
    }

    /// Whether the VPN is on or getting there. In the Simulator, which runs
    /// no Network Extensions, what the app last wrote.
    static func isOn() async -> Bool {
        #if targetEnvironment(simulator)
        return WidgetState.read()?.on ?? false
        #else
        guard let manager = try? await manager() else { return false }
        switch manager.connection.status {
        case .connected, .connecting, .reasserting: return true
        default: return false
        }
        #endif
    }

    static func set(_ on: Bool) async throws {
        #if targetEnvironment(simulator)
        throw Simulator()
        #else
        guard let manager = try await manager() else { throw NotSetUp() }
        if on {
            if !manager.isEnabled {
                manager.isEnabled = true
                try await manager.saveToPreferences()
                try await manager.loadFromPreferences()
            }
            try manager.connection.startVPNTunnel()
        } else {
            manager.connection.stopVPNTunnel()
        }
        #endif
    }

    private static func manager() async throws -> NETunnelProviderManager? {
        let all = try await NETunnelProviderManager.loadAllFromPreferences()
        return all.first {
            ($0.protocolConfiguration as? NETunnelProviderProtocol)?.providerBundleIdentifier == Shared.tunnelBundleID
        }
    }
}
