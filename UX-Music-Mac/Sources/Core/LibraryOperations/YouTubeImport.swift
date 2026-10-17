import Foundation

struct YouTubeCaptionTrack: Decodable, Equatable, Sendable {
    var languageCode: String?
    var label: String?
    var isAuto: Bool?
    var vssId: String?
}

struct YouTubeVideoInfo: Decodable, Equatable, Sendable {
    var title: String?
    var captionTracks: [YouTubeCaptionTrack]
    var needsCaptionChoice: Bool { false }
    var captionChoices: [YouTubeCaptionChoice] { [] }
}

enum YouTubeCaptionChoice: Equatable, Sendable {
    case auto, none, track(YouTubeCaptionTrack)
    var label: String { "" }
}

struct YouTubeAddPayload: Encodable, Equatable, Sendable {
    init(url: String, choice: YouTubeCaptionChoice) {}
    func encode(to encoder: Encoder) throws {}
}

enum YouTubeURLInput {
    static func trimmed(_ raw: String) -> String? { raw }
}

enum NetworkFolderPath {
    enum Failure: Error, Equatable {
        case empty, notAbsolute, missing(String), notDirectory(String)
        var message: String { "" }
    }
    static func validate(_ raw: String, isDirectory: (String) -> Bool?) -> Result<String, Failure> { .success(raw) }
}

struct PlaylistImportProgress: Decodable, Equatable, Sendable {
    var current: Int
    var total: Int
    var title: String
    var text: String { "" }
}

struct PlaylistImportResult: Decodable, Equatable, Sendable {
    struct Skipped: Decodable, Equatable, Sendable { var title: String; var reason: String }
    var playlistName: String
    var total: Int
    var added: Int
    var updated: Int
    var skipped: [Skipped]
    var summary: String { "" }
}
