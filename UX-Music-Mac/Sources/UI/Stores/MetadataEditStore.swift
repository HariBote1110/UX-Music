import Foundation
import Observation

/// What Go does for 情報を編集. The app uses `CoreMetadataBackend`; tests and the debug harness stand in for it.
@MainActor
protocol MetadataEditBackend {
    func snapshot(songIDs: [String]) async throws -> MetadataSnapshot
    func update(_ request: SongMetadataUpdateRequest) async throws -> SongMetadataResult
    func reloadTags(songIDs: [String]) async throws -> SongMetadataResult
    /// The app's own open panel (Go's dialogs need the Wails window); nil when cancelled.
    func chooseArtwork() -> String?
}

struct CoreMetadataBackend: MetadataEditBackend {
    private let client = CoreClient()

    func snapshot(songIDs: [String]) async throws -> MetadataSnapshot { try await client.getSongMetadata(songIDs) }
    func update(_ request: SongMetadataUpdateRequest) async throws -> SongMetadataResult { try await client.updateSongMetadata(request) }
    func reloadTags(songIDs: [String]) async throws -> SongMetadataResult { try await client.reloadSongTagsFromFile(songIDs) }
    func chooseArtwork() -> String? { CDArtworkPicker.choose() }
}

/// The state of the 情報を編集 sheet. Go owns the library; the store holds the draft until 保存, sends only the changes and
/// keeps the sheet open when some songs failed.
@MainActor
@Observable
final class MetadataEditStore {
    enum Phase: Equatable { case loading, ready, saving, failedToLoad(String) }

    let songIDs: [String]
    let title: String
    private(set) var phase = Phase.loading
    private(set) var entries: [SongMetadataEntry] = []
    var draft = MetadataDraft(entries: [])
    private(set) var progress: MetadataProgress?
    private(set) var failures: [SongMetadataFailure] = []
    private(set) var errorMessage: String?
    private(set) var isConfirmingDiscard = false
    /// After a partial failure a new save goes to the songs that failed only.
    @ObservationIgnored private var pendingIDs: [String]
    /// The library's cover of each song, for when Go's snapshot does not name one.
    @ObservationIgnored private let artworkIDs: [String: String]

    @ObservationIgnored private let backend: MetadataEditBackend
    @ObservationIgnored var onClose: (@MainActor () -> Void)?
    @ObservationIgnored var notify: (@MainActor (String) -> Void)?

    init(songIDs: [String], title: String, artworkIDs: [String: String] = [:], backend: MetadataEditBackend) {
        self.songIDs = songIDs
        self.artworkIDs = artworkIDs
        self.title = title
        self.backend = backend
        pendingIDs = songIDs
    }

    var hasMismatch: Bool { entries.contains { !$0.mismatch.isEmpty || $0.artworkMismatch } }

    /// The cover shared by every song, or nil when they differ or none has one.
    var commonArtworkID: String? {
        let ids = Set(entries.map { $0.artworkID ?? "" })
        guard ids.count == 1, let id = ids.first, !id.isEmpty else { return nil }
        return id
    }
    var hasMixedArtwork: Bool { Set(entries.map { $0.artworkID ?? "" }).count > 1 }
    var isBusy: Bool { phase == .saving || phase == .loading }
    /// Re-reading the file's tags replaces the library values, so it waits until the draft is saved or reverted.
    var canReloadFromFile: Bool { phase == .ready && !draft.hasChanges && hasMismatch }
    var canSave: Bool { phase == .ready && draft.canSave }
    var retryCount: Int { failures.isEmpty ? 0 : pendingIDs.count }

    func load() async {
        phase = .loading
        do {
            let snapshot = try await backend.snapshot(songIDs: songIDs)
            apply(snapshot)
            phase = .ready
        } catch {
            phase = .failedToLoad(error.localizedDescription)
        }
    }

    private func apply(_ snapshot: MetadataSnapshot) {
        entries = snapshot.entries.map { entry in
            var entry = entry
            if entry.artworkID == nil { entry.artworkID = artworkIDs[entry.songID] }
            return entry
        }
        draft = MetadataDraft(entries: entries)
    }

    // MARK: Saving

    func save() async {
        guard canSave else { return }
        phase = .saving
        progress = nil
        errorMessage = nil
        let request = draft.request(songIDs: pendingIDs)
        defer { progress = nil }
        do {
            let result = try await backend.update(request)
            failures = result.failed
            if result.failed.isEmpty {
                notify?(MetadataEditWording.summary(result))
                phase = .ready
                onClose?()
            } else {
                pendingIDs = result.failed.map(\.songID)
                notify?(MetadataEditWording.summary(result))
                phase = .ready
            }
        } catch {
            errorMessage = error.localizedDescription
            notify?("情報を更新できませんでした: \(error.localizedDescription)")
            phase = .ready
        }
    }

    func handle(progress event: MetadataProgress) {
        guard phase == .saving else { return }
        progress = event
    }

    // MARK: Cancelling

    /// Esc / キャンセル: closes at once when nothing is unsaved, otherwise asks first. Asking twice backs out of the question.
    func requestCancel() {
        guard phase != .saving else { return }
        if isConfirmingDiscard { isConfirmingDiscard = false; return }
        if draft.hasChanges { isConfirmingDiscard = true } else { onClose?() }
    }

    func keepEditing() { isConfirmingDiscard = false }

    func discard() {
        isConfirmingDiscard = false
        onClose?()
    }

    // MARK: Artwork

    func chooseArtwork() {
        if let path = backend.chooseArtwork() { draft.artwork = .replace(path: path) }
    }

    /// Takes the first image among the dropped files.
    func dropArtwork(paths: [String]) {
        guard let path = paths.first(where: Self.isImage) else {
            notify?(MetadataEditWording.notAnImage)
            return
        }
        draft.artwork = .replace(path: path)
    }

    nonisolated static func isImage(_ path: String) -> Bool {
        ["jpg", "jpeg", "png", "gif", "bmp", "tif", "tiff", "webp", "heic"].contains((path as NSString).pathExtension.lowercased())
    }

    // MARK: File tags

    func reloadFromFile() async {
        guard canReloadFromFile else { return }
        phase = .saving
        defer { if phase == .saving { phase = .ready } }
        do {
            let result = try await backend.reloadTags(songIDs: songIDs)
            apply(try await backend.snapshot(songIDs: songIDs))
            failures = result.failed
            notify?(result.failed.isEmpty ? MetadataEditWording.tagsReloaded : MetadataEditWording.summary(result))
        } catch {
            notify?("ファイルのタグを読み込めませんでした: \(error.localizedDescription)")
        }
    }
}
