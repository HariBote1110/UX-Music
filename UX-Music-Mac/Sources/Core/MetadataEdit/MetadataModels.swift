import Foundation

/// The editable tags. The raw values are the keys of `SongMetadataUpdateRequest.fields` and of the snapshot's value maps.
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

/// The file facts of the 「ファイル」 tab: Go's `originalTechnicalMetadata`, and the item's bitrate and duration.
struct MetadataFileInfo: Equatable, Sendable {
    var format: String?
    /// Kilobits per second.
    var bitrate: Int?
    var sampleRate: Int?
    var bitDepth: Int?
    var duration: Double?
    var fileSize: Int?
}

/// A release date as Go holds it. The precision says which of the month and the day are real.
struct MetadataReleaseDate: Equatable, Hashable, Sendable {
    var precision: String
    var year: Int
    var month: Int? = nil
    var day: Int? = nil
}

/// What a year edit does to one song's release date: a date, or none.
enum ReleaseDateChange: Equatable, Hashable, Sendable {
    case set(MetadataReleaseDate)
    case clear
}

/// A cover image Go holds as a grant. The save imports it, and the import gives the artwork id.
struct ArtworkGrant: Equatable, Sendable {
    let id: String
    let name: String
}

/// One song of the snapshot: the library's values, what Go accepts for it, and how it differs from its file.
struct SongMetadataEntry: Equatable, Sendable, Identifiable {
    var songID: String
    var title: String
    /// The library's values: what the lists show, and what the sheet edits.
    var values: [MetadataField: String]
    /// The fields Go accepts for this song. The others are shown disabled.
    var writableFields: Set<MetadataField>
    /// False for WAV and YouTube songs: only the library changes.
    var tagWritable: Bool
    var tagReason: String?
    /// Fields whose file tag differs from the library.
    var mismatch: Set<MetadataField>
    var artworkID: String?
    var releaseDate: MetadataReleaseDate?
    var info: MetadataFileInfo
    /// The file has a cover and the library does not, or the other way round.
    var artworkMismatch = false

    var id: String { songID }
    func value(_ field: MetadataField) -> String { values[field] ?? "" }
}

/// `getTrackMetadata`: the entries, and the library revision they were read at.
struct MetadataSnapshot: Equatable, Sendable {
    var revision: String
    var entries: [SongMetadataEntry]
}

/// What happens to the cover.
enum ArtworkChange: Equatable, Sendable {
    case replace(ArtworkGrant)
    case remove
}

/// One save. Only the changed fields are present ("" clears, an absent key is left alone). `expectedRevision` is the
/// library revision the sheet was read at.
struct SongMetadataUpdateRequest: Equatable, Sendable {
    var songIDs: [String]
    var expectedRevision: String
    var fields: [String: String]
    /// Per song, for a year edit: a year alone keeps the song's month and day.
    var releaseDates: [String: ReleaseDateChange]
    var artwork: ArtworkChange?
}

struct SongMetadataFailure: Equatable, Sendable {
    var songID: String
    var title: String
    var error: String
}

/// The outcome of a save or a reload. `revision` is the library revision after it, when it was read.
struct SongMetadataResult: Equatable, Sendable {
    var updated: [String]
    var libraryOnly: [String]
    var failed: [SongMetadataFailure]
    var revision: String?

    init(updated: [String], libraryOnly: [String], failed: [SongMetadataFailure], revision: String? = nil) {
        self.updated = updated
        self.libraryOnly = libraryOnly
        self.failed = failed
        self.revision = revision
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
