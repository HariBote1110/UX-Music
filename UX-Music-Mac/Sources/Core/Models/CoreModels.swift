import Foundation

struct Song: Codable, Sendable, Identifiable {
    enum SourceType: String, Codable, Sendable {
        case local, youtube
        /// A type this app does not know reads as local, so one odd entry never fails the whole library.
        init(from decoder: Decoder) throws {
            self = SourceType(rawValue: try decoder.singleValueContainer().decode(String.self)) ?? .local
        }
    }
    let id: String
    let path: String?
    let title: String?
    let artist: String?
    let album: String?
    let albumArtist: String?
    let year: Int?
    let genre: String?
    let duration: Double?
    let trackNumber: Int?
    let discNumber: Int?
    let fileSize: Int?
    let fileType: String?
    let sampleRate: Int?
    let bitDepth: Int?
    let artworkId: String?
    let sourceType: SourceType?
    let sourceURL: String?
    let hasLocalAudio: Bool?
    let customOrder: Int?
    /// Flag stored by the library scanner; absent on older entries (see `HiResRule`).
    let isHiRes: Bool?
    /// The official link a YouTube song carries (`hubUrl`); absent on local songs.
    var hubUrl: String? = nil
    /// "local" / "remote" (a song of another device's catalogue, downloaded when played); absent from older Go.
    var syncAvailability: String? = nil
    var syncSourceDeviceId: String? = nil
    var syncSourcePeerName: String? = nil
    var syncSourceTrackId: String? = nil
    var syncPlayCount: SyncPlayCount? = nil
    enum CodingKeys: String, CodingKey {
        case id, path, title, artist, album, year, genre, duration, trackNumber, discNumber
        case fileSize, fileType, sampleRate, bitDepth, artworkId, sourceURL, hasLocalAudio, customOrder, isHiRes, hubUrl
        case syncAvailability, syncSourceDeviceId, syncSourcePeerName, syncSourceTrackId, syncPlayCount
        case albumArtist = "albumartist"
        case sourceType = "type"
    }
}

/// The play count other devices reported for a remote song (`syncPlayCount`); only `count` is read.
struct SyncPlayCount: Codable, Sendable, Equatable {
    var count: Int?
    private enum CodingKeys: String, CodingKey { case count }
    init(count: Int?) { self.count = count }
    init(from decoder: Decoder) throws {
        guard let container = try? decoder.container(keyedBy: CodingKeys.self) else { count = nil; return }
        if let whole = try? container.decodeIfPresent(Int.self, forKey: .count) {
            count = whole
        } else if let fractional = try? container.decodeIfPresent(Double.self, forKey: .count), fractional.isFinite {
            count = Int(fractional)
        } else {
            count = nil
        }
    }
}

struct LibraryAlbum: Codable, Sendable { let key: String; let title: String; let artist: String; let artworkId: String; let songIds: [String] }
struct LibraryArtist: Codable, Sendable { let name: String; let artworkId: String; let songIds: [String]; let albumKeys: [String] }
struct LibraryCollections: Codable, Sendable { let albums: [LibraryAlbum]; let artists: [LibraryArtist] }
/// A playlist as the contract lists it. `id` (the contract's `Playlist.id`) is the key every playlist link uses; titles are not unique.
struct PlaylistSummary: Codable, Sendable, Identifiable {
    var id: String
    /// The contract's revision, for the writes that must name it.
    var revision: String?
    let name: String
    let songIds: [String]
    let pathsNotInLibrary: [String]?

    init(id: String = "", revision: String? = nil, name: String, songIds: [String], pathsNotInLibrary: [String]?) {
        self.id = id
        self.revision = revision
        self.name = name
        self.songIds = songIds
        self.pathsNotInLibrary = pathsNotInLibrary
    }

    // The legacy channel's entries carry no id; decoding them keeps the id empty rather than failing.
    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        id = try container.decodeIfPresent(String.self, forKey: .id) ?? ""
        revision = try container.decodeIfPresent(String.self, forKey: .revision)
        name = try container.decode(String.self, forKey: .name)
        songIds = try container.decode([String].self, forKey: .songIds)
        pathsNotInLibrary = try container.decodeIfPresent([String].self, forKey: .pathsNotInLibrary)
    }
}
struct QueueItem: Codable, Sendable {
    let id: String; let type: String; let path: String; let title: String; let artist: String; let album: String; let artworkId: String
    /// The library's length of the track in seconds; shown only while the position anchor reports none.
    var duration: Double? = nil
}
enum QueueLoopMode: String, Codable, Sendable, CaseIterable { case off, all, one }
struct QueueState: Codable, Sendable { let items: [QueueItem]; let index: Int; let shuffled: Bool; let loopMode: QueueLoopMode; let active: Bool }
struct SongLyrics: Codable, Sendable { let found: Bool; let type: String?; let content: String?; let translationContent: String?; let translationFormat: String?; let lyricsFileBase: String? }
struct CoreError: Error, Codable, Sendable { let code: String; let message: String }
/// Go's message is what a toast should show; without this `localizedDescription` reads "CoreError エラー1".
extension CoreError: LocalizedError { var errorDescription: String? { message } }

indirect enum JSONValue: Codable, Equatable, Sendable {
    case null, bool(Bool), number(Double), string(String), array([JSONValue]), object([String: JSONValue])
    init(from decoder: Decoder) throws {
        let value = try decoder.singleValueContainer()
        if value.decodeNil() { self = .null }
        else if let bool = try? value.decode(Bool.self) { self = .bool(bool) }
        else if let number = try? value.decode(Double.self) { self = .number(number) }
        else if let string = try? value.decode(String.self) { self = .string(string) }
        else if let array = try? value.decode([JSONValue].self) { self = .array(array) }
        else { self = .object(try value.decode([String: JSONValue].self)) }
    }
    func encode(to encoder: Encoder) throws {
        var value = encoder.singleValueContainer()
        switch self {
        case .null: try value.encodeNil()
        case .bool(let item): try value.encode(item)
        case .number(let item): try value.encode(item)
        case .string(let item): try value.encode(item)
        case .array(let item): try value.encode(item)
        case .object(let item): try value.encode(item)
        }
    }
}

struct CoreEnvelope {
    private struct Header: Decodable { let apiVersion: Int; let error: CoreError? }
    static func decode<Value: Decodable>(_ type: Value.Type, from data: Data) throws -> Value {
        let header = try JSONDecoder().decode(Header.self, from: data)
        guard header.apiVersion == 1 else { throw CoreError(code: "bad_version", message: "Unsupported API version") }
        if let error = header.error { throw error }
        guard let object = try JSONSerialization.jsonObject(with: data) as? [String: Any],
              let result = object["result"] else {
            throw CoreError(code: "malformed", message: "Missing result")
        }
        let resultData = try JSONSerialization.data(withJSONObject: result, options: [.fragmentsAllowed])
        return try JSONDecoder().decode(type, from: resultData)
    }
}
