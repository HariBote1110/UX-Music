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
    /// The session's current `outputId`; choosing it again sends nothing.
    @ObservationIgnored var currentOutputID: @MainActor () -> String? = { nil }

    func refresh() async {
        do {
            devices = try await listOutputs()
        } catch {
            errorReporter?("オーディオデバイスの一覧を取得できませんでした: \(error.localizedDescription)")
        }
    }

    /// Asks Go to switch the session's output to the id Go listed (Go persists the choice). Choosing the current
    /// output sends nothing. With no list there is no id to send, so the list is fetched first and an empty list
    /// does nothing.
    func select(_ id: String) async -> Bool {
        if currentOutputID() == id { return true }
        if devices.isEmpty { await refresh() }
        guard !devices.isEmpty else { return false }
        do {
            try await setOutput(id)
            await refresh()
            return true
        } catch {
            errorReporter?("出力デバイスを切り替えられませんでした: \(error.localizedDescription)")
            return false
        }
    }
}
