import Foundation

/// The years the web page accepts (`min="1900" max="2099"`).
enum CDYear {
    static let range = 1900 ... 2099

    static func valid(_ value: Int?) -> Int? {
        guard let value, range.contains(value) else { return nil }
        return value
    }

    /// The four digits a MusicBrainz date starts with (`2020-03-04`, `2015-06`, `2015`).
    static func fromDate(_ date: String) -> Int? {
        let digits = date.prefix(4)
        guard digits.count == 4, digits.allSatisfy(\.isASCII), let value = Int(digits) else { return nil }
        return valid(value)
    }

    /// A year Go sent: a number, or text holding one; zero (Go's "unknown") reads as nil.
    static func decode<Key: CodingKey>(_ container: KeyedDecodingContainer<Key>, _ key: Key) -> Int? {
        if let number = try? container.decodeIfPresent(Int.self, forKey: key) { return number > 0 ? number : nil }
        if let text = try? container.decodeIfPresent(String.self, forKey: key) { return Int(text.trimmingCharacters(in: .whitespaces)).flatMap { $0 > 0 ? $0 : nil } }
        return nil
    }
}

/// One track of the disc (`cdrip.Track`). `year` is optional: Go omits it until a release supplies one.
struct CDTrack: Codable, Equatable, Sendable {
    var number: Int
    var title: String
    var artist: String
    var album: String
    var sectors: Int
    var length: String?
    var year: Int?
    /// The album's artist when it differs from the track's; Go falls back to `artist` when absent.
    var albumArtist: String?

    init(number: Int, title: String = "", artist: String = "", album: String = "", sectors: Int = 0, length: String? = nil, year: Int? = nil, albumArtist: String? = nil) {
        self.albumArtist = albumArtist
        self.number = number
        self.title = title
        self.artist = artist
        self.album = album
        self.sectors = sectors
        self.length = length
        self.year = year
    }

    private enum CodingKeys: String, CodingKey { case number, title, artist, album, sectors, length, year, albumArtist }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        let group = (try? container.decodeIfPresent(String.self, forKey: .albumArtist)) ?? nil
        albumArtist = group.flatMap { $0.isEmpty ? nil : $0 }
        number = (try? container.decode(Int.self, forKey: .number)) ?? 0
        title = (try? container.decodeIfPresent(String.self, forKey: .title)) ?? ""
        artist = (try? container.decodeIfPresent(String.self, forKey: .artist)) ?? ""
        album = (try? container.decodeIfPresent(String.self, forKey: .album)) ?? ""
        sectors = (try? container.decodeIfPresent(Int.self, forKey: .sectors)) ?? 0
        let text = try? container.decodeIfPresent(String.self, forKey: .length)
        length = (text ?? nil).flatMap { $0.isEmpty ? nil : $0 }
        year = CDYear.decode(container, .year)
    }

    func encode(to encoder: Encoder) throws {
        var container = encoder.container(keyedBy: CodingKeys.self)
        try container.encode(number, forKey: .number)
        try container.encode(title, forKey: .title)
        try container.encode(artist, forKey: .artist)
        try container.encode(album, forKey: .album)
        try container.encode(sectors, forKey: .sectors)
        try container.encodeIfPresent(length, forKey: .length)
        try container.encodeIfPresent(year, forKey: .year)
        try container.encodeIfPresent(albumArtist, forKey: .albumArtist)
    }

    /// The page's `track.duration || getDurationStr(track.sectors)`: 75 sectors are one second.
    var durationText: String {
        if let length, !length.isEmpty { return length }
        guard sectors > 0 else { return "--:--" }
        let seconds = sectors / 75
        return String(format: "%d:%02d", seconds / 60, seconds % 60)
    }
}

/// A release a search found (`cdrip.ReleaseInfo` in the list calls).
struct CDCandidate: Equatable, Sendable, Decodable, Identifiable {
    let id: String
    let title: String
    let artist: String
    let date: String
    let year: Int?
    let artwork: String?

    init(id: String, title: String, artist: String, date: String, year: Int?, artwork: String?) {
        self.id = id
        self.title = title
        self.artist = artist
        self.date = date
        self.year = year
        self.artwork = artwork
    }

    private enum CodingKeys: String, CodingKey { case id, title, artist, date, year, artwork }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        id = (try? container.decodeIfPresent(String.self, forKey: .id)) ?? ""
        title = (try? container.decodeIfPresent(String.self, forKey: .title)) ?? ""
        artist = (try? container.decodeIfPresent(String.self, forKey: .artist)) ?? ""
        date = (try? container.decodeIfPresent(String.self, forKey: .date)) ?? ""
        year = CDYear.decode(container, .year)
        let picture = (try? container.decodeIfPresent(String.self, forKey: .artwork)) ?? nil
        artwork = picture.flatMap { $0.isEmpty ? nil : $0 }
    }

    /// The `year` Go sent, else the one in the date.
    var resolvedYear: Int? { year ?? CDYear.fromDate(date) }
}

