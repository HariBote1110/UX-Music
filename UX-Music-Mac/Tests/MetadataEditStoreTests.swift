import Foundation
import Testing
@testable import UX_Music

@MainActor
private final class FakeMetadataBackend: MetadataEditBackend {
    var snapshotResult: Result<MetadataSnapshot, Error> = .success(MetadataSnapshot(revision: "7", entries: []))
    var updateResults: [Result<SongMetadataResult, Error>] = []
    var reloadResult: Result<SongMetadataResult, Error> = .success(SongMetadataResult(updated: [], libraryOnly: [], failed: []))
    var artworkGrant: ArtworkGrant?
    /// Runs inside `update`, before it returns: the place to change the sheet while a save is in flight.
    var duringUpdate: (@MainActor () -> Void)?

    private(set) var snapshotCalls: [[String]] = []
    private(set) var updates: [SongMetadataUpdateRequest] = []
    private(set) var reloads: [[String]] = []

    func snapshot(songIDs: [String]) async throws -> MetadataSnapshot { snapshotCalls.append(songIDs); return try snapshotResult.get() }
    func update(_ request: SongMetadataUpdateRequest) async throws -> SongMetadataResult {
        updates.append(request)
        duringUpdate?()
        return try (updateResults.isEmpty ? .success(SongMetadataResult(updated: request.songIDs, libraryOnly: [], failed: [])) : updateResults.removeFirst()).get()
    }
    func reloadTags(songIDs: [String]) async throws -> SongMetadataResult { reloads.append(songIDs); return try reloadResult.get() }
    func chooseArtwork() async throws -> ArtworkGrant? { artworkGrant }
    func grantDroppedArtwork(path: String) async throws -> ArtworkGrant {
        ArtworkGrant(id: "d1", name: (path as NSString).lastPathComponent)
    }
}

private struct Boom: LocalizedError {
    let text: String
    var errorDescription: String? { text }
}

@MainActor
private final class Outcomes {
    var closed = 0
    var notices: [String] = []
}

@MainActor
private func makeStore(_ ids: [String] = ["a", "b"], entries: [SongMetadataEntry]? = nil) -> (MetadataEditStore, FakeMetadataBackend, Outcomes) {
    let backend = FakeMetadataBackend()
    backend.snapshotResult = .success(MetadataSnapshot(revision: "7", entries: entries ?? ids.map { metadataEntry($0, title: "T\($0)", values: [.artist: "Band"]) }))
    let outcomes = Outcomes()
    let store = MetadataEditStore(songIDs: ids, title: "Sheet", backend: backend)
    store.onClose = { outcomes.closed += 1 }
    store.notify = { outcomes.notices.append($0) }
    return (store, backend, outcomes)
}

@MainActor
struct MetadataEditStoreTests {
    @Test func loadingFillsTheDraftFromTheSnapshot() async {
        let (store, backend, _) = makeStore()
        #expect(store.phase == .loading)
        await store.load()
        #expect(store.phase == .ready)
        #expect(backend.snapshotCalls == [["a", "b"]])
        #expect(store.draft.text(.artist) == "Band")
        #expect(store.draft.isMixed(.title))
    }

    @Test func aFailedLoadSaysWhyAndCannotSave() async {
        let (store, backend, _) = makeStore()
        backend.snapshotResult = .failure(Boom(text: "未対応"))
        await store.load()
        #expect(store.phase == .failedToLoad("未対応"))
        await store.save()
        #expect(backend.updates.isEmpty)
    }

    @Test func savingSendsOnlyTheChangesAndClosesWithAToast() async {
        let (store, backend, outcomes) = makeStore()
        await store.load()
        store.draft.setText("Group", for: .artist)
        await store.save()
        #expect(backend.updates.count == 1)
        #expect(backend.updates[0].songIDs == ["a", "b"])
        #expect(backend.updates[0].expectedRevision == "7")
        #expect(backend.updates[0].fields == ["artist": "Group"])
        #expect(outcomes.closed == 1)
        #expect(outcomes.notices == ["2曲の情報を更新しました。"])
        #expect(store.phase == .ready)
    }

    @Test func savingWithNothingChangedOrAnInvalidFieldSendsNothing() async {
        let (store, backend, outcomes) = makeStore()
        await store.load()
        await store.save()
        store.draft.setText("0", for: .trackNumber)
        await store.save()
        #expect(backend.updates.isEmpty && outcomes.closed == 0)
    }

    @Test func libraryOnlySongsAreMentionedInTheToast() async {
        let (store, backend, outcomes) = makeStore()
        await store.load()
        store.draft.setText("X", for: .title)
        backend.updateResults = [.success(SongMetadataResult(updated: ["a"], libraryOnly: ["b"], failed: []))]
        await store.save()
        #expect(outcomes.notices == ["2曲の情報を更新しました（1曲は UX Music の中だけで変更）。"])
    }

