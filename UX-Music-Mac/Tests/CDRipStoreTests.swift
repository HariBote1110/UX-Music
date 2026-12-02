import Foundation
import Testing
@testable import UX_Music

private struct Boom: LocalizedError {
    let text: String
    var errorDescription: String? { text }
}

@MainActor
private final class FakeCDBackend: CDRipBackend {
    var scanResult: Result<[CDTrack], Error> = .success([])
    /// Consumed first, one per scan; `scanResult` answers once it is empty.
    var scanQueue: [Result<[CDTrack], Error>] = []
    var tocResult: Result<[CDCandidate], Error> = .success([])
    var textResult: Result<[CDCandidate], Error> = .success([])
    var vocaResult: Result<[CDCandidate], Error> = .success([])
    var applyResult: Result<CDMetadataResult, Error> = .failure(Boom(text: "unset"))
    var ripResult: Result<CDRipResult, Error> = .success(CDRipResult(count: 0, outputDir: nil, failed: [], cancelled: false, artworkWarning: nil))
    var ejectError: Error?
    var artworkPath: String?
    var saved: CDRipFormat?
    /// Runs inside `startRip`, before it returns: the place to deliver Go's events.
    var duringRip: (@MainActor () -> Void)?
    /// Runs inside `applyMetadata`, awaited before it returns: the place to change the disc mid-apply.
    var duringApply: (@MainActor () async -> Void)?
    /// Runs inside `searchText` / `searchVocaDB`, awaited before returning the result.
    var duringTextSearch: (@MainActor (String) async throws -> [CDCandidate])?
    var duringVocaSearch: (@MainActor (String) async throws -> [CDCandidate])?

    private(set) var scanCount = 0
    private(set) var appliedTracks: [[CDTrack]] = []
    private(set) var appliedIDs: [String] = []
    private(set) var vocaAppliedIDs: [String] = []
    private(set) var queries: [String] = []
    private(set) var requests: [CDRipRequest] = []
    private(set) var cancelCount = 0
    private(set) var ejectCount = 0
    private(set) var savedFormats: [CDRipFormat] = []

    func scan() async throws -> [CDTrack] {
        scanCount += 1
        if !scanQueue.isEmpty { return try scanQueue.removeFirst().get() }
        return try scanResult.get()
    }
    func searchTOC(_ tracks: [CDTrack]) async throws -> [CDCandidate] { try tocResult.get() }
    func searchText(_ query: String) async throws -> [CDCandidate] {
        queries.append(query)
        if let duringTextSearch { return try await duringTextSearch(query) }
        return try textResult.get()
    }
    func searchVocaDB(_ query: String) async throws -> [CDCandidate] {
        queries.append("voca:" + query)
        if let duringVocaSearch { return try await duringVocaSearch(query) }
        return try vocaResult.get()
    }
    func applyMetadata(tracks: [CDTrack], releaseID: String) async throws -> CDMetadataResult {
        appliedTracks.append(tracks); appliedIDs.append(releaseID)
        await duringApply?()
        return try applyResult.get()
    }
    func applyVocaDBMetadata(tracks: [CDTrack], releaseID: String) async throws -> CDMetadataResult {
        appliedTracks.append(tracks); vocaAppliedIDs.append(releaseID); return try applyResult.get()
    }
    func startRip(_ request: CDRipRequest) async throws -> CDRipResult {
        requests.append(request)
        duringRip?()
        // Let tasks the hook queued (a second start, a rescan, an eject) run while the rip is still going.
        await Task.yield()
        return try ripResult.get()
    }
    func cancelRip() async throws { cancelCount += 1 }
    func eject() async throws { ejectCount += 1; if let ejectError { throw ejectError } }
    func chooseArtwork() -> String? { artworkPath }
    func savedFormat() -> CDRipFormat? { saved }
    func saveFormat(_ format: CDRipFormat) { savedFormats.append(format) }
}

private let discTracks = (1...4).map { CDTrack(number: $0, title: "Track \($0)", artist: "", album: "", sectors: 75 * 200) }

private func candidate(_ id: String, title: String = "Album") -> CDCandidate {
    CDCandidate(id: id, title: title, artist: "Artist", date: "2020-01-01", year: 2020, artwork: nil)
}

private func metadata(album: String = "Album", artist: String = "Artist", artwork: String? = nil, year: Int? = nil, count: Int = 4) -> CDMetadataResult {
    CDMetadataResult(tracks: (1...count).map { CDTrack(number: $0, title: "Name \($0)", artist: artist, album: album, sectors: 75 * 200, year: year) },
                     album: album, artist: artist, artwork: artwork, year: year)
}