/// What a candidate row shows. The web page read a field that does not exist and always showed Unknown / ----.
struct CDCandidateDisplay: Equatable {
    let title: String
    let artist: String
    let when: String

    init(_ candidate: CDCandidate) {
        title = candidate.title.isEmpty ? "(タイトルなし)" : candidate.title
        artist = candidate.artist.isEmpty ? "Unknown Artist" : candidate.artist
        if !candidate.date.isEmpty { when = candidate.date }
        else if let year = candidate.year { when = String(year) }
        else { when = "----" }
    }
}

/// `CDApplyMetadata` / `CDApplyVocaDBMetadata`: the tracks with the release's names, plus the album header.
struct CDMetadataResult: Equatable, Sendable, Decodable {
    var tracks: [CDTrack]
    var album: String
    var artist: String
    var artwork: String?
    var year: Int?

    init(tracks: [CDTrack], album: String, artist: String, artwork: String?, year: Int?) {
        self.tracks = tracks
        self.album = album
        self.artist = artist
        self.artwork = artwork
        self.year = year
    }

    private enum CodingKeys: String, CodingKey { case tracks, album, title, artist, artwork, year, date }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        tracks = ((try? container.decodeIfPresent([CDTrack].self, forKey: .tracks)) ?? nil) ?? []
        // Go's ReleaseInfo names the album `title`; the web page's payload called it `album`.
        let named = ((try? container.decodeIfPresent(String.self, forKey: .album)) ?? nil)
        let titled = ((try? container.decodeIfPresent(String.self, forKey: .title)) ?? nil)
        album = named ?? titled ?? ""
        artist = ((try? container.decodeIfPresent(String.self, forKey: .artist)) ?? nil) ?? ""
        let picture = (try? container.decodeIfPresent(String.self, forKey: .artwork)) ?? nil
        artwork = picture.flatMap { $0.isEmpty ? nil : $0 }
        let date = ((try? container.decodeIfPresent(String.self, forKey: .date)) ?? nil) ?? ""
        year = CDYear.decode(container, .year) ?? CDYear.fromDate(date)
    }
}

// MARK: - Ripping options

enum CDRipFormat: String, CaseIterable, Identifiable, Sendable {
    case flac, alac, wav, aac, mp3

    var id: String { rawValue }
    var label: String {
        switch self {
        case .flac: "FLAC"
        case .alac: "ALAC (m4a)"
        case .wav: "WAV"
        case .aac: "AAC (m4a)"
        case .mp3: "MP3"
        }
    }
    /// Only the lossy formats take a bitrate (`toggleBitrateSelect`).
    var usesBitrate: Bool { self == .aac || self == .mp3 }

    /// The saved `cdRipFormat` setting; nil when absent or not one of the five.
    init?(saved: String?) {
        guard let saved, let format = CDRipFormat(rawValue: saved) else { return nil }
        self = format
    }
}

enum CDBitrate: String, CaseIterable, Identifiable, Sendable {
    case k320 = "320k", k256 = "256k", k192 = "192k", k128 = "128k"

    var id: String { rawValue }
    var label: String { rawValue.replacingOccurrences(of: "k", with: " kbps") }
}

/// The picture embedded in every file: a link, a file the user chose, or an inline data URL.
enum CDArtwork: Equatable, Sendable {
    case none
    case remote(String)
    case file(String)
    case embedded(String)

    /// A candidate's `artwork` string: a `data:` URL is embedded as it is, anything else is fetched by Go.
    init(candidate: String?) {
        guard let candidate, !candidate.isEmpty else { self = .none; return }
        self = candidate.hasPrefix("data:") ? .embedded(candidate) : .remote(candidate)
    }
}

struct CDRipOptions: Encodable, Equatable, Sendable {
    let format: CDRipFormat
    let bitrate: CDBitrate
    let artwork: CDArtwork

    private enum CodingKeys: String, CodingKey { case format, bitrate, artworkUrl, artworkPath, artworkData }

    func encode(to encoder: Encoder) throws {
        var container = encoder.container(keyedBy: CodingKeys.self)
        try container.encode(format.rawValue, forKey: .format)
        try container.encode(bitrate.rawValue, forKey: .bitrate)
        switch artwork {
        case .none: break
        case .remote(let url): try container.encode(url, forKey: .artworkUrl)
        case .file(let path): try container.encode(path, forKey: .artworkPath)
        case .embedded(let data): try container.encode(data, forKey: .artworkData)
        }
    }
}

