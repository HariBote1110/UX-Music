import Foundation
import Observation

/// Mirrors Go's saved settings (`GetSettings`). Every change is a small patch sent through
/// `SaveSettings` (Go merges it), after which the mirror is re-read from Go: Go stays the source of truth.
@MainActor
@Observable
final class SettingsStore {
    private(set) var values = AppSettings()
    private(set) var raw: [String: JSONValue] = [:]
    @ObservationIgnored private let client = CoreClient()
    @ObservationIgnored var errorReporter: (@MainActor (String) -> Void)?

    func reload() {
        guard let saved = try? client.getSettings() else { return }
        raw = saved
        values = AppSettings(saved: saved)
    }

    func save(_ patch: [String: JSONValue]) {
        do {
            try client.saveSettings(patch)
        } catch {
            errorReporter?("設定を保存できませんでした: \(error.localizedDescription)")
        }
        reload()
    }

    func save(_ key: String, _ value: JSONValue) { save([key: value]) }
}