@MainActor private final class Notices { var items: [CDRipNotice] = [] }

@MainActor
private func makeStore(_ backend: FakeCDBackend = FakeCDBackend()) -> (CDRipStore, FakeCDBackend, Notices) {
    let store = CDRipStore(backend: backend)
    let notices = Notices()
    store.notify = { notices.items.append($0) }
    return (store, backend, notices)
}

@MainActor
struct CDRipStoreScanTests {
    @Test func scanningListsEveryTrackSelected() async {
        let (store, backend, _) = makeStore()
        backend.scanResult = .success(discTracks)
        await store.scanDisc()
        #expect(store.scan == .ready)
        #expect(store.rows.map(\.track.number) == [1, 2, 3, 4])
        #expect(store.rows.allSatisfy { $0.isSelected })
    }

    @Test func noDiscIsAnEmptyStateNotAToast() async {
        let (store, backend, notices) = makeStore()
        backend.scanResult = .failure(CoreError(code: "error", message: "CD が見つかりません。ディスクを入れてから再読込してください。"))
        await store.scanDisc()
        #expect(store.scan == .unavailable("CD が見つかりません。ディスクを入れてから再読込してください。"))
        #expect(store.rows.isEmpty)
        #expect(notices.items.isEmpty)
        #expect(!store.canRip)
    }

    @Test func anEmptyTrackListIsTheSameEmptyState() async {
        let (store, backend, _) = makeStore()
        backend.scanResult = .success([])
        await store.scanDisc()
        #expect(store.scan == .unavailable(CDRipWording.noDisc))
    }

    @Test func aSingleTOCMatchIsAppliedWithoutAsking() async {
        let (store, backend, _) = makeStore()
        backend.scanResult = .success(discTracks)
        backend.tocResult = .success([candidate("mb-1")])
        backend.applyResult = .success(metadata(album: "Found", artist: "Band", year: 2020))
        await store.scanDisc()
        #expect(backend.appliedIDs == ["mb-1"])
        #expect(store.sheet == nil)
        #expect(store.album == CDAlbumInfo(title: "Found", artist: "Band", year: 2020))
        #expect(store.rows[0].track.title == "Name 1" && store.rows[0].track.album == "Found")
        #expect(store.statusMessage == "メタデータを適用しました。")
    }

    @Test func severalMatchesOpenThePickerWithTheirCandidates() async {
        let (store, backend, _) = makeStore()
        backend.scanResult = .success(discTracks)
        backend.tocResult = .success([candidate("a"), candidate("b")])
        await store.scanDisc()
        #expect(store.sheet == .metadata)
        #expect(store.tocSearch == .results([candidate("a"), candidate("b")]))
        #expect(backend.appliedIDs.isEmpty)
        #expect(store.statusMessage == "複数の候補が見つかりました。選択してください。")
    }

    @Test func noMatchLeavesAHintAndTheTracksUntouched() async {
        let (store, backend, _) = makeStore()
        backend.scanResult = .success(discTracks)
        await store.scanDisc()
        #expect(store.statusMessage == "メタデータが見つかりませんでした。手動で検索してください。")
        #expect(store.sheet == nil && store.rows[0].track.title == "Track 1")
    }

    @Test func aFailedLookupKeepsTheTracksAndSaysSo() async {
        let (store, backend, _) = makeStore()
        backend.scanResult = .success(discTracks)
        backend.tocResult = .failure(Boom(text: "offline"))
        await store.scanDisc()
        #expect(store.scan == .ready)
        #expect(store.statusMessage == "メタデータ検索中にエラーが発生しました。")
    }

    @Test func rescanningWhileRippingIsRefused() async {
        let (store, backend, _) = makeStore()
        backend.scanResult = .success(discTracks)
        await store.scanDisc()
        backend.duringRip = { Task { @MainActor in await store.scanDisc() } }
        await store.startRip()
        await Task.yield()
        #expect(backend.scanCount == 1)
    }

    @Test func enteringTheViewScansOnceAndKeepsEditsOnReturn() async {
        let (store, backend, _) = makeStore()
        backend.scanResult = .success(discTracks)
        await store.enter()
        store.setTitle(1, "Edited")
        await store.enter()
        #expect(backend.scanCount == 1)
        #expect(store.rows[0].track.title == "Edited")
    }

