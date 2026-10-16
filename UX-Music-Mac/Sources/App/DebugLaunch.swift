#if DEBUG
import AppKit
import Foundation

/// Debug-only launch arguments for visual verification without mouse input:
/// `--debug-screen songs|albums|album-detail|artists|artist-detail|playlists|playlist-detail|foryou|settings|lyrics|queue|eq`
/// `--debug-play-first` / `--debug-play-title <substring>` (starts playback through `QueuePlaySongIDs`)
/// `--debug-seek <seconds>` `--debug-search <text>` `--debug-density compact|standard|large`
/// `--debug-window-size <width>x<height>` `--debug-library-popup` (opens the 「+ ライブラリを管理」 popup) `--debug-dump-menus` (menu items to stderr)
/// `--debug-scan <folder>` scans a folder into the library (only when `UXM_USER_DATA_PATH` is a `fixture-data` directory)
/// `--debug-drop-overlay` shows the drag-and-drop feedback without a drag
/// `--debug-input-script <file>` runs `DebugInputScript` (synthetic events to this app only, state logged to stderr)
@MainActor
enum DebugLaunch {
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
        if arguments.contains("--debug-dump-menus") {
            for item in NSApp.mainMenu?.items ?? [] {
                let entries = (item.submenu?.items ?? []).filter { !$0.isSeparatorItem }.map { entry in
                    entry.keyEquivalent.isEmpty ? entry.title : "\(entry.title) [\(entry.keyEquivalentModifierMask.rawValue >> 17):\(entry.keyEquivalent)]"
                }
                FileHandle.standardError.write(Data("[menu] \(item.submenu?.title ?? item.title): \(entries.joined(separator: " | "))\n".utf8))
            }
        }
        if arguments.contains("--debug-drop-overlay") { model.debugShowDropOverlay = true }
        if let folder = value("--debug-scan") {
            if DebugSafety.isFixtureData {
                Task { _ = await model.library.scan([folder]) }
            } else {
                FileHandle.standardError.write(Data("[debug] --debug-scan refused: UXM_USER_DATA_PATH is not a fixture-data directory\n".utf8))
            }
        }
        if arguments.contains("--debug-library-popup") { model.isLibraryPopupOpen = true }
        if let density = value("--debug-density") { UserDefaults.standard.set(density, forKey: "gridDensity") }
        if let search = value("--debug-search") { model.searchText = search }

        let index = model.library.index
        switch value("--debug-screen") {
        case "songs": model.select(.songs)
        case "albums": model.select(.albums)
        case "artists": model.select(.artists)
        case "playlists": model.select(.playlists)
        case "foryou": model.select(.forYou)
        case "settings":
            // Same path as choosing 設定… (⌘,) in the app menu.
            if let appMenu = NSApp.mainMenu?.items.first?.submenu,
               let index = appMenu.items.firstIndex(where: { $0.keyEquivalent == "," }) {
                appMenu.performActionForItem(at: index)
            }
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
            if let playlist = index.playlists.first(where: { !$0.songIds.isEmpty }) { model.open(.playlist(name: playlist.name)) }
        case "lyrics": model.rightPaneTab = .lyrics
        case "queue": model.rightPaneTab = .queue
        case "eq": model.rightPaneTab = .equaliser
        default: break
        }

        if let script = value("--debug-input-script") { DebugInputScript.run(path: script, model: model) }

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
        (ProcessInfo.processInfo.environment["UXM_USER_DATA_PATH"] ?? "").contains("fixture-data")
    }
}
#endif
