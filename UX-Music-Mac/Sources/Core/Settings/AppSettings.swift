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
    init(saved: [String: JSONValue]) {}

    /// The slider position (0…4) of the saved decay period; unknown values sit on the middle (7 days).
    var decaySliderIndex: Int { 0 }

    static func analysedQueuePatch(enabled: Bool, sliderIndex: Int) -> [String: JSONValue] { [:] }
}