    @Test func enteringAfterNoDiscScansAgain() async {
        let (store, backend, _) = makeStore()
        backend.scanResult = .failure(Boom(text: "none"))
        await store.enter()
        backend.scanResult = .success(discTracks)
        await store.enter()
        #expect(store.scan == .ready && backend.scanCount == 2)
    }
}

@MainActor
struct CDRipStoreMetadataTests {
    private func readyStore() async -> (CDRipStore, FakeCDBackend, Notices) {
        let made = makeStore()
        made.1.scanResult = .success(discTracks)
        await made.0.scanDisc()
        return made
    }

    @Test func searchingByTextFillsTheListAndRemembersEmptyAndFailed() async {
        let (store, backend, _) = await readyStore()
        backend.textResult = .success([candidate("x")])
        await store.searchText("宇多田")
        #expect(store.textSearch == .results([candidate("x")]))
        #expect(backend.queries == ["宇多田"])
        backend.textResult = .success([])
        await store.searchText("zzz")
        #expect(store.textSearch == .empty)
        backend.textResult = .failure(Boom(text: "503"))
        await store.searchText("zzz")
        #expect(store.textSearch == .failed("503"))
    }

    @Test func blankQueriesDoNotSearch() async {
        let (store, backend, _) = await readyStore()
        await store.searchText("   ")
        await store.searchVocaDB("")
        #expect(backend.queries.isEmpty)
        #expect(store.textSearch == .idle && store.vocaSearch == .idle)
    }

    @Test func vocaDBHasItsOwnList() async {
        let (store, backend, _) = await readyStore()
        backend.vocaResult = .success([candidate("v1")])
        await store.searchVocaDB(" 初音ミク ")
        #expect(store.vocaSearch == .results([candidate("v1")]))
        #expect(store.textSearch == .idle)
        #expect(backend.queries == ["voca:初音ミク"])
    }

    /// F098: a rescan starts the searches and the sheet over, so the previous disc's candidates can
    /// never be applied to the disc just read.
    @Test func rescanningDropsThePreviousDiscsSearches() async {
        let (store, backend, _) = await readyStore()
        backend.textResult = .success([candidate("x")])
        backend.vocaResult = .success([candidate("v1")])
        await store.searchText("宇多田")
        await store.searchVocaDB("ミク")
        #expect(store.textSearch == .results([candidate("x")]))
        #expect(store.vocaSearch == .results([candidate("v1")]))
        await store.scanDisc()
        #expect(store.textSearch == .idle)
        #expect(store.vocaSearch == .idle)
        #expect(store.tocSearch == .idle)
        #expect(store.sheet == nil)
        #expect(store.metadataError == nil)
    }

    /// N-08: a text search that finishes after a rescan must not overwrite the new disc's empty state.
    @Test func aTextSearchFinishingAfterRescanIsDropped() async {
        let (store, backend, _) = await readyStore()
        var resumeSearch: CheckedContinuation<Void, Never>?
        backend.duringTextSearch = { _ in
            await withCheckedContinuation { resumeSearch = $0 }
            return [candidate("stale")]
        }
        let searching = Task { await store.searchText("古い曲") }
        for _ in 0..<400 where resumeSearch == nil { try? await Task.sleep(for: .milliseconds(2)) }
        await store.scanDisc()
        #expect(store.textSearch == .idle)
        resumeSearch?.resume()
        await searching.value
        #expect(store.textSearch == .idle)
    }

    /// N-08: a newer text search supersedes a slower earlier search.
    @Test func aNewerTextSearchWinsOverASlowerEarlierSearch() async {
        let (store, backend, _) = await readyStore()
        var resumeFirst: CheckedContinuation<Void, Never>?
        backend.duringTextSearch = { query in
            if query == "first" {
                await withCheckedContinuation { resumeFirst = $0 }
                return [candidate("old")]
            }
            return [candidate("new")]
        }
        let first = Task { await store.searchText("first") }
        for _ in 0..<400 where resumeFirst == nil { try? await Task.sleep(for: .milliseconds(2)) }
        await store.searchText("second")
        #expect(store.textSearch == .results([candidate("new")]))
        resumeFirst?.resume()
        await first.value
        #expect(store.textSearch == .results([candidate("new")]))
    }

