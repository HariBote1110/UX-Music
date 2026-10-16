import Foundation

/// The settings page's categories (`SECTION_IDS` / `buildSettingsSections` in the web UI). 連携 (mobile
/// pairing, UX Sync) is not in the native app yet, so it has no entry rather than a dead one.
enum SettingsSection: String, CaseIterable, Identifiable, Sendable {
    case general, playback, library, appearance, youtube, advanced

    var id: String { rawValue }
    var title: String {
        switch self {
        case .general: "一般"
        case .playback: "再生・オーディオ"
        case .library: "ライブラリ"
        case .appearance: "外観"
        case .youtube: "YouTube"
        case .advanced: "詳細"
        }
    }
}

/// One choice of a radio / checkbox group, with the explanation the web UI prints under it.
struct SettingsOption: Equatable, Sendable, Identifiable {
    let value: String
    let title: String
    let detail: String
    /// `data-feature="youtube-advanced"`: only shown once `enableYoutubeAdvancedModes` is set.
    var isAdvancedOnly = false
    var id: String { value }
}

/// A `.setting-item` of the web settings page: what the search filter reads (`textContent`).
struct SettingsItem: Equatable, Sendable, Identifiable {
    let id: String
    let section: SettingsSection
    let title: String
    var description: String?
    var options: [SettingsOption] = []
    /// Further text the item shows (control labels, the licence list), so the search finds it too.
    var extraText: [String] = []
    /// `data-feature="youtube-advanced"` on the whole group.
    var isAdvancedOnly = false

    /// Everything the item prints, as `textContent` would give it.
    var searchText: String {
        ([title, description].compactMap { $0 } + options.flatMap { [$0.title, $0.detail] } + extraText).joined(separator: " ")
    }
}

