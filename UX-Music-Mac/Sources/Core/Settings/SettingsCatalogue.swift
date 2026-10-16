import Foundation

/// The settings page's categories (`SECTION_IDS` / `buildSettingsSections` in the web UI). 連携 (mobile
/// pairing, UX Sync) is not in the native app yet, so it has no entry rather than a dead one.
enum SettingsSection: String, CaseIterable, Identifiable, Sendable {
    case general, playback, library, appearance, youtube, advanced

    var id: String { rawValue }
    var title: String { "" }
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

    var searchText: String { "" }
}

enum SettingsCatalogue {
    static let items: [SettingsItem] = []

    /// The items of one category; the advanced-only ones appear when `showsAdvancedYouTube`.
    static func items(in section: SettingsSection, showsAdvancedYouTube: Bool) -> [SettingsItem] { [] }
}

/// The search box of the settings page (`applyFilter` in `settings-page.ts`).
enum SettingsSearch {
    /// Case-insensitive substring match on the item's whole text; a blank query matches everything.
    static func matches(_ query: String, item: SettingsItem) -> Bool { false }

    /// The categories with at least one matching item (the others are dimmed in the list).
    static func sectionsWithMatch(for query: String, showsAdvancedYouTube: Bool) -> Set<SettingsSection> { [] }
}
