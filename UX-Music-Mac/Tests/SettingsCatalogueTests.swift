import Foundation
import Testing
@testable import UX_Music

struct SettingsCatalogueTests {
    @Test func theCategoriesAreTheWebOnesWithoutTheDeferredIntegrationPage() {
        #expect(SettingsSection.allCases.map(\.title) == ["一般", "再生・オーディオ", "ライブラリ", "外観", "YouTube", "詳細"])
    }

    @Test func everyCategoryHasItemsAndTheWebHeadings() {
        func titles(_ section: SettingsSection) -> [String] { SettingsCatalogue.items(in: section, showsAdvancedYouTube: false).map(\.title) }
        #expect(titles(.general) == ["その他", "グリッド表示密度"])
        #expect(titles(.playback) == ["オーディオデバイス", "グラフィックイコライザー"])
        #expect(titles(.library) == ["インポートモード", "CDリッピングモード (Beta)"])
        #expect(titles(.appearance) == ["ビジュアライザーモード"]) // UIテーマ (MusicCenter layout) is a web-layout switch
        #expect(titles(.youtube) == ["YouTube再生モード"])
        #expect(titles(.advanced) == ["ライセンス情報", "診断"])
    }

    @Test func downloadQualityAppearsOnlyWithTheAdvancedYouTubeModes() {
        let plain = SettingsCatalogue.items(in: .youtube, showsAdvancedYouTube: false)
        #expect(plain.map(\.title) == ["YouTube再生モード"])
        #expect(plain[0].options.filter { !$0.isAdvancedOnly }.map(\.value) == ["embed"])
        let advanced = SettingsCatalogue.items(in: .youtube, showsAdvancedYouTube: true)
        #expect(advanced.map(\.title) == ["YouTube再生モード", "ダウンロード品質"])
        #expect(advanced[0].options.map(\.value) == ["download", "embed", "stream"])
        #expect(advanced[1].options.map(\.value) == ["full", "audio_only"])
    }

    @Test func radioGroupsCarryTheWebWording() {
        let library = SettingsCatalogue.items(in: .library, showsAdvancedYouTube: false)
        #expect(library[0].options.map(\.value) == ["balanced", "performance"])
        #expect(library[0].options[0].title == "バランスモード (推奨)")
        #expect(library[1].options.map(\.value) == ["paranoia", "burst"])
        #expect(library[1].options[1].title == "高速 (バースト)")
        let visualiser = SettingsCatalogue.items(in: .appearance, showsAdvancedYouTube: false)[0]
        #expect(visualiser.options.map(\.value) == ["active", "static"])
        #expect(visualiser.options[0].title == "アクティブ (推奨)")
    }

    @Test func aBlankQueryMatchesEverythingAndMatchingIsCaseInsensitiveOnTheWholeText() {
        let general = SettingsCatalogue.items(in: .general, showsAdvancedYouTube: false)
        #expect(general.allSatisfy { SettingsSearch.matches("", item: $0) })
        #expect(general.allSatisfy { SettingsSearch.matches("   ", item: $0) })
        #expect(SettingsSearch.matches("  ANALYSED ", item: general[0]))
        #expect(SettingsSearch.matches("スキップ", item: general[0])) // inside an option's explanation
        #expect(!SettingsSearch.matches("スキップ", item: general[1]))
    }

    @Test func theSearchFindsTheSectionsHoldingTheText() {
        #expect(SettingsSearch.sectionsWithMatch(for: "", showsAdvancedYouTube: false) == Set(SettingsSection.allCases))
        #expect(SettingsSearch.sectionsWithMatch(for: "ビジュアライザー", showsAdvancedYouTube: false) == [.appearance])
        #expect(SettingsSearch.sectionsWithMatch(for: "cd", showsAdvancedYouTube: false).contains(.library))
        #expect(SettingsSearch.sectionsWithMatch(for: "go-simplejson", showsAdvancedYouTube: false) == [.advanced]) // the licence list is searchable
        #expect(SettingsSearch.sectionsWithMatch(for: "zzzz-not-there", showsAdvancedYouTube: false).isEmpty)
    }
}