/// The wording of the web UI's settings page (`index.html` 255–720), one entry per `.setting-item`.
/// The views render from these same values, so what is searched is what is shown.
enum SettingsCatalogue {
    static let items: [SettingsItem] = [
        SettingsItem(id: "other", section: .general, title: "その他", options: [
            SettingsOption(value: "analysedQueue", title: "Analysed Queueを有効にする",
                           detail: "再生傾向を分析し、スキップされがちな曲をキューに入りにくくします。"),
            SettingsOption(value: "enableEasterEggs", title: "イースターエッグを有効にする",
                           detail: "特別なプレイリストなど、隠し機能をお楽しみいただけます。")
        ], extraText: ["スコアの有効期間:"]),
        SettingsItem(id: "gridDensity", section: .general, title: "グリッド表示密度",
                     description: "アルバム/アーティスト/プレイリストのグリッド表示のアイテムサイズを選択します。",
                     extraText: ["小", "標準", "大"]),

        SettingsItem(id: "audioDevices", section: .playback, title: "オーディオデバイス",
                     description: "再生に使用するオーディオデバイスの表示/非表示を管理します。",
                     extraText: ["表示するデバイスを管理..."]),
        SettingsItem(id: "equaliser", section: .playback, title: "グラフィックイコライザー",
                     description: "各周波数帯のゲインを細かく調整します。",
                     extraText: ["カスタム"] + EqualiserMaths.presets.map(\.name) + ["リセット"]),

        SettingsItem(id: "importMode", section: .library, title: "インポートモード",
                     description: "楽曲のインポート時のCPU使用率を選択します。", options: [
            SettingsOption(value: "balanced", title: "バランスモード (推奨)", detail: "他の作業への影響を抑えつつ、効率的にインポートします。"),
            SettingsOption(value: "performance", title: "パフォーマンスモード", detail: "CPUを最大限活用して最速でインポートします。PCが重くなる場合があります。")
        ]),
        SettingsItem(id: "cdRipMode", section: .library, title: "CDリッピングモード (Beta)",
                     description: "CD読み取りの精度と速度のバランスを設定します。", options: [
            SettingsOption(value: "paranoia", title: "高品質 (推奨)", detail: "読み取りエラーを徹底的に訂正します。時間はかかりますが最も正確です。"),
            SettingsOption(value: "burst", title: "高速 (バースト)", detail: "エラー訂正を省略して高速に読み取ります。傷の少ないディスクにおすすめです。")
        ]),

        // The web's UIテーマ (デフォルト / MusicCenter) switches the layout of the web window and has no
        // counterpart in the native window, so it is not offered here.
        SettingsItem(id: "visualiserMode", section: .appearance, title: "ビジュアライザーモード",
                     description: "再生中の曲のインジケーターのアニメーションを選択します。", options: [
            SettingsOption(value: "active", title: "アクティブ (推奨)", detail: "音声をリアルタイムで解析して描画します。CPUを少し使用します。"),
            SettingsOption(value: "static", title: "スタティック (軽量)", detail: "シンプルなアニメーションを繰り返します。CPU負荷を軽減します。")
        ]),

        SettingsItem(id: "youtubeMode", section: .youtube, title: "YouTube再生モード",
                     description: "YouTubeリンク追加時の動作を選択します。", options: [
            SettingsOption(value: "download", title: "ダウンロードモード",
                           detail: "動画をPCに保存します。オフライン再生や再生先の変更が可能です。", isAdvancedOnly: true),
            SettingsOption(value: "embed", title: "公式再生（推奨）",
                           detail: "YouTube の公式プレイヤーで再生します。再生数がカウントされ広告収益がクリエイターに入ります。イコライザー等はそのまま使えます。"),
            SettingsOption(value: "stream", title: "ストリーミングモード",
                           detail: "すぐに再生できますが、非公式な再生のため再生数は増えません。再生先の変更はできず、音と映像が同期されます。", isAdvancedOnly: true)
        ]),
        SettingsItem(id: "youtubeQuality", section: .youtube, title: "ダウンロード品質",
                     description: "ダウンロードモード選択時の品質を設定します。", options: [
            SettingsOption(value: "full", title: "最高品質", detail: "映像と音声をダウンロードします。(MP4)"),
            SettingsOption(value: "audio_only", title: "音声のみ (省データ)", detail: "音声のみをダウンロードし、通信量と保存容量を節約します。(M4A)")
        ], isAdvancedOnly: true),

        SettingsItem(id: "licences", section: .advanced, title: "ライセンス情報",
                     extraText: LicenceList.sections.flatMap { section in
                         [section.title] + section.entries.flatMap { [$0.name, $0.licence, $0.note] }
                     }.filter { !$0.isEmpty }),
        SettingsItem(id: "diagnostics", section: .advanced, title: "診断",
                     description: "開発ビルドでは pprof 診断サーバーが有効な場合があります（詳細はログを参照）。")
    ]

    /// The items of one category; the advanced-only ones appear when `showsAdvancedYouTube`.
    static func items(in section: SettingsSection, showsAdvancedYouTube: Bool) -> [SettingsItem] {
        items.filter { $0.section == section && (showsAdvancedYouTube || !$0.isAdvancedOnly) }
    }

    /// The options of an item that are shown (the advanced ones need `showsAdvancedYouTube`).
    static func visibleOptions(of item: SettingsItem, showsAdvancedYouTube: Bool) -> [SettingsOption] {
        item.options.filter { showsAdvancedYouTube || !$0.isAdvancedOnly }
    }
}

/// The search box of the settings page (`applyFilter` in `settings-page.ts`).
enum SettingsSearch {
    /// Case-insensitive substring match on the item's whole text; a blank query matches everything.
    static func matches(_ query: String, item: SettingsItem) -> Bool {
        let needle = query.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return needle.isEmpty || item.searchText.lowercased().contains(needle)
    }

    /// The categories with at least one matching item (the others are dimmed in the list).
    static func sectionsWithMatch(for query: String, showsAdvancedYouTube: Bool) -> Set<SettingsSection> {
        Set(SettingsSection.allCases.filter { section in
            SettingsCatalogue.items(in: section, showsAdvancedYouTube: showsAdvancedYouTube).contains { matches(query, item: $0) }
        })
    }
}
