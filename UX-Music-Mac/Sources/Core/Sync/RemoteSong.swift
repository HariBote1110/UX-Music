import Foundation

extension Song {
    /// A song of another device's catalogue: it plays after Go has downloaded it (`syncAvailability: "remote"`).
    var isRemote: Bool { syncAvailability == "remote" }
}

/// How remote catalogue songs look in a list (`remoteAvailabilityBadgeText`, `resolveSongArtworkForList` in `element-factory.ts`).
enum RemoteSongPresentation {
    static let badge = "DL可能"
    static let downloadingBadge = "取得中"

    static func badgeText(for song: Song, isDownloading: Bool = false) -> String? {
        guard song.isRemote else { return nil }
        return isDownloading ? downloadingBadge : badge
    }

    /// Remote songs have no artwork of their own: nil makes the list draw the placeholder.
    static func artworkID(for song: Song) -> String? {
        song.isRemote ? nil : song.artworkId
    }
}

/// `sync-track-download`, which Go emits around the download a remote song's playback waits for.
struct SyncTrackDownload: Equatable, Sendable {
    enum State: String, Sendable { case started, done, failed }
    var songId: String
    var title: String
    var state: State
    var localSongId: String?
    var error: String?

    static func parse(_ data: Data) -> SyncTrackDownload? {
        guard case .object(let fields)? = try? JSONDecoder().decode(JSONValue.self, from: data) else { return nil }
        func text(_ key: String) -> String? {
            if case .string(let value)? = fields[key] { return value }
            return nil
        }
        guard let songId = text("songId"), !songId.isEmpty, let state = text("state").flatMap(State.init(rawValue:)) else { return nil }
        return SyncTrackDownload(songId: songId, title: text("title") ?? "", state: state,
                                 localSongId: text("localSongId").flatMap { $0.isEmpty ? nil : $0 }, error: text("error").flatMap { $0.isEmpty ? nil : $0 })
    }
}

/// Which remote songs are being downloaded, and what the toast should say. A failure shows nothing of its own:
/// Go emits `show-notification` for it, so the app only withdraws its progress notice.
struct SyncDownloadTracker: Equatable, Sendable {
    enum Effect: Equatable, Sendable {
        case none
        case showProgress(String)
        case showDone(String)
        case withdrawProgress
    }

    private(set) var downloadingIDs = Set<String>()

    func isDownloading(_ songID: String) -> Bool { downloadingIDs.contains(songID) }

    mutating func apply(_ event: SyncTrackDownload) -> Effect {
        let title = event.title.trimmingCharacters(in: .whitespacesAndNewlines)
        let name = title.isEmpty ? "曲" : title
        switch event.state {
        case .started:
            downloadingIDs.insert(event.songId)
            return .showProgress("ダウンロード中: \(name)")
        case .done:
            downloadingIDs.remove(event.songId)
            return .showDone("ダウンロードしました: \(name)")
        case .failed:
            downloadingIDs.remove(event.songId)
            return .withdrawProgress
        }
    }
}