    /// N-08: a VocaDB search returning after the disc disappears must not repopulate candidates.
    @Test func aVocaDBSearchFinishingAfterDiscDisappearsIsDropped() async {
        let (store, backend, _) = await readyStore()
        var resumeSearch: CheckedContinuation<Void, Never>?
        backend.duringVocaSearch = { _ in
            await withCheckedContinuation { resumeSearch = $0 }
            return [candidate("v-stale")]
        }
        let searching = Task { await store.searchVocaDB("ミク") }
        for _ in 0..<400 where resumeSearch == nil { try? await Task.sleep(for: .milliseconds(2)) }
        store.discDidDisappear()
        resumeSearch?.resume()
        await searching.value
        #expect(store.vocaSearch == .idle)
    }

    /// F097: a candidate applied for a disc that was replaced while Go answered is dropped, not merged
    /// into the new disc's rows.
    @Test func anApplyThatFinishesAfterARescanIsDropped() async {
        let (store, backend, _) = await readyStore()
        let otherDisc = (1...4).map { CDTrack(number: $0, title: "Other \($0)", artist: "", album: "", sectors: 75 * 200) }
        backend.applyResult = .success(metadata(album: "Picked"))
        backend.duringApply = {
            backend.scanResult = .success(otherDisc)
            await store.scanDisc()
        }
        await store.apply(candidate("mb-9"), from: .musicBrainz)
        #expect(store.rows.map(\.track.title) == otherDisc.map(\.title))
        #expect(store.album.title == "")
        #expect(store.scan == .ready)
    }

    @Test func pickingACandidateSendsTheCurrentEditedTracksAndClosesTheSheet() async {
        let (store, backend, _) = await readyStore()
        store.setTitle(2, "My Title")
        store.openMetadataSheet()
        backend.applyResult = .success(metadata(album: "Picked"))
        await store.apply(candidate("mb-9"), from: .musicBrainz)
        #expect(backend.appliedIDs == ["mb-9"])
        #expect(backend.appliedTracks.last?[1].title == "My Title")
        #expect(store.sheet == nil)
        #expect(store.statusMessage == "メタデータを適用しました。")
    }

    @Test func vocaDBCandidatesUseTheVocaDBCall() async {
        let (store, backend, _) = await readyStore()
        backend.applyResult = .success(metadata(album: "Voca"))
        await store.apply(candidate("v-3"), from: .vocaDB)
        #expect(backend.vocaAppliedIDs == ["v-3"] && backend.appliedIDs.isEmpty)
        #expect(store.statusMessage == "VocaDB のメタデータを適用しました。")
    }

    @Test func aFailedApplyKeepsTheSheetOpenWithAnInlineMessage() async {
        let (store, backend, notices) = await readyStore()
        store.openMetadataSheet()
        backend.applyResult = .failure(Boom(text: "failed to fetch release details"))
        await store.apply(candidate("bad"), from: .musicBrainz)
        #expect(store.sheet == .metadata)
        #expect(store.metadataError == "情報の適用に失敗しました: failed to fetch release details")
        #expect(notices.items.isEmpty)
        #expect(store.rows[0].track.title == "Track 1")
    }

    @Test func theYearAndArtworkOfTheResultAreKept() async {
        let (store, backend, _) = await readyStore()
        backend.applyResult = .success(metadata(album: "Y", artwork: "https://x/a.jpg", year: 2005))
        await store.apply(candidate("y"), from: .musicBrainz)
        #expect(store.album.year == 2005)
        #expect(store.rows.allSatisfy { $0.track.year == 2005 })
        #expect(store.artwork == .remote("https://x/a.jpg"))
    }

    @Test func aPictureTheUserChoseIsNotReplacedByTheCandidatesOne() async {
        let (store, backend, _) = await readyStore()
        backend.artworkPath = "/Users/me/cover.png"
        store.chooseArtwork()
        backend.applyResult = .success(metadata(artwork: "https://x/a.jpg"))
        await store.apply(candidate("z"), from: .musicBrainz)
        #expect(store.artwork == .file("/Users/me/cover.png"))
    }

    @Test func selectionAndStatusSurviveAMetadataApply() async {
        let (store, backend, _) = await readyStore()
        store.setSelected(3, false)
        backend.applyResult = .success(metadata())
        await store.apply(candidate("k"), from: .musicBrainz)
        #expect(store.rows[2].isSelected == false)
        #expect(store.rows[2].track.title == "Name 3")
    }

