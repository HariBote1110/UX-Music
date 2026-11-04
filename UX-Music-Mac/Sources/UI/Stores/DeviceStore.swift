import Foundation
import Observation

/// The audio outputs Go lists (`listOutputs`). The app shows them in Go's order and asks Go to switch.
@MainActor
@Observable
final class DeviceStore {
    private(set) var devices: [OutputDevice] = []
    @ObservationIgnored var errorReporter: (@MainActor (String) -> Void)?
    /// `listOutputs`; set when the core has started.
    @ObservationIgnored var listOutputs: @MainActor () async throws -> [OutputDevice] = { [] }
    /// `setPlaybackOutput` with the output id Go listed.
    @ObservationIgnored var setOutput: @MainActor (String) async throws -> Void = { _ in }

    func refresh() async {
        do {
            devices = try await listOutputs()
        } catch {
            errorReporter?("オーディオデバイスの一覧を取得できませんでした: \(error.localizedDescription)")
        }
    }

    /// Asks Go to switch the output (the caller then remembers the choice). 「システムデフォルト」 is the output Go marks as default.
    func select(_ id: String) async -> Bool {
        let target = id == OutputDeviceList.systemDefaultID ? (devices.first(where: \.isDefault)?.id ?? id) : id
        do {
            try await setOutput(target)
            await refresh()
            return true
        } catch {
            errorReporter?("出力デバイスを切り替えられませんでした: \(error.localizedDescription)")
            return false
        }
    }
}