struct AppSettingsTests {
    @Test func emptySettingsGiveTheWebDefaults() {
        let settings = AppSettings(saved: [:])
        #expect(settings.analysedQueueEnabled == false)
        #expect(settings.analysedQueueDecayDays == 7)
        #expect(settings.enableEasterEggs == true)
        #expect(settings.importMode == "balanced")
        #expect(settings.cdRipMode == "paranoia")
        #expect(settings.visualizerMode == "active")
        #expect(settings.youtubePlaybackMode == "embed")
        #expect(settings.youtubeDownloadQuality == "full")
        #expect(settings.enableYoutubeAdvancedModes == false)
        #expect(settings.gridDensity == .standard)
        #expect(settings.hiddenDeviceIds.isEmpty)
        #expect(settings.audioOutputId == "default")
    }

    @Test func savedValuesAreRead() {
        let saved: [String: JSONValue] = [
            "analysedQueue": .object(["enabled": .bool(true), "decayDays": .number(30)]),
            "enableEasterEggs": .bool(false), "importMode": .string("performance"), "cdRipMode": .string("burst"),
            "visualizerMode": .string("static"), "youtubePlaybackMode": .string("stream"), "youtubeDownloadQuality": .string("audio_only"),
            "enableYoutubeAdvancedModes": .bool(true), "gridDensity": .string("large"),
            "hiddenDeviceIds": .array([.string("2"), .string("5")]), "audioOutputId": .string("2")
        ]
        let settings = AppSettings(saved: saved)
        #expect(settings.analysedQueueEnabled == true)
        #expect(settings.analysedQueueDecayDays == 30)
        #expect(settings.enableEasterEggs == false)
        #expect(settings.importMode == "performance")
        #expect(settings.cdRipMode == "burst")
        #expect(settings.visualizerMode == "static")
        #expect(settings.youtubePlaybackMode == "stream")
        #expect(settings.youtubeDownloadQuality == "audio_only")
        #expect(settings.enableYoutubeAdvancedModes == true)
        #expect(settings.gridDensity == .large)
        #expect(settings.hiddenDeviceIds == ["2", "5"])
        #expect(settings.audioOutputId == "2")
    }

    @Test func unknownValuesFallBackLikeTheWebDoes() {
        let settings = AppSettings(saved: ["gridDensity": .string("huge"), "analysedQueue": .object(["decayDays": .number(5)]), "enableEasterEggs": .string("x")])
        #expect(settings.gridDensity == .standard)
        #expect(settings.analysedQueueDecayDays == 5)
        #expect(settings.decaySliderIndex == 2) // not on the slider -> the middle position, as the web does
        #expect(settings.enableEasterEggs == true) // only an explicit false turns it off
    }

    @Test func theDecaySliderMapsToDays() {
        #expect(AppSettings.decayDays == [1, 3, 7, 14, 30])
        #expect(AppSettings.decayLabels == ["1日", "3日", "7日", "2週間", "1ヶ月"])
        var settings = AppSettings()
        settings.analysedQueueDecayDays = 14
        #expect(settings.decaySliderIndex == 3)
    }

    @Test func theAnalysedQueuePatchCarriesBothKeysBecauseSaveSettingsReplacesTheObject() {
        let patch = AppSettings.analysedQueuePatch(enabled: true, sliderIndex: 4)
        #expect(patch == ["analysedQueue": .object(["enabled": .bool(true), "decayDays": .number(30)])])
        #expect(AppSettings.analysedQueuePatch(enabled: false, sliderIndex: 0) == ["analysedQueue": .object(["enabled": .bool(false), "decayDays": .number(1)])])
        #expect(AppSettings.analysedQueuePatch(enabled: true, sliderIndex: 99) == ["analysedQueue": .object(["enabled": .bool(true), "decayDays": .number(30)])]) // clamped
    }
}
