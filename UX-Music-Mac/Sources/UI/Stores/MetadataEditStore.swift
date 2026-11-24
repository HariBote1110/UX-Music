import Foundation
import Observation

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
    private(set) var failures: [SongMetadataFailure] = []
    private(set) var errorMessage: String?
    private(set) var isConfirmingDiscard = false
    /// After a partial failure a new save goes to the songs that failed only.
    @ObservationIgnored private var pendingIDs: [String]
    /// The library revision the sheet was read at, moved on by each save.
    @ObservationIgnored private var revision = ""

    @ObservationIgnored private let backend: MetadataEditBackend
    @ObservationIgnored var onClose: (@MainActor () -> Void)?
    @ObservationIgnored var notify: (@MainActor (String) -> Void)?

    init(songIDs: [String], title: String, backend: MetadataEditBackend) {
        self.songIDs = songIDs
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
    /// The songs the sheet says failed; after a save that is the pending subset, after a tag reload it is
    /// the reload's own failures (the two lists are the same only for a save).
    var retryCount: Int { failures.count }

    func load() async {
        phase = .loading
        do {
            apply(try await backend.snapshot(songIDs: songIDs))
            phase = .ready
        } catch {
            phase = .failedToLoad(error.localizedDescription)
        }
    }

    private func apply(_ snapshot: MetadataSnapshot) {
        revision = snapshot.revision
        entries = snapshot.entries
        draft = MetadataDraft(entries: entries)
    }

    // MARK: Saving

    func save() async {
        guard canSave else { return }
        phase = .saving
        errorMessage = nil
        let request = draft.request(songIDs: pendingIDs, expectedRevision: revision)
        do {
            let result = try await backend.update(request)
            if let revision = result.revision { self.revision = revision }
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

    /// The system file choice, through Go. Cancelling changes nothing.
    func chooseArtwork() async {
        do {
            if let grant = try await backend.chooseArtwork() { draft.artwork = .replace(grant) }
        } catch {
            notify?("画像を選べませんでした: \(error.localizedDescription)")
        }
    }

    /// Takes the first image among the dropped files.
    func dropArtwork(paths: [String]) async {
        guard let path = paths.first(where: Self.isImage) else {
            notify?(MetadataEditWording.notAnImage)
            return
        }
        do {
            draft.artwork = .replace(try await backend.grantDroppedArtwork(path: path))
        } catch {
            notify?("画像を読み込めませんでした: \(error.localizedDescription)")
        }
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
            // The sheet was rebuilt from a snapshot of every selected song, so a later save covers them
            // all again; the failed subset of an earlier save no longer applies.
            pendingIDs = songIDs
            notify?(result.failed.isEmpty ? MetadataEditWording.tagsReloaded : MetadataEditWording.summary(result))
        } catch {
            notify?("ファイルのタグを読み込めませんでした: \(error.localizedDescription)")
        }
    }
}
