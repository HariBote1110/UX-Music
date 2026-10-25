import Foundation

/// The editable tags. The raw values are the keys of `UpdateSongMetadata.fields` and of the snapshot's value maps.
enum MetadataField: String, CaseIterable, Sendable, Hashable {
    case title, artist, album, albumArtist, year, genre, trackNumber, trackTotal, discNumber, discTotal, composer

    /// Number fields take positive whole numbers (or stay empty).
    var isNumeric: Bool {
        switch self {
        case .year, .trackNumber, .trackTotal, .discNumber, .discTotal: true
        default: false
        }
    }

    var label: String {
        switch self {
        case .title: "曲名"
        case .artist: "アーティスト"
        case .album: "アルバム"
        case .albumArtist: "アルバムアーティスト"
        case .year: "年"
        case .genre: "ジャンル"
        case .trackNumber: "トラック番号"
        case .trackTotal: "トラック総数"
        case .discNumber: "ディスク番号"
        case .discTotal: "ディスク総数"
        case .composer: "作曲者"
        }
    }
}

/// The read-only facts of the 「ファイル」 tab.
struct MetadataFileInfo: Equatable, Sendable {
    var format: String?
    var bitrate: Int?
    var sampleRate: Int?
    var bitDepth: Int?
    var duration: Double?
    var path: String?
    var fileSize: Int?
}

/// One song of `GetSongMetadata`: the library's values, the file's tag values when Go read them, and what can be written.
struct SongMetadataEntry: Equatable, Sendable, Identifiable {
    var songID: String
    var title: String
    /// The library's values: what the lists show, and what the sheet edits.
    var values: [MetadataField: String]
    var fileValues: [MetadataField: String]?
    /// False for WAV and YouTube songs: only the library changes.
    var tagWritable: Bool
    var tagReason: String?
    /// Fields whose file tag differs from the library.
    var mismatch: Set<MetadataField>
    /// Go's own word on whether the cover can be removed from this file; nil when it does not say.
    var artworkRemovable: Bool?
    var artworkID: String?
    var info: MetadataFileInfo
    /// The file has a cover and the library does not, or the other way round.
    var artworkMismatch = false

    var id: String { songID }
    func value(_ field: MetadataField) -> String { values[field] ?? "" }
}

struct MetadataSnapshot: Equatable, Sendable {
    var entries: [SongMetadataEntry]
}

/// What happens to the cover.
enum ArtworkChange: Equatable, Sendable, Encodable {
    case replace(path: String)
    case remove

    private enum CodingKeys: String, CodingKey { case mode, path }

    func encode(to encoder: Encoder) throws {
        var container = encoder.container(keyedBy: CodingKeys.self)
        switch self {
        case .replace(let path):
            try container.encode("replace", forKey: .mode)
            try container.encode(path, forKey: .path)
        case .remove:
            try container.encode("remove", forKey: .mode)
        }
    }
}

/// The argument of `UpdateSongMetadata`: only the changed fields ("" clears, an absent key is left alone).
struct SongMetadataUpdateRequest: Equatable, Sendable, Encodable {
    var songIDs: [String]
    var fields: [String: String]
    var artwork: ArtworkChange?

    private enum CodingKeys: String, CodingKey { case songIDs = "songIds", fields, artwork }

    func encode(to encoder: Encoder) throws {
        var container = encoder.container(keyedBy: CodingKeys.self)
        try container.encode(songIDs, forKey: .songIDs)
        try container.encode(fields, forKey: .fields)
        if let artwork { try container.encode(artwork, forKey: .artwork) } else { try container.encodeNil(forKey: .artwork) }
    }
}

struct SongMetadataFailure: Equatable, Sendable, Decodable {
    var songID: String
    var title: String
    var error: String

    private enum CodingKeys: String, CodingKey { case songID = "songId", title, error }

    init(songID: String, title: String, error: String) {
        self.songID = songID
        self.title = title
        self.error = error
    }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        songID = (try? container.decodeIfPresent(String.self, forKey: .songID)) ?? ""
        title = (try? container.decodeIfPresent(String.self, forKey: .title)) ?? ""
        error = (try? container.decodeIfPresent(String.self, forKey: .error)) ?? ""
    }
}

