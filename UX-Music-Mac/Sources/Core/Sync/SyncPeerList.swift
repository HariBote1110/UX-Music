import Foundation

/// A device the contract remembers (`listDevices`), reduced to what the 端末 tab reads.
struct SyncDeviceRecord: Equatable, Sendable {
    let deviceId: String
    let displayName: String
    let roles: [String]
    let revoked: Bool
}

/// A device found on the LAN (`discoverDevices`, a `DeviceCandidate`).
struct SyncCandidateRecord: Equatable, Sendable {
    let deviceId: String
    let displayName: String
    let roles: [String]
}

/// One row of the 端末 tab: a paired sync peer, or a device found but not yet paired.
struct SyncPeerRow: Equatable, Identifiable, Sendable {
    let deviceId: String
    let displayName: String
    let isPaired: Bool
    let isOnline: Bool

    var id: String { deviceId }

    var statusText: String {
        guard isPaired else { return "未ペアリング" }
        return isOnline ? "接続中" : "オフライン"
    }

    /// Unpaired devices cannot be paired from here; the user pastes the peer's pairing URI.
    var hintText: String { isPaired ? "" : "相手の画面のペアリング URI を貼り付けてください" }
}

/// Builds the 端末 tab's rows. Paired sync peers come first, then the discovered devices that are not paired. Online
/// state is whatever `getNetworkStatus` reports as reachable.
enum SyncPeerList {
    static let syncPeerRole = "syncPeer"

    static func rows(candidates: [SyncCandidateRecord], devices: [SyncDeviceRecord], reachable: Set<String>) -> [SyncPeerRow] {
        let paired = devices.filter { $0.roles.contains(syncPeerRole) && !$0.revoked }
        var rows = paired.map { device in
            SyncPeerRow(deviceId: device.deviceId, displayName: name(device.displayName, fallback: device.deviceId),
                        isPaired: true, isOnline: reachable.contains(device.deviceId))
        }
        var seen = Set(paired.map(\.deviceId))
        for candidate in candidates where !seen.contains(candidate.deviceId) {
            seen.insert(candidate.deviceId)
            rows.append(SyncPeerRow(deviceId: candidate.deviceId, displayName: name(candidate.displayName, fallback: candidate.deviceId),
                                    isPaired: false, isOnline: false))
        }
        return rows
    }

    private static func name(_ displayName: String, fallback: String) -> String { displayName.isEmpty ? fallback : displayName }
}