    @Test func manualMetadataValidatesInlineAndAppliesTheYear() async {
        let (store, _, notices) = await readyStore()
        store.openMetadataSheet()
        #expect(store.applyManual(album: "", artist: "", yearText: "2020") == false)
        #expect(store.metadataError == "アルバム名またはアーティスト名を入力してください。")
        #expect(store.applyManual(album: "A", artist: "", yearText: "x") == false)
        #expect(store.metadataError == "年は 1900〜2099 の数字で入力してください。")
        #expect(store.applyManual(album: "My Album", artist: "Me", yearText: "2021") == true)
        #expect(store.sheet == nil && store.metadataError == nil)
        #expect(store.album == CDAlbumInfo(title: "My Album", artist: "Me", year: 2021))
        #expect(store.rows.allSatisfy { $0.track.album == "My Album" && $0.track.year == 2021 })
        #expect(store.statusMessage == "手入力のメタデータを適用しました。")
        #expect(notices.items.isEmpty)
    }

    @Test func aiReplyIsAppliedFromTheSheetAndErrorsStayInline() async {
        let (store, _, _) = await readyStore()
        store.openAISheet()
        #expect(store.sheet == .ai)
        #expect(store.applyAI(raw: "nope", albumOverride: "", artistOverride: "") == false)
        #expect(store.aiError == CDAiMetadataError.invalidJSON.message)
        let json = #"{"artist":"AI","album":"AIAlbum","year":2018,"tracks":[{"number":1,"title":"One","artist":"AI"}]}"#
        #expect(store.applyAI(raw: json, albumOverride: "", artistOverride: "") == true)
        #expect(store.sheet == nil && store.aiError == nil)
        #expect(store.rows[0].track.title == "One" && store.rows[0].track.year == 2018)
        #expect(store.album == CDAlbumInfo(title: "AIAlbum", artist: "AI", year: 2018))
        #expect(store.statusMessage == "AIメタデータを適用しました。")
    }

    @Test func thePromptUsesTheTrackCount() async {
        let (store, _, _) = await readyStore()
        #expect(store.aiPrompt.contains("- tracksは必ず4件にしてください"))
    }

    @Test func perTrackEditsChangeOnlyThatTrack() async {
        let (store, _, _) = await readyStore()
        store.setTitle(2, "Two")
        store.setArtist(2, "Artist Two")
        #expect(store.rows[1].track.title == "Two" && store.rows[1].track.artist == "Artist Two")
        #expect(store.rows[0].track.title == "Track 1")
    }
}

@MainActor
struct CDRipStoreRipTests {
    private func readyStore() async -> (CDRipStore, FakeCDBackend, Notices) {
        let made = makeStore()
        made.1.scanResult = .success(discTracks)
        await made.0.scanDisc()
        return made
    }

    private func progress(_ number: Int, _ status: CDRipTrackStatus, _ percent: Double = 0, error: String? = nil) -> CDRipProgressEvent {
        CDRipProgressEvent(trackNumber: number, status: status, percent: percent, error: error)
    }

    @Test func onlySelectedTracksAreSentWithTheChosenOptions() async {
        let (store, backend, _) = await readyStore()
        store.setSelected(2, false)
        store.setFormat(.mp3)
        store.setBitrate(.k192)
        backend.ripResult = .success(CDRipResult(count: 3, outputDir: "/Music/CD Rips/A/B", failed: [], cancelled: false, artworkWarning: nil))
        await store.startRip()
        let request = backend.requests.first
        #expect(request?.tracksToRip.map(\.number) == [1, 3, 4])
        #expect(request?.options == CDRipOptions(format: .mp3, bitrate: .k192, artwork: .none))
    }

    @Test func nothingSelectedMeansNoRip() async {
        let (store, backend, _) = await readyStore()
        store.setAllSelected(false)
        #expect(!store.canRip)
        await store.startRip()
        #expect(backend.requests.isEmpty && !store.isRipping)
    }

    @Test func aChosenPictureGoesAsAPathNotAsData() async {
        let (store, backend, _) = await readyStore()
        backend.artworkPath = "/Users/me/cover.jpg"
        store.chooseArtwork()
        await store.startRip()
        #expect(backend.requests.first?.options.artwork == .file("/Users/me/cover.jpg"))
        store.clearArtwork()
        #expect(store.artwork == .none)
    }

    @Test func cancellingThePictureDialogChangesNothing() async {
        let (store, backend, _) = await readyStore()
        backend.artworkPath = nil
        store.chooseArtwork()
        #expect(store.artwork == .none)
    }

