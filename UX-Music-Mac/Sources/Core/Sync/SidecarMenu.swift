import Foundation

/// An entry of `ListPairedRemoteDevices`.
struct PairedRemoteDevice: Codable, Equatable, Sendable, Identifiable {
    var deviceId: String
    var displayName: String
    var lastSeenAt: String
    var online: Bool
    var id: String { deviceId }
}

enum SidecarAction: Equatable, Sendable {
    case openFullscreen
    /// An empty id clears the target.
    case setTarget(String)
}

/// One row of the artwork's context menu.
struct SidecarMenuItem: Equatable, Sendable {
    var label: String
    var checked = false
    var enabled = true
    var action: SidecarAction?
    var submenu: [SidecarMenuItem]?
}

/// `buildSidecarMenuItems` of `sidecar.ts`: 「このMacでフルスクリーン」 first, then (with paired devices) the
/// 「サイドカーに表示」 submenu. Offline devices are listed but disabled; choosing the current target again clears it.
enum SidecarMenu {
    private static let maxDeviceIDLength = 16

    static func items(devices: [PairedRemoteDevice], currentTarget: String) -> [SidecarMenuItem] {
        var items = [SidecarMenuItem(label: "このMacでフルスクリーン", action: .openFullscreen)]
        guard !devices.isEmpty else { return items }
        let deviceItems = devices.map { device -> SidecarMenuItem in
            let isCurrent = !currentTarget.isEmpty && currentTarget == device.deviceId
            return SidecarMenuItem(label: label(for: device) + (device.online ? "" : " (未接続)"), checked: isCurrent,
                                   enabled: device.online, action: .setTarget(isCurrent ? "" : device.deviceId))
        }
        items.append(SidecarMenuItem(label: "サイドカーに表示", submenu: deviceItems))
        return items
    }

    /// The name, or (without one) the id shortened for the menu.
    static func label(for device: PairedRemoteDevice) -> String {
        let name = device.displayName.trimmingCharacters(in: .whitespacesAndNewlines)
        return name.isEmpty ? truncateDeviceID(device.deviceId) : name
    }

    static func truncateDeviceID(_ id: String) -> String {
        id.count <= maxDeviceIDLength ? id : String(id.prefix(maxDeviceIDLength - 1)) + "…"
    }
}
