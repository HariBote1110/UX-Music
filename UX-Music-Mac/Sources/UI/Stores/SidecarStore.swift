import Foundation
import Observation

/// The sidecar choices of the now-playing artwork's context menu: the paired devices and the current target,
/// read from Go. They are refreshed when the pointer reaches the artwork, so the menu a right-click opens is current.
@MainActor
@Observable
final class SidecarStore {
    private(set) var devices: [PairedRemoteDevice] = []
    private(set) var target = ""
    @ObservationIgnored private let client = CoreClient()
    @ObservationIgnored var errorReporter: (@MainActor (String) -> Void)?

    var items: [SidecarMenuItem] { SidecarMenu.items(devices: devices, currentTarget: target) }

    func refresh() async {
        async let listed = try? client.listPairedRemoteDevices()
        async let current = try? client.getSidecarTargetDevice()
        if let listed = await listed { devices = listed }
        if let current = await current { target = current }
    }

    func setTarget(_ deviceID: String) async {
        do {
            try await client.setSidecarTargetDevice(deviceID)
            target = deviceID
        } catch {
            errorReporter?("サイドカー先デバイスを設定できませんでした: \(error.localizedDescription)")
        }
        await refresh()
    }
}
