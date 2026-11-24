#if DEBUG
import AppKit
import Foundation

/// Debug-only launch arguments for visual verification without mouse input:
/// `--debug-screen songs|albums|album-detail|artists|artist-detail|playlists|playlist-detail|foryou|settings|lyrics|queue|eq`
/// `--debug-play-first` / `--debug-play-title <substring>` (starts playback through `QueuePlaySongIDs`)
/// `--debug-seek <seconds>` `--debug-search <text>` `--debug-density compact|standard|large`
/// `--debug-settings-section general|playback|library|appearance|integration|advanced` (with `--debug-screen settings`) `--debug-settings-query <text>`
/// `--debug-window-size <width>x<height>` `--debug-library-popup` (opens the 「+ ライブラリを管理」 popup) `--debug-dump-menus` (menu items to stderr)
/// `--debug-pane-collapsed` folds the right pane. `--debug-sync-sheet devices|sync|storage` opens the UX Sync sheet on that tab.
/// `--debug-scan <folder>` scans a folder into the library (only when `UXM_USER_DATA_PATH` is a `fixture-data` directory)
/// `--debug-drop-overlay` shows the drag-and-drop feedback without a drag
/// `--debug-screen normalize` (+ `--debug-normalize-files <a,b>` / `--debug-normalize-library`) opens 音量をノーマライズ
/// `--debug-cdrip <scenario>` fake CD drive (see `DebugCDRip.swift`; never reaches Go)
/// `--debug-metadata <scenario>` the 情報を編集 sheet over a fake Go (see `DebugMetadata.swift`; never reaches Go)
/// `--debug-mtp` fake device (see `DebugMTP.swift`; never reaches Go)
/// `--debug-input-script <file>` runs `DebugInputScript` (synthetic events to this app only, state logged to stderr;
/// only when `UXM_USER_DATA_PATH` is a `fixture-data` directory — the script synthesises input and can mutate)
@MainActor
enum DebugLaunch {
    /// Menu items and shortcuts (`[modifier bits:key]`) to stderr; also the input script's `menus` command.
    static func dumpMenus() {
        NSApp.mainMenu?.update() // refresh enabled state, as AppKit does when a menu is about to open
        for item in NSApp.mainMenu?.items ?? [] {
            let entries = (item.submenu?.items ?? []).filter { !$0.isSeparatorItem }.map { entry in
                let flag = entry.isEnabled ? "" : "(disabled)"
                return entry.keyEquivalent.isEmpty ? entry.title + flag : "\(entry.title)\(flag) [\(entry.keyEquivalentModifierMask.rawValue >> 17):\(entry.keyEquivalent)]"
            }
            FileHandle.standardError.write(Data("[menu] \(item.submenu?.title ?? item.title): \(entries.joined(separator: " | "))\n".utf8))
        }
    }