    @Test func progressEventsUpdateRowsAndTheOverallBar() async {
        let (store, backend, _) = await readyStore()
        var seen: [(CDTrackStatus, Double)] = []
        backend.duringRip = {
            store.handle(progress: progress(1, .ripping, 50))
            seen.append((store.rows[0].status, store.progress?.fraction ?? -1))
            store.handle(progress: progress(1, .completed))
            store.handle(progress: progress(2, .error, error: "bad sector"))
            seen.append((store.rows[1].status, store.progress?.fraction ?? -1))
        }
        await store.startRip()
        #expect(seen[0].0 == .ripping(50) && abs(seen[0].1 - 0.1125) < 1e-9)
        #expect(seen[1].0 == .failed("bad sector"))
    }

    @Test func aRipThatCompletesEverythingSummarisesAndOffersFinder() async {
        let (store, backend, notices) = await readyStore()
        backend.ripResult = .success(CDRipResult(count: 4, outputDir: "/Music/CD Rips/A/B", failed: [], cancelled: false, artworkWarning: nil))
        await store.startRip()
        #expect(!store.isRipping && store.progress == nil)
        #expect(store.lastResult?.count == 4)
        #expect(store.rows.allSatisfy { $0.status == .completed })
        #expect(notices.items.last == CDRipNotice(message: "4 曲を取り込みました", duration: 12, revealPath: "/Music/CD Rips/A/B"))
    }

    @Test func partialFailuresAreListedPerTrack() async {
        let (store, backend, notices) = await readyStore()
        backend.ripResult = .success(CDRipResult(count: 3, outputDir: "/o", failed: [CDRipFailure(trackNumber: 2, title: "Track 2", error: "read error")], cancelled: false, artworkWarning: "画像を取得できませんでした"))
        await store.startRip()
        #expect(store.rows[1].status == .failed("read error"))
        #expect(store.rows[0].status == .completed)
        #expect(store.lastResult?.failed.map(CDRipWording.failureLine) == ["Track 2「Track 2」: read error"])
        #expect(notices.items.last?.message == "3 曲を取り込みました（失敗 1 曲）")
        #expect(store.lastResult?.artworkWarning == "画像を取得できませんでした")
    }

    @Test func cancellingAsksGoAndTheResultMarksTheRest() async {
        let (store, backend, notices) = await readyStore()
        backend.duringRip = {
            store.handle(progress: progress(1, .completed))
            store.handle(progress: progress(2, .ripping, 10))
            Task { await store.cancelRip() }
        }
        backend.ripResult = .success(CDRipResult(count: 1, outputDir: "/o", failed: [], cancelled: true, artworkWarning: nil))
        await store.startRip()
        await Task.yield()
        #expect(backend.cancelCount == 1)
        #expect(store.rows[0].status == .completed)
        #expect(store.rows[1].status == .cancelled && store.rows[2].status == .cancelled)
        #expect(notices.items.last?.message == "取り込みを中止しました（1 曲は取り込み済み）")
        #expect(!store.isCancelling)
    }

    @Test func aSecondStartWhileRippingIsIgnored() async {
        let (store, backend, _) = await readyStore()
        backend.duringRip = { Task { @MainActor in await store.startRip() } }
        await store.startRip()
        await Task.yield()
        #expect(backend.requests.count == 1)
    }

    @Test func goRefusingTheStartIsReportedAndLeavesTheViewUsable() async {
        let (store, backend, notices) = await readyStore()
        backend.ripResult = .failure(Boom(text: "取り込み中です。"))
        await store.startRip()
        #expect(!store.isRipping && store.progress == nil)
        #expect(store.canRip)
        #expect(notices.items.last?.message == "取り込みを開始できませんでした: 取り込み中です。")
        #expect(store.rows.allSatisfy { $0.status == .waiting })
    }

    @Test func eventsThatArriveWithoutARipAreIgnored() async {
        let (store, _, _) = await readyStore()
        store.handle(progress: progress(1, .completed))
        #expect(store.rows[0].status == .waiting)
    }

    @Test func leavingTheViewDoesNotMatterBecauseTheStoreOwnsTheRip() async {
        // The store has no reference to any view: events and the final result land in it either way.
        let (store, backend, _) = await readyStore()
        backend.duringRip = { store.handle(progress: progress(3, .encoding)) }
        await store.startRip()
        #expect(store.rows[2].status == .completed)
    }