    @Test func aPartialFailureKeepsTheSheetOpenAndListsTheFailures() async {
        let (store, backend, outcomes) = makeStore(["a", "b", "c"])
        await store.load()
        store.draft.setText("X", for: .album)
        let failure = SongMetadataFailure(songID: "b", title: "Tb", error: "ファイルを書き込めません")
        backend.updateResults = [.success(SongMetadataResult(updated: ["a", "c"], libraryOnly: [], failed: [failure]))]
        await store.save()
        #expect(outcomes.closed == 0)
        #expect(store.failures == [failure])
        #expect(outcomes.notices == ["2曲を更新し、1曲は失敗しました。"])
        #expect(store.phase == .ready)
        #expect(store.draft.isEdited(.album))
    }

    @Test func retryingAfterAPartialFailureTargetsOnlyTheFailedSongs() async {
        let (store, backend, outcomes) = makeStore(["a", "b", "c"])
        await store.load()
        store.draft.setText("X", for: .album)
        backend.updateResults = [.success(SongMetadataResult(updated: ["a", "c"], libraryOnly: [],
                                                             failed: [SongMetadataFailure(songID: "b", title: "Tb", error: "busy")]))]
        await store.save()
        await store.save()
        #expect(backend.updates.map(\.songIDs) == [["a", "b", "c"], ["b"]])
        #expect(store.failures.isEmpty)
        #expect(outcomes.closed == 1)
    }

    @Test func aRetryQuotesTheRevisionTheLastSaveLeftBehind() async {
        let (store, backend, _) = makeStore(["a", "b"])
        await store.load()
        store.draft.setText("X", for: .album)
        backend.updateResults = [.success(SongMetadataResult(updated: ["a"], libraryOnly: [],
                                                             failed: [SongMetadataFailure(songID: "b", title: "Tb", error: "busy")], revision: "8"))]
        await store.save()
        await store.save()
        #expect(backend.updates.map(\.expectedRevision) == ["7", "8"])
    }

    @Test func aTotalFailureKeepsEverythingAndSaysWhy() async {
        let (store, backend, outcomes) = makeStore(["a"])
        await store.load()
        store.draft.setText("X", for: .title)
        backend.updateResults = [.failure(Boom(text: "メタデータ編集に未対応です"))]
        await store.save()
        #expect(outcomes.closed == 0)
        #expect(store.errorMessage == "メタデータ編集に未対応です")
        #expect(outcomes.notices == ["情報を更新できませんでした: メタデータ編集に未対応です"])
        #expect(store.phase == .ready)
    }

    @Test func cancellingDuringASaveIsIgnored() async {
        let (store, backend, outcomes) = makeStore()
        await store.load()
        store.draft.setText("X", for: .title)
        backend.duringUpdate = { store.requestCancel() }
        await store.save()
        #expect(outcomes.closed == 1) // only the successful save closed it
        #expect(!store.isConfirmingDiscard)
    }

    // MARK: Cancelling

    @Test func cancellingWithoutChangesClosesAtOnce() async {
        let (store, _, outcomes) = makeStore()
        await store.load()
        store.requestCancel()
        #expect(outcomes.closed == 1 && !store.isConfirmingDiscard)
    }

    @Test func cancellingWithChangesAsksFirst() async {
        let (store, _, outcomes) = makeStore()
        await store.load()
        store.draft.setText("X", for: .title)
        store.requestCancel()
        #expect(store.isConfirmingDiscard && outcomes.closed == 0)
        store.requestCancel() // Esc again backs out of the question
        #expect(!store.isConfirmingDiscard && outcomes.closed == 0)
        store.requestCancel()
        store.discard()
        #expect(outcomes.closed == 1)
    }

    @Test func anArtworkChangeCountsAsUnsaved() async {
        let (store, _, _) = makeStore()
        await store.load()
        store.draft.artwork = .remove
        store.requestCancel()
        #expect(store.isConfirmingDiscard)
    }

    // MARK: Artwork and file tags

    @Test func choosingArtworkSetsAReplacementAndCancellingChangesNothing() async {
        let (store, backend, _) = makeStore()
        await store.load()
        await store.chooseArtwork()
        #expect(store.draft.artwork == nil)
        backend.artworkGrant = ArtworkGrant(id: "g1", name: "new.png")
        await store.chooseArtwork()
        #expect(store.draft.artwork == .replace(ArtworkGrant(id: "g1", name: "new.png")))
    }

    @Test func aDroppedImageIsGrantedAndANonImageIsRefused() async {
        let (store, _, outcomes) = makeStore()
        await store.load()
        await store.dropArtwork(paths: ["/tmp/readme.txt"])
        #expect(store.draft.artwork == nil)
        #expect(outcomes.notices == ["画像ファイルをドロップしてください。"])
        await store.dropArtwork(paths: ["/tmp/a.txt", "/tmp/cover.JPG"])
        #expect(store.draft.artwork == .replace(ArtworkGrant(id: "d1", name: "cover.JPG")))
    }

