import Foundation

// MARK: - YouTube link (get-youtube-info -> caption chooser -> add-youtube-link)

/// One entry of `captionTracks` in Go's `GetYouTubeInfo` result. Every field is optional because the
/// web falls back to placeholders for missing ones.
struct YouTubeCaptionTrack: Decodable, Equatable, Sendable {
    var languageCode: String?
    var label: String?
    var isAuto: Bool?
    var vssId: String?
}

struct YouTubeVideoInfo: Decodable, Equatable, Sendable {
    var title: String?
    var captionTracks: [YouTubeCaptionTrack]

    init(title: String?, captionTracks: [YouTubeCaptionTrack]) {
        self.title = title
        self.captionTracks = captionTracks
    }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        title = try container.decodeIfPresent(String.self, forKey: .title)
        captionTracks = try container.decodeIfPresent([YouTubeCaptionTrack].self, forKey: .captionTracks) ?? []
    }

    private enum CodingKeys: String, CodingKey { case title, captionTracks }

    /// The chooser opens only when the video has caption tracks (`buildYouTubeAddPayload`).
    var needsCaptionChoice: Bool { !captionTracks.isEmpty }

    /// 自動選択 and 字幕を使用しない first, then one entry per track (`promptYouTubeCaptionSelection`).
    var captionChoices: [YouTubeCaptionChoice] {
        [.auto, .none] + captionTracks.map { .track($0) }
    }
}

enum YouTubeCaptionChoice: Equatable, Sendable {
    case auto, none, track(YouTubeCaptionTrack)

    var label: String {
        switch self {
        case .auto: "🔤 自動選択（推奨）"
        case .none: "🚫 字幕を使用しない"
        case .track(let track):
            "[\(track.languageCode ?? "unknown")] \(track.label ?? "Unknown")  (\(track.isAuto == true ? "自動生成" : "字幕"))"
        }
    }
}

/// The `add-youtube-link` payload of the web UI, plus `registrationMode: embed` (the native app only
/// registers official-embed links). Go reads `captionMode`, `captionLanguageCode` and `captionVssId`.
struct YouTubeAddPayload: Encodable, Equatable, Sendable {
    let url: String
    let captionMode: String
    let captionLanguageCode: String?
    let captionVssId: String?
    let registrationMode = "embed"

    init(url: String, choice: YouTubeCaptionChoice) {
        self.url = url
        switch choice {
        case .auto:
            captionMode = "auto"; captionLanguageCode = nil; captionVssId = nil
        case .none:
            captionMode = "none"; captionLanguageCode = nil; captionVssId = nil
        case .track(let track):
            captionMode = "language"
            captionLanguageCode = track.languageCode ?? ""
            captionVssId = track.vssId ?? ""
        }
    }
}

enum YouTubeURLInput {
    /// The modal's text without surrounding blanks; `nil` when nothing is left.
    static func trimmed(_ raw: String) -> String? {
        let text = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        return text.isEmpty ? nil : text
    }
}

// MARK: - Network folder

/// macOS has no UNC paths: a network share is a folder under `/Volumes`, so the path must be absolute
/// and an existing directory before it goes to `ScanLibrary`.
enum NetworkFolderPath {
    enum Failure: Error, Equatable {
        case empty, notAbsolute, missing(String), notDirectory(String)

        var message: String {
            switch self {
            case .empty: "フォルダのパスを入力してください。"
            case .notAbsolute: "/Volumes/共有名/フォルダ の形式で指定してください。"
            case .missing(let path): "フォルダが見つかりません: \(path)"
            case .notDirectory(let path): "フォルダではありません: \(path)"
            }
        }
    }

    /// `isDirectory` returns nil when the path does not exist.
    static func validate(_ raw: String, isDirectory: (String) -> Bool?) -> Result<String, Failure> {
        let path = (raw.trimmingCharacters(in: .whitespacesAndNewlines) as NSString).expandingTildeInPath
        if path.isEmpty { return .failure(.empty) }
        guard path.hasPrefix("/") else { return .failure(.notAbsolute) }
        guard let directory = isDirectory(path) else { return .failure(.missing(path)) }
        return directory ? .success(path) : .failure(.notDirectory(path))
    }

    static func fileSystemIsDirectory(_ path: String) -> Bool? {
        var isDirectory: ObjCBool = false
        guard FileManager.default.fileExists(atPath: path, isDirectory: &isDirectory) else { return nil }
        return isDirectory.boolValue
    }
}

// MARK: - YouTube playlist import

/// `youtube-playlist-import-progress` (1-based).
struct PlaylistImportProgress: Decodable, Equatable, Sendable {
    var current: Int
    var total: Int
    var title: String

    var text: String {
        let head = "取り込み中 \(current)/\(total)"
        return title.isEmpty ? head : "\(head) — \(title)"
    }
}

/// The result of Go's `ImportYouTubePlaylist`.
struct PlaylistImportResult: Decodable, Equatable, Sendable {
    struct Skipped: Decodable, Equatable, Sendable { var title: String; var reason: String }

    var playlistName: String
    var total: Int
    var added: Int
    var updated: Int
    var skipped: [Skipped]

    init(playlistName: String, total: Int, added: Int, updated: Int, skipped: [Skipped]) {
        self.playlistName = playlistName
        self.total = total
        self.added = added
        self.updated = updated
        self.skipped = skipped
    }

    init(from decoder: Decoder) throws {
        let container = try decoder.container(keyedBy: CodingKeys.self)
        playlistName = try container.decode(String.self, forKey: .playlistName)
        total = try container.decode(Int.self, forKey: .total)
        added = try container.decode(Int.self, forKey: .added)
        updated = try container.decode(Int.self, forKey: .updated)
        skipped = try container.decodeIfPresent([Skipped].self, forKey: .skipped) ?? []
    }

    private enum CodingKeys: String, CodingKey { case playlistName, total, added, updated, skipped }

    static let maxListedSkipped = 3

    /// One line, then the skipped entries (up to three) with the reason Go gave.
    var summary: String {
        let skippedPart = skipped.isEmpty ? "" : "・スキップ \(skipped.count)"
        var lines = ["プレイリスト「\(playlistName)」を取り込みました（追加 \(added)・更新 \(updated)\(skippedPart) / 全 \(total) 曲）。"]
        lines += skipped.prefix(Self.maxListedSkipped).map { "・\($0.title) — \($0.reason)" }
        if skipped.count > Self.maxListedSkipped { lines.append("ほか \(skipped.count - Self.maxListedSkipped) 件") }
        return lines.joined(separator: "\n")
    }
}
