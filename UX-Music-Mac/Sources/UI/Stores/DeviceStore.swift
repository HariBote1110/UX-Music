import Foundation
import Observation

/// The audio output devices Go lists (`AudioListDevices`) and the one it is using.
@MainActor
@Observable
final class DeviceStore {
    private(set) var devices: [OutputDevice] = []
    /// `AudioGetCurrentDevice`: the device name Go outputs to, empty until a choice was made.
    private(set) var currentName = ""
    @ObservationIgnored private let client = CoreClient()
    @ObservationIgnored var errorReporter: (@MainActor (String) -> Void)?

    func refresh() async {
        do {
            devices = try await client.audioListDevices()
            currentName = (try? client.audioGetCurrentDevice()) ?? ""
        } catch {
            errorReporter?("オーディオデバイスの一覧を取得できませんでした: \(error.localizedDescription)")
        }
    }

    /// Switches Go's output (it reopens the stream and resumes playback), then the caller saves `audioOutputId`.
    func select(_ id: String) async -> Bool {
        do {
            try await client.audioSetDevice(id)
            await refresh()
            return true
        } catch {
            errorReporter?("出力デバイスを切り替えられませんでした: \(error.localizedDescription)")
            return false
        }
    }
}
