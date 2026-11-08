import Foundation

// MARK: - YouTube (resolveYouTube -> registerYouTube, importYouTubePlaylist) through the contract

enum YouTubeURLInput {
    /// The modal's text without surrounding blanks; `nil` when nothing is left.
    static func trimmed(_ raw: String) -> String? {
        let text = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        return text.isEmpty ? nil : text
    }
}

/// What adding one YouTube link produced: the library track Go returned, and the title Go resolved for it.
struct YouTubeAddOutcome: Equatable, Sendable {
    let trackID: String
    let title: String
}

/// What importing a YouTube playlist produced, as Go counted it. `skipped` lists the skipped items (named by their title, or their video id).
struct YouTubePlaylistOutcome: Equatable, Sendable {
    struct Skipped: Equatable, Sendable {
        let title: String
        let reason: String
    }

    let playlistID: String
    let playlistTitle: String
    let importedCount: Int
    let updatedCount: Int
    let skippedCount: Int
    let skipped: [Skipped]
}

enum YouTubeImportMessage {
    static let maxListedSkipped = 3

    /// Go's skip reasons in Japanese; a reason this build does not know is shown as Go wrote it.
    static func skipReasonLabel(_ raw: String) -> String {
        switch raw {
        case "private": "非公開"
        case "unavailable": "再生できない"
        case "duplicate": "重複"
        default: raw
        }
    }

    static func addedMessage(title: String, alreadyInLibrary: Bool) -> String {
        alreadyInLibrary ? "既にライブラリにあります: \(title)" : "追加しました: \(title)"
    }

    /// Go returns the existing track when a video is registered again, so a track that was in the library before is the one already there.
    static func isAlreadyInLibrary(trackID: String, knownIDs: Set<String>) -> Bool {
        knownIDs.contains(trackID)
    }

    /// One line, then the skipped entries (up to three) with their reasons.
    static func summary(_ outcome: YouTubePlaylistOutcome) -> String {
        let skippedPart = outcome.skippedCount == 0 ? "" : "・スキップ \(outcome.skippedCount)"
        var lines = ["プレイリスト「\(outcome.playlistTitle)」を取り込みました（追加 \(outcome.importedCount)・更新 \(outcome.updatedCount)\(skippedPart)）。"]
        lines += outcome.skipped.prefix(maxListedSkipped).map { "・\($0.title) — \(skipReasonLabel($0.reason))" }
        if outcome.skipped.count > maxListedSkipped { lines.append("ほか \(outcome.skipped.count - maxListedSkipped) 件") }
        return lines.joined(separator: "\n")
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
