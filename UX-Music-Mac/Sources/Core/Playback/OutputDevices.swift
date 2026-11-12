import Foundation

/// The kinds of output Go lists (`Output.kind`).
enum OutputKind: String, Codable, Equatable, Sendable {
    /// Follows the system default output; its id is `hostAudio`.
    case hostAudio
    /// One physical output device on this Mac; its id is `hostDevice/<name>`.
    case hostDevice
    /// An attached receiver engine; its id is `receiver/<id>`.
    case receiver
}

/// One output of Go's `listOutputs`.
struct OutputDevice: Codable, Equatable, Sendable, Identifiable {
    let id: String
    let name: String
    let isDefault: Bool
    let maxChannels: Int
    let kind: OutputKind
}

/// What the output-device popup and the settings page show, decided from Go's device list, the saved
/// `hiddenDeviceIds` and the session's own output (`updateAudioDevices` in `ui-manager.ts`).
enum OutputDeviceList {
    /// The id of the 「システムデフォルト」 entry: Go's `hostAudio` output, which follows the system default.
    static let systemDefaultID = "hostAudio"

    struct Entry: Equatable, Sendable, Identifiable {
        let id: String
        let title: String
        let isActive: Bool
        /// Only real devices can be hidden (right-click 「このデバイスを非表示にする」).
        let canHide: Bool
    }

    /// 「システムデフォルト」 first, then the physical devices, then receivers, minus the hidden ones. Only the
    /// physical devices and receivers can be hidden; a physical device that is the OS default is marked with ★.
    static func entries(devices: [OutputDevice], hiddenIDs: [String], activeID: String) -> [Entry] {
        let defaultEntry = Entry(id: systemDefaultID, title: "システムデフォルト", isActive: activeID == systemDefaultID, canHide: false)
        let physical = devices.filter { $0.kind == .hostDevice }
        let receivers = devices.filter { $0.kind == .receiver }
        let visible = (physical + receivers).filter { !hiddenIDs.contains($0.id) }.map { device in
            Entry(id: device.id, title: device.isDefault ? "\(device.name) ★" : device.name, isActive: device.id == activeID, canHide: true)
        }
        return [defaultEntry] + visible
    }

    /// The entry to mark as current: the session's `outputId` while Go lists it, else 「システムデフォルト」.
    static func activeID(current: String?, devices: [OutputDevice]) -> String {
        guard let current, current != systemDefaultID, devices.contains(where: { $0.id == current }) else { return systemDefaultID }
        return current
    }

    /// Right-click hide: the web UI appends the id to the saved list. 「システムデフォルト」 is never hidden.
    static func hiding(_ id: String, in hiddenIDs: [String]) -> [String] {
        guard id != systemDefaultID else { return hiddenIDs }
        return hiddenIDs.contains(id) ? hiddenIDs : hiddenIDs + [id]
    }

    struct ManagementRow: Equatable, Sendable, Identifiable {
        let id: String
        let title: String
        let isVisible: Bool
    }

    /// The settings page's checkbox list: every physical device and receiver, checked when it is not hidden (the
    /// system default is not listed). A device without a name reads `スピーカー N` (1-based position in this list).
    static func managementRows(devices: [OutputDevice], hiddenIDs: [String]) -> [ManagementRow] {
        devices.filter { $0.kind != .hostAudio }.enumerated().map { index, device in
            ManagementRow(id: device.id, title: device.name.isEmpty ? "スピーカー \(index + 1)" : device.name, isVisible: !hiddenIDs.contains(device.id))
        }
    }

    /// The new saved list after (un)checking one device in the settings list: the unchecked devices
    /// among those listed (`toggleAudioDevicesList`). 「システムデフォルト」 never enters the list.
    static func hiddenIDs(settingVisible visible: Bool, id: String, devices: [OutputDevice], currentHidden: [String]) -> [String] {
        devices.map(\.id).filter { $0 != systemDefaultID && ($0 == id ? !visible : currentHidden.contains($0)) }
    }
}
