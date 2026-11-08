import Foundation
import Testing
@testable import UX_Music

struct SettingsCatalogueTests {
    @Test func theCategoriesAreTheWebOnesWithTheIntegrationPageBeforeAdvanced() {
        #expect(SettingsSection.allCases.map(\.title) == ["一般", "再生・オーディオ", "ライブラリ", "外観", "連携", "詳細"])
    }

    @Test func everyCategoryHasItemsAndTheWebHeadings() {
        func titles(_ section: SettingsSection) -> [String] { SettingsCatalogue.items(in: section).map(\.title) }
        #expect(titles(.general) == ["その他", "グリッド表示密度"])
        #expect(titles(.playback) == ["オーディオデバイス", "グラフィックイコライザー"])
        #expect(titles(.library) == ["CDリッピングモード (Beta)"]) // インポートモード has no effect in Go, so it is gone
        #expect(titles(.appearance) == ["ビジュアライザーモード"]) // UIテーマ (MusicCenter layout) is a web-layout switch
        #expect(titles(.integration) == ["モバイルアプリ連携（QR）", "UX Sync"])
        #expect(titles(.advanced) == ["ライセンス情報", "診断"])
    }

    @Test func youTubeStreamAndDownloadChoicesAreNotOffered() {
        let everything = SettingsCatalogue.items.flatMap { [$0.title, $0.description ?? ""] + $0.options.flatMap { [$0.value, $0.title] } }
        #expect(!SettingsCatalogue.items.contains { $0.id == "youtubeMode" || $0.id == "youtubeQuality" })
        #expect(!everything.contains { $0.contains("ダウンロード") || $0.contains("ストリーミング") })
    }

    @Test func theIntegrationItemsCarryTheWebWordingAndAreSearchable() {
        let items = SettingsCatalogue.items(in: .integration)
        #expect(items[0].description?.contains("Pair with QR code") == true)
        #expect(items[1].description == "端末検出、ペアリング、同期状態を専用画面で管理します。")
        #expect(items[1].extraText.contains("UX Sync設定を開く"))
        #expect(SettingsSearch.sectionsWithMatch(for: "Pair with QR") == [.integration])
        #expect(SettingsSearch.sectionsWithMatch(for: "ペアリング") == [.integration])
    }

    @Test func radioGroupsCarryTheWebWording() {
        let library = SettingsCatalogue.items(in: .library)
        #expect(library[0].options.map(\.value) == ["balanced", "performance"])
        #expect(library[0].options[0].title == "バランスモード (推奨)")
        #expect(library[0].options.map(\.value) == ["secure", "burst"])
        #expect(library[1].options[1].title == "高速 (バースト)")
        let visualiser = SettingsCatalogue.items(in: .appearance)[0]
        #expect(visualiser.options.map(\.value) == ["active", "static"])
        #expect(visualiser.options[0].title == "アクティブ (推奨)")
    }

    @Test func aBlankQueryMatchesEverythingAndMatchingIsCaseInsensitiveOnTheWholeText() {
        let general = SettingsCatalogue.items(in: .general)
        #expect(general.allSatisfy { SettingsSearch.matches("", item: $0) })
        #expect(general.allSatisfy { SettingsSearch.matches("   ", item: $0) })
        #expect(SettingsSearch.matches("  ANALYSED ", item: general[0]))
        #expect(SettingsSearch.matches("スキップ", item: general[0])) // inside an option's explanation
        #expect(!SettingsSearch.matches("スキップ", item: general[1]))
    }

    @Test func theSearchFindsTheSectionsHoldingTheText() {
        #expect(SettingsSearch.sectionsWithMatch(for: "") == Set(SettingsSection.allCases))
        #expect(SettingsSearch.sectionsWithMatch(for: "ビジュアライザー") == [.appearance])
        #expect(SettingsSearch.sectionsWithMatch(for: "cd").contains(.library))
        #expect(SettingsSearch.sectionsWithMatch(for: "go-simplejson") == [.advanced]) // the licence list is searchable
        #expect(SettingsSearch.sectionsWithMatch(for: "zzzz-not-there").isEmpty)
    }
}

struct AppSettingsTests {
    @Test func theContractValuesReachTheSettingsPage() {
        let contract = ContractSettings(revision: "1", analysedQueueEnabled: true, defaultVolume: 0.5, cdRipMode: "burst",
                                        discFormat: .alac, discBitrateKbps: nil, hiddenOutputIds: ["2", "5"])
        let settings = AppSettings(contract: contract, display: DisplayPreferences(defaults: makeIsolatedDefaults()))
        #expect(settings.analysedQueueEnabled == true)
        #expect(settings.cdRipMode == "burst")
        #expect(settings.hiddenDeviceIds == ["2", "5"])
    }

    @Test func anEmptyContractGivesTheWebDefaults() {
        let contract = ContractSettings(revision: "0", analysedQueueEnabled: false, defaultVolume: 1, cdRipMode: "secure",
                                        discFormat: .flac, discBitrateKbps: nil, hiddenOutputIds: [])
        let settings = AppSettings(contract: contract, display: DisplayPreferences(defaults: makeIsolatedDefaults()))
        #expect(settings.analysedQueueEnabled == false)
        #expect(settings.cdRipMode == "secure")
        #expect(settings.visualiserMode == "active")
        #expect(settings.enableEasterEggs == true)
        #expect(settings.gridDensity == .standard)
        #expect(settings.hiddenDeviceIds.isEmpty)
    }

    @Test func theAnalysedQueueHasNoDecaySliderAnyMore() {
        let general = SettingsCatalogue.items(in: .general)[0]
        #expect(!general.extraText.contains("スコアの有効期間:"))
        #expect(general.options.map(\.value) == ["analysedQueue", "enableEasterEggs"])
    }
}
