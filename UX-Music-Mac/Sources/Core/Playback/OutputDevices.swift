import Foundation

/// One entry of Go's `AudioListDevices` (`pkg/audio.Device`).
struct OutputDevice: Codable, Equatable, Sendable, Identifiable {
    let id: String
    let name: String
    let isDefault: Bool
    let maxChannels: Int
}

/// What the output-device popup and the settings page show, decided from Go's device list, the saved
/// `hiddenDeviceIds` and the saved `audioOutputId` (`updateAudioDevices` in `ui-manager.ts`).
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
        []
    }

    /// The device to mark as the current one. The web UI marks the saved `audioOutputId`; the native
    /// app checks it against the device Go reports (`AudioGetCurrentDevice`), because Go does not
    /// restore a saved choice at launch and would otherwise be marked wrongly.
    static func activeID(saved: String?, currentName: String, devices: [OutputDevice]) -> String {
        ""
    }

    /// Right-click hide: the web UI appends the id to the saved list.
    static func hiding(_ id: String, in hiddenIDs: [String]) -> [String] { hiddenIDs }

    struct ManagementRow: Equatable, Sendable, Identifiable {
        let id: String
        let title: String
        let isVisible: Bool
    }

    /// The settings page's checkbox list: every device, checked when it is not hidden. A device
    /// without a name reads `スピーカー N` (1-based position).
    static func managementRows(devices: [OutputDevice], hiddenIDs: [String]) -> [ManagementRow] { [] }

    /// The new saved list after (un)checking one device in the settings list: the unchecked devices
    /// among those listed (`toggleAudioDevicesList`).
    static func hiddenIDs(settingVisible visible: Bool, id: String, devices: [OutputDevice], currentHidden: [String]) -> [String] {
        currentHidden
    }
}
