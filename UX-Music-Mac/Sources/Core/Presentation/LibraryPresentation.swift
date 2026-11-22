import CoreGraphics
import Foundation

/// Album / artist / playlist grid density — the web UI's 小 / 標準 / 大 (`grid-density.ts`).
enum GridDensity: String, CaseIterable, Identifiable {
    case compact, standard, large

    init(storedValue: String) { self = GridDensity(rawValue: storedValue) ?? .standard }

    var id: String { rawValue }
    var label: String {
        switch self {
        case .compact: "小"
        case .standard: "標準"
        case .large: "大"
        }
    }
    /// `--grid-item-min` in the web UI.
    var minItemWidth: CGFloat {
        switch self {
        case .compact: 120
        case .standard: 160
        case .large: 220
        }
    }
}

/// Lookups over what Go returned. Order and grouping always come from Go; this only resolves ids.
struct LibraryIndex {
    let songs: [Song]
    let collections: LibraryCollections
    let playlists: [PlaylistSummary]
    private let songOffsetsByID: [String: Int]
    private let albumOffsetsByKey: [String: Int]
    private let albumKeysBySongID: [String: String]
    private let artistOffsetsByName: [String: Int]

    init(songs: [Song], collections: LibraryCollections, playlists: [PlaylistSummary]) {
        self.songs = songs
        self.collections = collections
        self.playlists = playlists
        songOffsetsByID = Dictionary(songs.enumerated().map { ($0.element.id, $0.offset) }, uniquingKeysWith: { first, _ in first })
        albumOffsetsByKey = Dictionary(collections.albums.enumerated().map { ($0.element.key, $0.offset) }, uniquingKeysWith: { first, _ in first })
        var albumKeys: [String: String] = [:]
        for album in collections.albums { for id in album.songIds where albumKeys[id] == nil { albumKeys[id] = album.key } }
        albumKeysBySongID = albumKeys
        artistOffsetsByName = Dictionary(collections.artists.enumerated().map { ($0.element.name, $0.offset) }, uniquingKeysWith: { first, _ in first })
    }

    static let empty = LibraryIndex(songs: [], collections: LibraryCollections(albums: [], artists: []), playlists: [])

    func songs(for ids: [String]) -> [Song] { ids.compactMap { song(forID: $0) } }
    /// The key of the album Go grouped the song into (`song.albumKey` in the web UI); empty when none.
    func albumKey(forSongID id: String) -> String { albumKeysBySongID[id] ?? "" }
    /// The artwork a song shows: its own, else the first artwork in its album's track order (tracks of one album
    /// often carry only the first track's cover). Empty when neither has one.
    func artworkID(forSongID id: String) -> String {
        if let own = song(forID: id)?.artworkId, !own.isEmpty { return own }
        guard let album = album(forKey: albumKey(forSongID: id)) else { return "" }
        return firstTrackArtwork(in: album.songIds)
    }
    /// The artwork an album shows: its own when one was set for the album itself, else the first artwork in its
    /// track order. Albums rarely carry their own artworkId (the cover lives on the tracks), so reading the
    /// album's field alone leaves the grids showing placeholders. Empty when no track has one either.
    func artworkID(forAlbum album: LibraryAlbum) -> String {
        if !album.artworkId.isEmpty { return album.artworkId }
        return firstTrackArtwork(in: album.songIds)
    }
    /// The artwork an artist shows: the first artwork among their tracks. Artists carry no artwork of their own.
    func artworkID(forArtist artist: LibraryArtist) -> String {
        if !artist.artworkId.isEmpty { return artist.artworkId }
        return firstTrackArtwork(in: artist.songIds)
    }
    private func firstTrackArtwork(in songIDs: [String]) -> String {
        for trackID in songIDs {
            if let artwork = song(forID: trackID)?.artworkId, !artwork.isEmpty { return artwork }
        }
        return ""
    }
    func song(forID id: String) -> Song? { songOffsetsByID[id].map { songs[$0] } }
    func album(forKey key: String) -> LibraryAlbum? { albumOffsetsByKey[key].map { collections.albums[$0] } }
    func artist(named name: String) -> LibraryArtist? { artistOffsetsByName[name].map { collections.artists[$0] } }
    func playlist(id: String) -> PlaylistSummary? { playlists.first { $0.id == id } }
    func albums(for artist: LibraryArtist) -> [LibraryAlbum] { artist.albumKeys.compactMap { album(forKey: $0) } }
}

enum LibrarySearch {
    private static let options: String.CompareOptions = [.caseInsensitive, .diacriticInsensitive, .widthInsensitive]

    static func matches(_ fields: [String?], query: String) -> Bool {
        let needle = query.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !needle.isEmpty else { return true }
        return fields.contains { $0?.range(of: needle, options: options) != nil }
    }

    static func filter(_ songs: [Song], query: String) -> [Song] {
        guard !query.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else { return songs }
        return songs.filter { matches([$0.title, $0.artist, $0.album], query: query) }
    }
}

enum CollectionSummary {
    /// 「13 曲, 65:32」 under album / playlist titles (`formatTime`: minutes keep counting past an hour).
    static func text(for songs: [Song]) -> String {
        let total = songs.reduce(0) { $0 + ($1.duration ?? 0) }
        let seconds = Int(total.rounded(.down))
        return "\(songs.count) 曲, \(seconds / 60):" + String(format: "%02d", seconds % 60)
    }
}

/// Browsers keep a bracketed run such as 「[Disc 1]」 on one line when it fits; SwiftUI's `Text`
/// breaks at every space. Joining the spaces inside brackets with no-break spaces gives the web
/// UI's wrapping for album titles.
enum DetailTitleWrapping {
    private static let openers: Set<Character> = ["[", "(", "【", "（", "「", "『", "［"]
    private static let closers: Set<Character> = ["]", ")", "】", "）", "」", "』", "］"]

    static func keepingBracketedRunsTogether(_ title: String) -> String {
        var depth = 0
        var result = ""
        for character in title {
            if openers.contains(character) { depth += 1 }
            else if closers.contains(character) { depth = max(0, depth - 1) }
            result.append(character == " " && depth > 0 ? "\u{00A0}" : character)
        }
        return result
    }
}
