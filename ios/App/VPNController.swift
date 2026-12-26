import Foundation
import Linkerkit
import NetworkExtension

/// Linkerkit's Host: starts and stops the Packet Tunnel for the daemon.
/// Linkerkit calls it from a background thread (inside Manager.call), so it
/// may block while the system answers.
final class VPNController: NSObject, LinkerkitHostProtocol {
    func startVPN() throws {
        let manager = try loadOrCreate()
        try manager.connection.startVPNTunnel()
    }

    func stopVPN() throws {
        try load()?.connection.stopVPNTunnel()
    }

    /// The network for network policies and SUBNET rules; not known yet
    /// (needs Location access for the Wi-Fi name; v0.2).
    func networkJSON() -> String { "" }

    // MARK: Secrets (the Keychain; Keychain.swift)

    func secretGet(_ name: String?) -> String { Keychain.get(name ?? "") }

    func secretSet(_ name: String?, value: String?) throws { try Keychain.set(name ?? "", value ?? "") }

    func secretDelete(_ name: String?) throws { try Keychain.delete(name ?? "") }

    // MARK: VPN configuration

    private func load() throws -> NETunnelProviderManager? {
        let managers: [NETunnelProviderManager] = try blocking { done in
            NETunnelProviderManager.loadAllFromPreferences { managers, error in done(managers ?? [], error) }
        }
        return managers.first {
            ($0.protocolConfiguration as? NETunnelProviderProtocol)?.providerBundleIdentifier == Shared.tunnelBundleID
        }
    }

    /// The saved VPN configuration, created (the system asks the person to
    /// allow it) the first time.
    private func loadOrCreate() throws -> NETunnelProviderManager {
        if let manager = try load() {
            if !manager.isEnabled {
                manager.isEnabled = true
                try save(manager)
            }
            return manager
        }
        let proto = NETunnelProviderProtocol()
        proto.providerBundleIdentifier = Shared.tunnelBundleID
        proto.serverAddress = "Linker"
        let manager = NETunnelProviderManager()
        manager.protocolConfiguration = proto
        manager.localizedDescription = "Linker"
        manager.isEnabled = true
        try save(manager)
        return manager
    }

    private func save(_ manager: NETunnelProviderManager) throws {
        let _: Void = try blocking { done in manager.saveToPreferences { done((), $0) } }
        // A configuration must be loaded again after saving before it starts.
        let _: Void = try blocking { done in manager.loadFromPreferences { done((), $0) } }
    }

    private func blocking<T>(_ body: (@escaping (T, Error?) -> Void) -> Void) throws -> T {
        let done = DispatchSemaphore(value: 0)
        var value: T?
        var failure: Error?
        body { v, e in
            value = v
            failure = e
            done.signal()
        }
        done.wait()
        if let failure { throw failure }
        return value!
    }
}