    @Test func reloadingTagsFromTheFileRefreshesTheSheet() async {
        let (store, backend, outcomes) = makeStore(["a"], entries: [metadataEntry("a", title: "Stale", mismatch: [.title])])
        await store.load()
        #expect(store.hasMismatch)
        backend.snapshotResult = .success(MetadataSnapshot(revision: "9", entries: [metadataEntry("a", title: "Fresh")]))
        backend.reloadResult = .success(SongMetadataResult(updated: ["a"], libraryOnly: [], failed: []))
        await store.reloadFromFile()
        #expect(backend.reloads == [["a"]])
        #expect(store.draft.text(.title) == "Fresh")
        #expect(!store.hasMismatch)
        #expect(outcomes.notices == ["ファイルのタグを読み込みました。"])
        #expect(outcomes.closed == 0)
    }

    @Test func reloadingIsRefusedWhileThereAreUnsavedChanges() async {
        let (store, backend, _) = makeStore(["a"], entries: [metadataEntry("a", title: "Stale", mismatch: [.title])])
        await store.load()
        store.draft.setText("X", for: .artist)
        #expect(!store.canReloadFromFile)
        await store.reloadFromFile()
        #expect(backend.reloads.isEmpty)
    }

    /// F115: reloading the tags rebuilds the sheet from a snapshot of every selected song, so a save
    /// afterwards covers them all again — not the failed subset an earlier save left behind — and the
    /// retry count follows the failures the sheet actually shows.
    @Test func reloadingTagsAfterAPartialFailureRestoresTheFullSaveTarget() async {
        let entries = ["a", "b", "c"].map { metadataEntry($0, title: "T\($0)", values: [.artist: "Band"], mismatch: [.title]) }
        let (store, backend, _) = makeStore(["a", "b", "c"], entries: entries)
        await store.load()
        store.draft.setText("Group", for: .artist)
        backend.updateResults = [.success(SongMetadataResult(updated: ["a", "c"], libraryOnly: [],
                                                             failed: [SongMetadataFailure(songID: "b", title: "Tb", error: "busy")]))]
        await store.save()
        #expect(store.retryCount == 1)
        // Undo the edit so the reload is allowed, then reload: two other songs fail the reload.
        store.draft.setText("Band", for: .artist)
        #expect(store.canReloadFromFile)
        backend.snapshotResult = .success(MetadataSnapshot(revision: "9", entries: entries))
        backend.reloadResult = .success(SongMetadataResult(updated: ["b"], libraryOnly: [],
                                                           failed: [SongMetadataFailure(songID: "a", title: "Ta", error: "busy"),
                                                                    SongMetadataFailure(songID: "c", title: "Tc", error: "busy")]))
        await store.reloadFromFile()
        #expect(store.failures.map(\.songID) == ["a", "c"])
        #expect(store.retryCount == 2)
        store.draft.setText("Group", for: .artist)
        await store.save()
        #expect(backend.updates.last?.songIDs == ["a", "b", "c"])
    }
}

struct MetadataWordingTests {
    @Test func resultSummaries() {
        func result(_ updated: Int, _ libraryOnly: Int, _ failed: Int) -> SongMetadataResult {
            SongMetadataResult(updated: (0..<updated).map { "u\($0)" }, libraryOnly: (0..<libraryOnly).map { "l\($0)" },
                               failed: (0..<failed).map { SongMetadataFailure(songID: "f\($0)", title: "", error: "") })
        }
        #expect(MetadataEditWording.summary(result(1, 0, 0)) == "1曲の情報を更新しました。")
        #expect(MetadataEditWording.summary(result(0, 1, 0)) == "1曲の情報を更新しました（1曲は UX Music の中だけで変更）。")
        #expect(MetadataEditWording.summary(result(2, 0, 3)) == "2曲を更新し、3曲は失敗しました。")
        #expect(MetadataEditWording.summary(result(0, 0, 2)) == "2曲とも更新できませんでした。")
    }

    @Test func theLibraryOnlyNotice() {
        #expect(MetadataEditWording.libraryOnlyNotice(count: 1, total: 1) == "この曲はファイルのタグを書き換えられないため、UX Music の中だけで変更します")
        #expect(MetadataEditWording.libraryOnlyNotice(count: 2, total: 2) == "これらの曲はファイルのタグを書き換えられないため、UX Music の中だけで変更します")
        #expect(MetadataEditWording.libraryOnlyNotice(count: 2, total: 5) == "5曲のうち2曲はファイルのタグを書き換えられないため、その曲は UX Music の中だけで変更します")
    }
}
