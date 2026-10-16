import Foundation

/// Output-device actions of the popup next to the volume slider.
extension AppModel {
    /// The entries the popup shows now.
    var deviceEntries: [OutputDeviceList.Entry] {
        let activeID = OutputDeviceList.activeID(saved: settings.values.audioOutputId, currentName: devices.currentName, devices: devices.devices)
        return OutputDeviceList.entries(devices: devices.devices, hiddenIDs: settings.values.hiddenDeviceIds, activeID: activeID)
    }

    func toggleDevicePopup() {
        isDevicePopupOpen.toggle()
        if isDevicePopupOpen { Task { await devices.refresh() } }
    }

    /// Switches Go's output and remembers it as `audioOutputId`, like `setAudioOutput` in `player.ts`.
    func selectOutputDevice(_ id: String) {
        isDevicePopupOpen = false
        Task { if await devices.select(id) { settings.save("audioOutputId", .string(id)) } }
    }

    /// 「このデバイスを非表示にする」.
    func hideOutputDevice(_ id: String) {
        let hidden = OutputDeviceList.hiding(id, in: settings.values.hiddenDeviceIds)
        settings.save("hiddenDeviceIds", .array(hidden.map { .string($0) }))
    }
}