/// `UpdateSongMetadata` / `ReloadSongTagsFromFile`: nulls (Go encodes an empty slice as `null`) read as empty.
struct SongMetadataResult: Equatable, Sendable, Decodable {
    var updated: [String]
    var libraryOnly: [String]
    var failed: [SongMetadataFailure]

    init(updated: [String], libraryOnly: [String], failed: [SongMetadataFailure]) {
        self.updated = updated
        self.libraryOnly = libraryOnly
        self.failed = failed
    }

    private enum CodingKeys: String, CodingKey { case updated, libraryOnly, failed }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        updated = (try? container.decodeIfPresent([String].self, forKey: .updated)) ?? []
        libraryOnly = (try? container.decodeIfPresent([String].self, forKey: .libraryOnly)) ?? []
        failed = (try? container.decodeIfPresent([SongMetadataFailure].self, forKey: .failed)) ?? []
    }
}

/// `song-metadata-progress`.
struct MetadataProgress: Equatable, Sendable {
    var current: Int
    var total: Int
    var title: String

    static func parse(_ data: Data) -> MetadataProgress? {
        guard case .object(let fields)? = try? JSONDecoder().decode(JSONValue.self, from: data) else { return nil }
        func whole(_ key: String) -> Int? {
            if case .number(let value)? = fields[key], value.isFinite { return Int(value) }
            return nil
        }
        guard let current = whole("current"), let total = whole("total"), total > 0 else { return nil }
        let title: String
        if case .string(let text)? = fields["title"] { title = text } else { title = "" }
        return MetadataProgress(current: current, total: total, title: title)
    }
}

/// Which songs the editor takes, and what its sheet is called.
enum MetadataEditTargets {
    /// A song of another device's catalogue is that device's file: it cannot be edited here.
    static func canEdit(_ song: Song) -> Bool { !song.isRemote }

    static func editable(_ songs: [Song]) -> [Song] { songs.filter(canEdit) }

    /// An album request covers every editable song, in the order the album page lists them.
    static func songIDs(for songs: [Song]) -> [String] { editable(songs).map(\.id) }

    /// The selected songs in list order; ids that are not in the list are skipped.
    static func selection(_ ids: Set<String>, in list: [Song]) -> [Song] {
        editable(SongActionTargets.selectedSongs(selection: ids, in: list))
    }

    static func sheetTitle(for songs: [Song], albumTitle: String? = nil) -> String {
        if let albumTitle, !albumTitle.isEmpty { return albumTitle }
        if songs.count == 1 { return songs[0].title ?? "" }
        return "\(songs.count)曲の情報を編集"
    }
}

enum MetadataEditWording {
    /// The toast after a save. A song changed only inside the library counts as updated.
    static func summary(_ result: SongMetadataResult) -> String {
        let done = result.updated.count + result.libraryOnly.count
        let failed = result.failed.count
        if failed > 0 { return done > 0 ? "\(done)曲を更新し、\(failed)曲は失敗しました。" : "\(failed)曲とも更新できませんでした。" }
        let base = "\(done)曲の情報を更新しました"
        return result.libraryOnly.isEmpty ? base + "。" : base + "（\(result.libraryOnly.count)曲は UX Music の中だけで変更）。"
    }

    static func libraryOnlyNotice(count: Int, total: Int) -> String {
        if count >= total { return total == 1 ? "この曲はファイルのタグを書き換えられないため、UX Music の中だけで変更します"
                                              : "これらの曲はファイルのタグを書き換えられないため、UX Music の中だけで変更します" }
        return "\(total)曲のうち\(count)曲はファイルのタグを書き換えられないため、その曲は UX Music の中だけで変更します"
    }

    static let mismatchNotice = "ファイルのタグが UX Music の値と異なります。"
    static let notAnImage = "画像ファイルをドロップしてください。"
    static let tagsReloaded = "ファイルのタグを読み込みました。"
}
