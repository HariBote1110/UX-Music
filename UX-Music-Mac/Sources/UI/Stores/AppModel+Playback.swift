import Foundation

/// Output-device actions of the popup next to the volume slider.
extension AppModel {
    /// The entries the popup shows now.
    var deviceEntries: [OutputDeviceList.Entry] {
        let activeID = OutputDeviceList.activeID(current: player.outputID, devices: devices.devices)
        return OutputDeviceList.entries(devices: devices.devices, hiddenIDs: settings.values.hiddenDeviceIds, activeID: activeID)
    }

    func toggleDevicePopup() {
        isDevicePopupOpen.toggle()
        if isDevicePopupOpen { Task { await devices.refresh() } }
    }

    /// Asks Go to switch the session's output. What the popup marks as current is the session's `outputId`, read back
    /// after the switch, so nothing about the choice is stored here.
    func selectOutputDevice(_ id: String) {
        isDevicePopupOpen = false
        Task { _ = await devices.select(id) }
    }

    /// 「このデバイスを非表示にする」.
    func hideOutputDevice(_ id: String) {
        let hidden = OutputDeviceList.hiding(id, in: settings.values.hiddenDeviceIds)
        settings.save("hiddenDeviceIds", .array(hidden.map { .string($0) }))
    }
}
