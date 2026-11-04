import AppKit
import Foundation

/// Album-run grouping of the song list (`createSongItem` in `element-factory.ts`): the artwork shows
/// on the first row of a run of the same album; the following rows draw a vertical bracket line,
/// ending in a short horizontal tick on the last one. Rows without an album key never group.
enum AlbumRun {
    enum Position: Equatable {
        case leader, middle, last
        var showsArtwork: Bool { self == .leader }
    }

    static func positions(forAlbumKeys keys: [String]) -> [Position] {
        keys.indices.map { index in
            let key = keys[index]
            guard !key.isEmpty, index > 0, keys[index - 1] == key else { return .leader }
            let isLast = index + 1 >= keys.count || keys[index + 1] != key
            return isLast ? .last : .middle
        }
    }
}

/// The HR column's rule. The scanner's `isHiRes` flag is what `createSongItem` reads; for entries
/// without it the rule of `player-ui.ts` applies: lossless format and (≥ 88.2 kHz or > 16 bit).
enum HiResRule {
    private static let losslessFormats: Set<String> = ["FLAC", "WAV", "DSD", "DSF", "DFF", "ALAC", "AIFF", "AIF"]

    static func isHiRes(_ song: Song) -> Bool {
        if let flag = song.isHiRes { return flag }
        let format = (song.fileType ?? "").trimmingCharacters(in: CharacterSet(charactersIn: ".")).uppercased()
        guard losslessFormats.contains(format) else { return false }
        return (song.sampleRate ?? 0) >= 88200 || (song.bitDepth ?? 0) > 16
    }
}

/// Playlist artwork (`createPlaylistArtwork` + `collageArtworks`): up to four distinct artworks, at
/// most one per album; fewer than four show the first alone, none shows the default artwork.
enum PlaylistCollage {
    enum Layout: Equatable {
        case none
        case single(String)
        case grid([String])
    }

    static func layout(for songs: [Song]) -> Layout {
        var artworks: [String] = []
        var seenArtworks = Set<String>()
        var seenAlbums = Set<String>()
        for song in songs {
            guard let artwork = song.artworkId, !artwork.isEmpty, !seenArtworks.contains(artwork) else { continue }
            let album = (song.album ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
            if !album.isEmpty {
                if seenAlbums.contains(album) { continue }
                seenAlbums.insert(album)
            }
            artworks.append(artwork)
            seenArtworks.insert(artwork)
            if artworks.count >= 4 { break }
        }
        switch artworks.count {
        case 0: return .none
        case 1...3: return .single(artworks[0])
        default: return .grid(artworks)
        }
    }
}

/// Play counts as Go publishes them (`LoadPlayCounts` → `play-counts-updated`): a map of file path
/// to an entry with a `count` (`songPlayCountValue` in `element-factory.ts`).
enum PlayCounts {
    private struct Entry: Decodable { let count: Int? }

    static func parse(_ data: Data) -> [String: Int] {
        guard let entries = try? JSONDecoder().decode([String: Entry?].self, from: data) else { return [:] }
        return entries.compactMapValues { $0?.count }
    }

    static func value(forPath path: String?, in counts: [String: Int]) -> Int {
        path.flatMap { counts[$0] } ?? 0
    }

    /// `songPlayCountValue`: this device's count by path, else the count other devices reported (`syncPlayCount`), else 0.
    static func value(for song: Song, in counts: [String: Int]) -> Int {
        if let path = song.path, let local = counts[path] { return local }
        return song.syncPlayCount?.count ?? 0
    }
}

/// What a click on a song row does (`handleSongItemClick` in `list-renderer.ts`): a plain click
/// plays, ⌘-click toggles the selection. On macOS ctrl-click is the secondary click (the context
/// menu), so it never plays or selects.
enum RowClick {
    enum Action: Equatable { case play, toggleSelection, ignore }

    static func action(for modifiers: NSEvent.ModifierFlags) -> Action {
        if modifiers.contains(.command) { return .toggleSelection }
        if modifiers.contains(.control) { return .ignore }
        return .play
    }
}