    @Test func ejectingIsRefusedWhileRipping() async {
        let (store, backend, _) = await readyStore()
        backend.duringRip = { Task { @MainActor in await store.eject() } }
        await store.startRip()
        await Task.yield()
        #expect(backend.ejectCount == 0)
    }

    @Test func ejectingClearsTheDiscAndExplainsTheEmptyState() async {
        let (store, backend, _) = await readyStore()
        await store.eject()
        #expect(backend.ejectCount == 1)
        #expect(store.rows.isEmpty)
        #expect(store.scan == .unavailable(CDRipWording.ejected))
    }

    @Test func aFailedEjectKeepsTheTracksAndTells() async {
        let (store, backend, notices) = await readyStore()
        backend.ejectError = Boom(text: "busy")
        await store.eject()
        #expect(store.scan == .ready && store.rows.count == 4)
        #expect(notices.items.last?.message == "取り出せませんでした: busy")
    }

    @Test func theFormatIsRestoredAndPersistedLikeTheWeb() async {
        let (store, backend, _) = makeStore()
        backend.saved = .alac
        await store.restoreSavedFormat()
        #expect(store.format == .alac)
        store.setFormat(.wav)
        #expect(backend.savedFormats == [.wav])
        store.setBitrate(.k128)
        #expect(backend.savedFormats == [.wav])
        #expect(store.bitrate == .k128)
        #expect(!store.showsBitrate)
        store.setFormat(.aac)
        #expect(store.showsBitrate)
    }

    @Test func aRipFinishedEventReloadsTheLibraryOnceEvenWithTheCompleteEvent() async {
        let (store, _, _) = makeStore()
        var reloads = 0
        store.onLibraryChanged = { reloads += 1 }
        store.libraryDidChange()
        store.libraryDidChange()
        await store.settleLibraryReload()
        #expect(reloads == 1)
    }
}


private let busyError = CoreError(code: "error", message: CDRipWording.driveBusy)
private let noDiscError = CoreError(code: "error", message: CDRipWording.noDisc)

@MainActor private final class Sleeps { var delays: [TimeInterval] = [] }

/// A store whose "is the CD page open" answer and sleeping are under the test's control.
@MainActor
private func makeAutoStore(visible: Bool = true) -> (CDRipStore, FakeCDBackend, Notices, Sleeps) {
    let (store, backend, notices) = makeStore()
    let sleeps = Sleeps()
    store.isPageVisible = { visible }
    store.sleep = { sleeps.delays.append($0) }
    return (store, backend, notices, sleeps)
}

@MainActor
struct CDRipStoreAutoScanTests {
    @Test func aDiscThatAppearsWhileTheViewIsOpenIsScannedAfterTheSettleDelay() async {
        let (store, backend, _, sleeps) = makeAutoStore()
        backend.scanResult = .success(discTracks)
        store.discDidAppear(announce: true)
        await store.settleAutoScan()
        #expect(store.scan == .ready)
        #expect(backend.scanCount == 1)
        #expect(sleeps.delays == [CDAutoScanPolicy.settleDelay])
    }

    @Test func aStillSpinningUpDriveIsRetriedUntilTheDiscReads() async {
        let (store, backend, _, sleeps) = makeAutoStore()
        backend.scanQueue = [.failure(noDiscError), .failure(busyError)]
        backend.scanResult = .success(discTracks)
        store.discDidAppear(announce: true)
        await store.settleAutoScan()
        #expect(store.scan == .ready)
        #expect(backend.scanCount == 3)
        #expect(sleeps.delays == [CDAutoScanPolicy.settleDelay] + CDAutoScanPolicy.retryDelays.prefix(2))
    }

    @Test func retriesStopAfterTheBackoffIsUsedUp() async {
        let (store, backend, _, sleeps) = makeAutoStore()
        backend.scanResult = .failure(busyError)
        store.discDidAppear(announce: true)
        await store.settleAutoScan()
        #expect(backend.scanCount == 1 + CDAutoScanPolicy.retryDelays.count)
        #expect(store.scan == .unavailable(CDRipWording.driveBusy))
        #expect(sleeps.delays == [CDAutoScanPolicy.settleDelay] + CDAutoScanPolicy.retryDelays)
    }

    @Test func anotherFailureIsNotRetried() async {
        let (store, backend, _, _) = makeAutoStore()
        backend.scanResult = .failure(Boom(text: "読み取れません"))
        store.discDidAppear(announce: true)
        await store.settleAutoScan()
        #expect(backend.scanCount == 1)
        #expect(store.scan == .unavailable("読み取れません"))
    }