/// The argument of `CDStartRip`.
struct CDRipRequest: Encodable, Equatable, Sendable {
    let tracksToRip: [CDTrack]
    let options: CDRipOptions
}

// MARK: - Results and events

struct CDRipFailure: Equatable, Sendable, Decodable {
    let trackNumber: Int
    let title: String
    let error: String

    init(trackNumber: Int, title: String, error: String) {
        self.trackNumber = trackNumber
        self.title = title
        self.error = error
    }

    private enum CodingKeys: String, CodingKey { case trackNumber, title, error }
    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        trackNumber = (try? container.decode(Int.self, forKey: .trackNumber)) ?? 0
        title = (try? container.decodeIfPresent(String.self, forKey: .title)) ?? ""
        error = (try? container.decodeIfPresent(String.self, forKey: .error)) ?? ""
    }
}

/// What `CDStartRip` returns. An older core answers only `count` and `outputDir`.
struct CDRipResult: Equatable, Sendable, Decodable {
    let count: Int
    let outputDir: String?
    let failed: [CDRipFailure]
    let cancelled: Bool
    let artworkWarning: String?

    init(count: Int, outputDir: String?, failed: [CDRipFailure], cancelled: Bool, artworkWarning: String?) {
        self.count = count
        self.outputDir = outputDir
        self.failed = failed
        self.cancelled = cancelled
        self.artworkWarning = artworkWarning
    }

    private enum CodingKeys: String, CodingKey { case count, outputDir, failed, cancelled, artworkWarning }
    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        count = (try? container.decodeIfPresent(Int.self, forKey: .count)) ?? 0
        let dir = (try? container.decodeIfPresent(String.self, forKey: .outputDir)) ?? nil
        outputDir = dir.flatMap { $0.isEmpty ? nil : $0 }
        failed = ((try? container.decodeIfPresent([CDRipFailure].self, forKey: .failed)) ?? nil) ?? []
        cancelled = (try? container.decodeIfPresent(Bool.self, forKey: .cancelled)) ?? false
        let warning = (try? container.decodeIfPresent(String.self, forKey: .artworkWarning)) ?? nil
        artworkWarning = warning.flatMap { $0.isEmpty ? nil : $0 }
    }
}

enum CDRipTrackStatus: String, Sendable { case ripping, encoding, completed, error, cancelled }

/// `rip-progress`.
struct CDRipProgressEvent: Equatable, Sendable {
    let trackNumber: Int
    let status: CDRipTrackStatus
    let percent: Double
    let error: String?

    static func parse(_ data: Data) -> CDRipProgressEvent? {
        guard let raw = try? JSONDecoder().decode(Raw.self, from: data), let number = raw.trackNumber,
              let status = raw.status.flatMap(CDRipTrackStatus.init(rawValue:)) else { return nil }
        let text = raw.error.flatMap { $0.isEmpty ? nil : $0 }
        return CDRipProgressEvent(trackNumber: number, status: status, percent: raw.percent ?? 0, error: text)
    }

    private struct Raw: Decodable {
        let trackNumber: Int?; let status: String?; let percent: Double?; let error: String?
        private enum CodingKeys: String, CodingKey { case trackNumber, status, percent, error }
        init(from decoder: Decoder) throws {
            let container = try decoder.container(keyedBy: CodingKeys.self)
            trackNumber = try? container.decode(Int.self, forKey: .trackNumber)
            status = try? container.decode(String.self, forKey: .status)
            percent = try? container.decode(Double.self, forKey: .percent)
            error = try? container.decode(String.self, forKey: .error)
        }
    }
}

/// `cd-rip-finished`: the rip is over and the library was written. `failed` is a list (or, from a thinner core, a count).
struct CDRipFinished: Equatable, Sendable {
    let count: Int
    let failedCount: Int
    let cancelled: Bool
    let outputDir: String?
    let updatedSongIDs: [String]

    static func parse(_ data: Data) -> CDRipFinished? {
        guard let object = (try? JSONSerialization.jsonObject(with: data)) as? [String: Any] else { return nil }
        var failedCount = 0
        if let list = object["failed"] as? [Any] { failedCount = list.count }
        else if let number = object["failed"] as? Int { failedCount = number }
        let dir = (object["outputDir"] as? String).flatMap { $0.isEmpty ? nil : $0 }
        return CDRipFinished(count: object["count"] as? Int ?? 0, failedCount: failedCount, cancelled: object["cancelled"] as? Bool ?? false,
                             outputDir: dir, updatedSongIDs: object["updatedSongIds"] as? [String] ?? [])
    }
}
