import Foundation

/// The plain values of the settings page, read from Go's saved settings (`GetSettings`) with the web
/// UI's defaults (`populateSettingsFields`). Writes go back as small patches (`SaveSettings` merges).
struct AppSettings: Equatable, Sendable {
    static let decayDays = [1, 3, 7, 14, 30]
    static let decayLabels = ["1日", "3日", "7日", "2週間", "1ヶ月"]

    var analysedQueueEnabled = false
    var analysedQueueDecayDays = 7
    var enableEasterEggs = true
    var importMode = "balanced"
    var cdRipMode = "paranoia"
    var visualizerMode = "active"
    var youtubePlaybackMode = "embed"
    var youtubeDownloadQuality = "full"
    var enableYoutubeAdvancedModes = false
    var gridDensity = GridDensity.standard
    var hiddenDeviceIds: [String] = []
    var audioOutputId = "default"

    init() {}

    init(saved: [String: JSONValue]) {
        func string(_ key: String) -> String? {
            if case .string(let value)? = saved[key], !value.isEmpty { return value }
            return nil
        }
        if case .object(let queue)? = saved["analysedQueue"] {
            if case .bool(let enabled)? = queue["enabled"] { analysedQueueEnabled = enabled }
            if case .number(let days)? = queue["decayDays"], days > 0 { analysedQueueDecayDays = Int(days) }
        }
        // `settings.enableEasterEggs !== false`: only an explicit false turns it off.
        if case .bool(false)? = saved["enableEasterEggs"] { enableEasterEggs = false }
        importMode = string("importMode") ?? importMode
        cdRipMode = string("cdRipMode") ?? cdRipMode
        visualizerMode = string("visualizerMode") ?? visualizerMode
        youtubePlaybackMode = string("youtubePlaybackMode") ?? youtubePlaybackMode
        youtubeDownloadQuality = string("youtubeDownloadQuality") ?? youtubeDownloadQuality
        if case .bool(true)? = saved["enableYoutubeAdvancedModes"] { enableYoutubeAdvancedModes = true }
        gridDensity = GridDensity(storedValue: string("gridDensity") ?? "")
        if case .array(let ids)? = saved["hiddenDeviceIds"] {
            hiddenDeviceIds = ids.compactMap { if case .string(let id) = $0 { id } else { nil } }
        }
        audioOutputId = string("audioOutputId") ?? audioOutputId
    }

    /// The slider position (0…4) of the saved decay period; unknown values sit on the middle (7 days).
    var decaySliderIndex: Int { Self.decayDays.firstIndex(of: analysedQueueDecayDays) ?? 2 }

    /// `analysedQueue` is saved as a whole object (Go merges per top-level key), so both fields go along.
    static func analysedQueuePatch(enabled: Bool, sliderIndex: Int) -> [String: JSONValue] {
        let days = decayDays[min(decayDays.count - 1, max(0, sliderIndex))]
        return ["analysedQueue": .object(["enabled": .bool(enabled), "decayDays": .number(Double(days))])]
    }
}