    @Test func nothingHappensToARipWhenADiscAppears() async {
        let (store, backend, notices, _) = makeAutoStore()
        backend.scanResult = .success(discTracks)
        await store.scanDisc()
        backend.duringRip = { store.discDidAppear(announce: true) }
        await store.startRip()
        await store.settleAutoScan()
        #expect(backend.scanCount == 1)
        #expect(notices.items.allSatisfy { !$0.offersOpen })
    }

    @Test func aClosedViewIsOnlyMarkedStaleAndAnnounced() async {
        let (store, backend, notices, sleeps) = makeAutoStore(visible: false)
        backend.scanResult = .success(discTracks)
        await store.scanDisc()
        store.discDidAppear(announce: true)
        await store.settleAutoScan()
        #expect(backend.scanCount == 1)
        #expect(sleeps.delays.isEmpty)
        #expect(notices.items.map(\.message) == [CDRipWording.discInserted])
        #expect(notices.items.first?.offersOpen == true)
        // Opening the page scans fresh, although the old tracks were still there.
        await store.enter()
        #expect(backend.scanCount == 2)
    }

    @Test func aDiscThatWasThereBeforeLaunchIsNotAnnounced() async {
        let (store, _, notices, _) = makeAutoStore(visible: false)
        store.discDidAppear(announce: false)
        await store.settleAutoScan()
        #expect(notices.items.isEmpty)
    }

    @Test func aStaleStoreIsNotRescannedWhenNothingChanged() async {
        let (store, backend, _, _) = makeAutoStore(visible: false)
        backend.scanResult = .success(discTracks)
        await store.scanDisc()
        await store.enter()
        #expect(backend.scanCount == 1)
    }

    @Test func aDiscThatLeavesClearsTheTracks() async {
        let (store, backend, notices, _) = makeAutoStore()
        backend.scanResult = .success(discTracks)
        await store.scanDisc()
        store.discDidDisappear()
        #expect(store.scan == .unavailable(CDRipWording.noDisc))
        #expect(store.rows.isEmpty)
        #expect(!store.canRip)
        #expect(notices.items.isEmpty)
    }

    @Test func aDiscThatLeavesDuringARipIsLeftToTheRipsOwnFailure() async {
        let (store, backend, _, _) = makeAutoStore()
        backend.scanResult = .success(discTracks)
        await store.scanDisc()
        backend.duringRip = { store.discDidDisappear() }
        await store.startRip()
        #expect(store.scan == .ready)
        #expect(store.rows.count == 4)
    }

    @Test func ourOwnEjectKeepsItsMessage() async {
        let (store, backend, _, _) = makeAutoStore()
        backend.scanResult = .success(discTracks)
        await store.scanDisc()
        await store.eject()
        store.discDidDisappear()
        #expect(store.scan == .unavailable(CDRipWording.ejected))
    }

    @Test func leavingStopsAPendingAutoScan() async {
        let (store, backend, _, _) = makeAutoStore()
        backend.scanResult = .failure(noDiscError)
        var sleepCount = 0
        store.sleep = { _ in
            sleepCount += 1
            if sleepCount == 2 { store.discDidDisappear() }
        }
        store.discDidAppear(announce: true)
        await store.settleAutoScan()
        #expect(backend.scanCount == 1)
        #expect(store.scan == .unavailable(CDRipWording.noDisc))
    }

    @Test func aNewAppearanceReplacesAPendingOne() async {
        let (store, backend, _, _) = makeAutoStore()
        backend.scanResult = .success(discTracks)
        store.discDidAppear(announce: true)
        store.discDidAppear(announce: true)
        await store.settleAutoScan()
        #expect(backend.scanCount == 1)
    }

    /// F099: a disc swapped in during a rip cannot be read then, but the store is stale afterwards:
    /// the next インポート re-reads the drive instead of ripping the new disc under the old disc's titles.
    @Test func aDiscSwappedDuringARipIsReadBeforeTheNextRip() async {
        let (store, backend, _, _) = makeAutoStore()
        backend.scanResult = .success(discTracks)
        await store.scanDisc()
        backend.duringRip = { store.discDidAppear(announce: true) }
        await store.startRip()
        #expect(backend.requests.count == 1)
        #expect(backend.scanCount == 1)
        await store.startRip()
        #expect(backend.scanCount == 2)
        #expect(backend.requests.count == 1)
        #expect(store.scan == .ready)
    }
}
