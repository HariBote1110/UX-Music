import AppKit
import Foundation

struct CoreEvent: Sendable {
    let name: String
    let data: Data
    func decode<Value: Decodable>(_ type: Value.Type) throws -> Value {
        try JSONDecoder().decode(type, from: data)
    }
    var isNativeTrayShow: Bool { name == "native-tray-show" }
    var isNativeTrayQuit: Bool { name == "native-tray-quit" }
    func queueState() throws -> QueueState? { name == "queue-state-changed" ? try decode(QueueState.self) : nil }
    func queueAdvanced() throws -> QueueAdvanced? { name == "queue-advanced" ? try decode(QueueAdvanced.self) : nil }
    func loadLibrary() throws -> JSONValue? { name == "load-library" ? try decode(JSONValue.self) : nil }
    func scanComplete() throws -> JSONValue? { name == "scan-complete" ? try decode(JSONValue.self) : nil }
    func playlistsUpdated() throws -> JSONValue? { name == "playlists-updated" ? try decode(JSONValue.self) : nil }
    func playCounts() -> [String: Int]? { name == "play-counts-updated" ? PlayCounts.parse(data) : nil }
    /// How many lyrics files a drop copied (`lyrics-added-notification`).
    func lyricsAddedCount() -> Int? { name == "lyrics-added-notification" ? LyricsDropFeedback.count(from: data) : nil }
    /// Go's `show-notification` carries a plain string (the web's `showNotification`).
    func notificationMessage() -> String? { name == "show-notification" ? (try? decode(String.self)) : nil }
    func playlistImportProgress() -> PlaylistImportProgress? {
        name == "youtube-playlist-import-progress" ? try? decode(PlaylistImportProgress.self) : nil
    }
    /// The queue item Go wants played as an official YouTube embed.
    func queuePlayEmbed() -> QueueItem? { name == "queue-play-embed" ? try? decode(QueueItem.self) : nil }
    func embedCommand() -> EmbedCommandEvent? { name == "embed-command" ? try? decode(EmbedCommandEvent.self) : nil }
    func lanStatus() -> LANServerStatus? { name == "lan-server-status" ? try? decode(LANServerStatus.self) : nil }
    func syncAutoResult() -> SyncAutoResult? { name == "ux-sync-auto-result" ? payload.flatMap(UXSync.autoResult) : nil }
    func syncTransferProgress() -> SyncTransferProgress? { name == "ux-sync-transfer-progress" ? payload.flatMap(UXSync.transferProgress) : nil }
    func syncTrackDownload() -> SyncTrackDownload? { name == "sync-track-download" ? SyncTrackDownload.parse(data) : nil }
    func mtpConnected() -> MTPConnection? { name == "mtp-device-connected" ? MTPConnection.parse(data: data) : nil }
    var isMTPDisconnected: Bool { name == "mtp-device-disconnected" }
    func mtpProgress() -> MTPProgressEvent? {
        guard let direction = mtpDirection(of: "progress"), let progress = MTPTransferProgress.parse(data) else { return nil }
        return MTPProgressEvent(direction: direction, progress: progress)
    }
    func mtpPreprocess() -> MTPPreprocessEvent? {
        guard let direction = mtpDirection(of: "preprocess"), let count = MTPPreprocess.count(from: data) else { return nil }
        return MTPPreprocessEvent(direction: direction, count: count)
    }
    func normalizeResult() -> NormalizeWorkerResult? { name == "normalize-worker-result" ? NormalizeWorkerResult.parse(data) : nil }
    func normalizeFinished() -> NormalizeJobFinished? { name == "normalize-job-finished" ? NormalizeJobFinished.parse(data) : nil }
    func metadataProgress() -> MetadataProgress? { name == "song-metadata-progress" ? MetadataProgress.parse(data) : nil }
    func cdRipProgress() -> CDRipProgressEvent? { name == "rip-progress" ? CDRipProgressEvent.parse(data) : nil }
    /// Either end-of-rip event means songs were written to the library.
    var isCDRipFinished: Bool { name == "cd-rip-finished" || name == "cd-rip-complete" }
    private func mtpDirection(of kind: String) -> MTPDirection? {
        switch name {
        case "mtp-upload-\(kind)": .upload
        case "mtp-download-\(kind)": .download
        default: nil
        }
    }
    private var payload: JSONValue? { try? decode(JSONValue.self) }
}

@MainActor
final class CoreEvents {
    private var listeners: [UUID: AsyncStream<CoreEvent>.Continuation] = [:]
    /// The core starts in the app delegate, before `AppModel.start()` subscribes; events in that gap
    /// are kept and replayed to the first stream so none is lost.
    private var earlyEvents: [CoreEvent]? = []
    private static let earlyEventLimit = 200
    func stream() -> AsyncStream<CoreEvent> {
        let id = UUID()
        return AsyncStream { continuation in
            listeners[id] = continuation
            for event in earlyEvents ?? [] { continuation.yield(event) }
            earlyEvents = nil
            continuation.onTermination = { @Sendable _ in Task { @MainActor in self.listeners.removeValue(forKey: id) } }
        }
    }
    func emit(_ event: CoreEvent) {
        for listener in listeners.values { listener.yield(event) }
        if earlyEvents != nil, earlyEvents!.count < Self.earlyEventLimit { earlyEvents!.append(event) }
        switch event.name {
        case "native-tray-show":
            NSApp.activate(ignoringOtherApps: true)
            NSApp.windows.first?.makeKeyAndOrderFront(nil)
        case "native-tray-quit":
            UXCore.shared.shutdown()
            NSApp.terminate(nil)
        default: break
        }
    }
}
