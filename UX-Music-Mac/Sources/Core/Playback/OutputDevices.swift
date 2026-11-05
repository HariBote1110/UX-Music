import Foundation

/// One output of Go's `listOutputs`.
struct OutputDevice: Codable, Equatable, Sendable, Identifiable {
    let id: String
    let name: String
    let isDefault: Bool
    let maxChannels: Int
}

/// What the output-device popup and the settings page show, decided from Go's device list, the saved
/// `hiddenDeviceIds` and the session's own output (`updateAudioDevices` in `ui-manager.ts`).
enum OutputDeviceList {
    static let systemDefaultID = "default"

    struct Entry: Equatable, Sendable, Identifiable {
        let id: String
        let title: String
        let isActive: Bool
        /// Only real devices can be hidden (right-click 「このデバイスを非表示にする」).
        let canHide: Bool
    }

    /// 「システムデフォルト」 first, then the visible devices (the OS default marked with ★).
    static func entries(devices: [OutputDevice], hiddenIDs: [String], activeID: String) -> [Entry] {
        let defaultEntry = Entry(id: systemDefaultID, title: "システムデフォルト", isActive: activeID == systemDefaultID, canHide: false)
        let visible = devices.filter { !hiddenIDs.contains($0.id) }.map { device in
            Entry(id: device.id, title: device.isDefault ? "\(device.name) ★" : device.name, isActive: device.id == activeID, canHide: true)
        }
        return [defaultEntry] + visible
    }

    /// The device to mark as the current one: the session's `outputId` while Go lists it, else 「システムデフォルト」.
    static func activeID(current: String?, devices: [OutputDevice]) -> String {
        guard let current, !current.isEmpty, current != systemDefaultID, devices.contains(where: { $0.id == current }) else { return systemDefaultID }
        return current
    }

    /// Right-click hide: the web UI appends the id to the saved list.
    static func hiding(_ id: String, in hiddenIDs: [String]) -> [String] {
        hiddenIDs.contains(id) ? hiddenIDs : hiddenIDs + [id]
    }

    struct ManagementRow: Equatable, Sendable, Identifiable {
        let id: String
        let title: String
        let isVisible: Bool
    }

    /// The settings page's checkbox list: every device, checked when it is not hidden. A device
    /// without a name reads `スピーカー N` (1-based position).
    static func managementRows(devices: [OutputDevice], hiddenIDs: [String]) -> [ManagementRow] {
        devices.enumerated().map { index, device in
            ManagementRow(id: device.id, title: device.name.isEmpty ? "スピーカー \(index + 1)" : device.name, isVisible: !hiddenIDs.contains(device.id))
        }
    }

    /// The new saved list after (un)checking one device in the settings list: the unchecked devices
    /// among those listed (`toggleAudioDevicesList`).
    static func hiddenIDs(settingVisible visible: Bool, id: String, devices: [OutputDevice], currentHidden: [String]) -> [String] {
        devices.map(\.id).filter { $0 == id ? !visible : currentHidden.contains($0) }
    }
}