    static func apply(to model: AppModel) {
        let arguments = ProcessInfo.processInfo.arguments
        func value(_ flag: String) -> String? {
            guard let index = arguments.firstIndex(of: flag), arguments.indices.contains(index + 1) else { return nil }
            return arguments[index + 1]
        }

        if let size = value("--debug-window-size") {
            let parts = size.split(separator: "x").compactMap { Double($0) }
            if parts.count == 2, let window = NSApp.windows.first(where: { $0.isVisible }) ?? NSApp.windows.first {
                window.setContentSize(NSSize(width: parts[0], height: parts[1]))
                window.center()
            }
        }
        if arguments.contains("--debug-dump-menus") { dumpMenus() }
        if arguments.contains("--debug-drop-overlay") { model.debugShowDropOverlay = true }
        if let folder = value("--debug-scan") {
            if DebugSafety.isFixtureData {
                Task { _ = await model.library.scanFolder(folder) }
            } else {
                FileHandle.standardError.write(Data("[debug] --debug-scan refused: UXM_USER_DATA_PATH is not a fixture-data directory\n".utf8))
            }
        }
        if let tab = value("--debug-sync-sheet") {
            model.sync.openSheet()
            model.sync.select(tab: UXSyncTab(rawValue: tab) ?? .devices)
        }
        if arguments.contains("--debug-pane-collapsed") { model.isRightPaneCollapsed = true }
        if arguments.contains("--debug-library-popup") { model.isLibraryPopupOpen = true }
        if let density = value("--debug-density") { model.settings.setGridDensity(GridDensity(storedValue: density)) }
        if let search = value("--debug-search") { model.searchText = search }
        if let query = value("--debug-settings-query") { model.settingsQuery = query }
        if arguments.contains("--debug-audio-info") { AudioInfoBadge.debugForceHover = true }

        let index = model.library.index
        switch value("--debug-screen") {
        case "songs": model.select(.songs)
        case "albums": model.select(.albums)
        case "artists": model.select(.artists)
        case "playlists": model.select(.playlists)
        case "foryou": model.select(.forYou)
        case "settings":
            model.openSettings(section: value("--debug-settings-section").flatMap(SettingsSection.init(rawValue:)))
        case "album-detail":
            model.select(.albums)
            if let album = index.collections.albums.first { model.open(.album(key: album.key)) }
        case "artist-detail":
            model.select(.artists)
            if let artist = index.collections.artists.first(where: { $0.albumKeys.count > 1 }) ?? index.collections.artists.first {
                model.open(.artist(name: artist.name))
            }
        case "playlist-detail":
            model.select(.playlists)
            if let playlist = index.playlists.first(where: { !$0.songIds.isEmpty }) { model.open(.playlist(id: playlist.id)) }
        case "normalize":
            model.openNormalize()
            // `--debug-normalize-files a.flac,b.mp3` (comma-separated) and `--debug-normalize-library` fill the list like the add buttons do.
            if let files = value("--debug-normalize-files") {
                Task { await model.normalize.addDropped(urls: files.split(separator: ",").map { URL(fileURLWithPath: String($0)) }) }
            }
            if arguments.contains("--debug-normalize-library") { model.normalize.addLibrary(trackIDs: NormalizeLibrarySource.trackIDs(in: index.songs)) }
        case "lyrics": model.rightPaneTab = .lyrics
        case "queue": model.rightPaneTab = .queue
        case "eq": model.rightPaneTab = .equaliser
        default: break
        }

        applyMTP(to: model, arguments: arguments)
        applyCDRip(to: model, arguments: arguments)
        applyMetadata(to: model, arguments: arguments)

        if let script = value("--debug-input-script") {
            if DebugSafety.isFixtureData {
                DebugInputScript.run(path: script, model: model)
            } else {
                FileHandle.standardError.write(Data("[debug] --debug-input-script refused: UXM_USER_DATA_PATH is not a fixture-data directory\n".utf8))
            }
        }

        let songs = index.songs
        var start: Int?
        if arguments.contains("--debug-play-first"), !songs.isEmpty { start = 0 }
        if let title = value("--debug-play-title") {
            start = songs.firstIndex { ($0.title ?? "").localizedCaseInsensitiveContains(title) }
        }
        if let start {
            model.player.play(songIDs: songs.map(\.id), startIndex: start)
            if let seconds = value("--debug-seek").flatMap(Double.init) {
                Task {
                    try? await Task.sleep(for: .seconds(1.5))
                    model.player.seek(to: seconds)
                }
            }
        }
    }
}

/// The mutating harness features (scan, playlists, deleting songs, order, artwork, import) may only run
/// against a throw-away fixture library, never the user's real data.
enum DebugSafety {
    static var isFixtureData: Bool {
        isFixtureData(path: ProcessInfo.processInfo.environment["UXM_USER_DATA_PATH"] ?? "")
    }

    /// True only when a component of the standardised path is exactly `fixture-data`. A substring is not
    /// enough (`not-fixture-data`, `fixture-data-old` are real libraries that happen to contain the word),
    /// and standardising first resolves `..`, so `fixture-data/../real` — real data again — does not pass.
    static func isFixtureData(path: String) -> Bool {
        guard !path.isEmpty else { return false }
        return URL(fileURLWithPath: path).standardized.pathComponents.contains("fixture-data")
    }
}
#endif
