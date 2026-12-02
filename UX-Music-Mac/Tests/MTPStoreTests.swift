import Foundation
import Testing
@testable import UX_Music

private struct StubError: LocalizedError {
    let message: String
    var errorDescription: String? { message }
}

/// Stands in for Go: records every call and answers from canned values.
@MainActor
private final class StubMTPBackend: MTPBackend {
    var connectionResult: Result<MTPConnection?, Error> = .success(nil)
    var walkResults: [String: Result<[MTPFileEntry], Error>] = [:]
    var untransferredResults: [Result<MTPUntransferredResult, Error>] = [.success(MTPUntransferredResult(songs: [], deviceFiles: []))]
    var uploadResult: Result<MTPUploadResult, Error> = .success(MTPUploadResult(successCount: 0, errorCount: 0))
    var downloadError: Error?
    var deleteError: Error?
    var ejectError: Error?
    var onUpload: (() async -> Void)?
    var onDownload: (() -> Void)?
    var onDelete: (() -> Void)?
    var onEject: (() async -> Void)?
    var onUntransferred: (() -> Void)?
    /// Runs inside `untransferredSongs`, awaited before it returns: the place to act while a scan runs.
    var duringUntransferred: (() async -> Void)?
    private(set) var calls: [String] = []
    private(set) var uploaded: [MTPTransferItem] = []
    private(set) var untransferredInputs: [[MTPLibrarySong]] = []
    private var untransferredCount = 0

    func connection() async throws -> MTPConnection? { calls.append("connection"); return try connectionResult.get() }

    func walk(storageID: UInt32, path: String) async throws -> [MTPFileEntry] {
        calls.append("walk \(storageID) \(path)")
        return try (walkResults[path] ?? .success([])).get()
    }

    func untransferredSongs(for songs: [MTPLibrarySong]) async throws -> MTPUntransferredResult {
        calls.append("untransferred \(songs.count)")
        untransferredInputs.append(songs)
        onUntransferred?()
        await duringUntransferred?()
        let result = untransferredResults[min(untransferredCount, untransferredResults.count - 1)]
        untransferredCount += 1
        return try result.get()
    }

    func upload(storageID: UInt32, items: [MTPTransferItem]) async throws -> MTPUploadResult {
        calls.append("upload \(storageID) \(items.count)")
        uploaded = items
        await onUpload?()
        return try uploadResult.get()
    }

    func download(storageID: UInt32, sources: [String], destination: String) async throws {
        calls.append("download \(storageID) \(sources.joined(separator: ",")) -> \(destination)")
        onDownload?()
        if let downloadError { throw downloadError }
    }

    func delete(storageID: UInt32, files: [String]) async throws {
        calls.append("delete \(storageID) \(files.joined(separator: ","))")
        onDelete?()
        if let deleteError { throw deleteError }
    }

    func eject() async throws {
        calls.append("eject")
        let hook = onEject
        onEject = nil
        await hook?()
        if let ejectError { throw ejectError }
    }
}

@MainActor
private final class Toasts {
    private(set) var messages: [String] = []
    private(set) var durations: [TimeInterval?] = []
    func record(_ message: String, _ duration: TimeInterval?) { messages.append(message); durations.append(duration) }
}

private let storage = MTPStorage(id: 65537, free: 100, total: 400, description: "内部")
private let device = MTPConnection(name: "NW-A306", storages: [storage])

private func song(_ path: String, artist: String = "X", album: String = "Y") -> MTPTransferSong {
    MTPTransferSong(id: nil, path: path, title: nil, artist: artist, album: album, reason: "名前不一致")
}

private func file(_ name: String, folder: Bool = false, in directory: String = "") -> MTPFileEntry {
    MTPFileEntry(name: name, path: "\(directory)/\(name)", size: 10, isFolder: folder, date: "")
}

@MainActor
private func makeStore(_ backend: StubMTPBackend, connected: Bool = true) -> (MTPStore, Toasts) {
    let store = MTPStore(backend: backend)
    let toasts = Toasts()
    store.notify = { toasts.record($0, $1) }
    if connected { store.handle(connected: device) }
    return (store, toasts)
}

@MainActor
struct MTPStoreConnectionTests {
    @Test func restoreReadsTheConnectionGoAlreadyHas() async {
        let backend = StubMTPBackend()
        backend.connectionResult = .success(device)
        let (store, _) = makeStore(backend, connected: false)
        #expect(!store.isConnected)
        await store.restore()
        #expect(store.connection == device)
    }

    @Test func aFailedRestoreLeavesNothingConnected() async {
        let backend = StubMTPBackend()
        backend.connectionResult = .failure(StubError(message: "boom"))
        let (store, toasts) = makeStore(backend, connected: false)
        await store.restore()
        #expect(!store.isConnected)
        #expect(toasts.messages.isEmpty)
    }

    @Test func disconnectingClearsEveryDeviceState() async {
        let backend = StubMTPBackend()
        backend.walkResults["/"] = .success([file("Music", folder: true)])
        backend.untransferredResults = [.success(MTPUntransferredResult(songs: [song("/a.flac")], deviceFiles: []))]
        let (store, _) = makeStore(backend)
        await store.scan(songs: [MTPLibrarySong(id: "a", path: "/a.flac", title: nil, artist: nil, album: nil)], scope: .library)
        await store.openBrowser()
        store.isPopupOpen = true
        #expect(!store.untransferred.isEmpty)
        #expect(!store.browserEntries.isEmpty)

        #expect(store.handleDisconnected() == true)
        #expect(!store.isConnected)
        #expect(!store.isPopupOpen)
        #expect(store.untransferred.isEmpty)
        #expect(store.browserEntries.isEmpty)
        #expect(store.scanPhase == .idle)
        #expect(store.handleDisconnected() == false)
    }

    @Test func aNewConnectionReplacesTheOldOne() {
        let (store, _) = makeStore(StubMTPBackend())
        store.handle(connected: MTPConnection(name: "Other", storages: []))
        #expect(store.connection?.name == "Other")
    }

    /// F112: a different device connecting starts over; the previous device's scan results must not be
    /// read as the new device's.
    @Test func connectingADifferentDeviceClearsThePreviousDevicesState() async {
        let backend = StubMTPBackend()
        backend.untransferredResults = [.success(MTPUntransferredResult(songs: [song("/a.flac")], deviceFiles: []))]
        let (store, _) = makeStore(backend)
        await store.scan(songs: [MTPLibrarySong(id: "a", path: "/a.flac", title: nil, artist: nil, album: nil)], scope: .library)
        #expect(!store.untransferred.isEmpty)
        store.handle(connected: MTPConnection(name: "Other", storages: [MTPStorage(id: 42, free: 1, total: 2, description: "")]))
        #expect(store.connection?.name == "Other")
        #expect(store.untransferred.isEmpty)
        #expect(store.scanPhase == .idle)
    }

    /// F112: the same device connecting again (its free space moved) keeps the state it already has.
    @Test func reconnectingTheSameDeviceKeepsItsState() async {
        let backend = StubMTPBackend()
        backend.untransferredResults = [.success(MTPUntransferredResult(songs: [song("/a.flac")], deviceFiles: []))]
        let (store, _) = makeStore(backend)
        await store.scan(songs: [MTPLibrarySong(id: "a", path: "/a.flac", title: nil, artist: nil, album: nil)], scope: .library)
        #expect(!store.untransferred.isEmpty)
        store.handle(connected: MTPConnection(name: device.name, storages: [MTPStorage(id: storage.id, free: 55, total: storage.total, description: storage.description)]))
        #expect(!store.untransferred.isEmpty)
        #expect(store.connection?.storages.first?.free == 55)
    }

    @Test func theSidebarAndFooterNamesComeFromTheConnection() {
        let (store, _) = makeStore(StubMTPBackend())
        #expect(store.deviceName == "NW-A306")
        #expect(store.usage.popupLabel == "100 Bytes 空き (300 Bytes / 400 Bytes)")
        _ = store.handleDisconnected()
        #expect(store.usage.popupLabel == "ストレージ情報なし")
    }
}

@MainActor
struct MTPStoreScanTests {
    private let library = [MTPLibrarySong(id: "a", path: "/a.flac", title: "A", artist: "X", album: "Y")]

    @Test func scanningFillsBothLists() async {
        let backend = StubMTPBackend()
        backend.untransferredResults = [.success(MTPUntransferredResult(
            songs: [song("/a.flac")], deviceFiles: [MTPDeviceFile(name: "b.flac", normalizedName: "b.flac", size: 1, path: "/Music/b.flac")]))]
        let (store, _) = makeStore(backend)
        await store.scan(songs: library, scope: .queue)
        #expect(store.scanPhase == .loaded)
        #expect(store.untransferred.map(\.path) == ["/a.flac"])
        #expect(store.deviceFiles.count == 1)
        #expect(store.transferScope == .queue)
        #expect(backend.untransferredInputs == [library])
    }

    @Test func aFailedScanShowsTheErrorAndToasts() async {
        let backend = StubMTPBackend()
        backend.untransferredResults = [.failure(StubError(message: "unplugged"))]
        let (store, toasts) = makeStore(backend)
        await store.scan(songs: library, scope: .library)
        #expect(store.scanPhase == .failed("unplugged"))
        #expect(toasts.messages == ["未転送曲の確認に失敗しました"])
    }

    @Test func scanningWithoutStorageInfoSaysSo() async {
        let (store, toasts) = makeStore(StubMTPBackend(), connected: false)
        await store.scan(songs: library, scope: .library)
        #expect(toasts.messages == ["ストレージ情報がありません"])
        #expect(store.scanPhase == .idle)
    }

    @Test func aScanThatFinishesAfterTheDisconnectIsDropped() async {
        let backend = StubMTPBackend()
        backend.untransferredResults = [.success(MTPUntransferredResult(songs: [song("/a.flac")], deviceFiles: []))]
        let (store, _) = makeStore(backend)
        backend.onUntransferred = { _ = store.handleDisconnected() }
        await store.scan(songs: library, scope: .library)
        #expect(store.untransferred.isEmpty)
        #expect(store.scanPhase == .idle)
    }

    @Test func aNewScanClearsTheSelection() async {
        let backend = StubMTPBackend()
        backend.untransferredResults = [.success(MTPUntransferredResult(songs: [song("/a.flac")], deviceFiles: []))]
        let (store, _) = makeStore(backend)
        await store.scan(songs: library, scope: .library)
        store.toggleTransferSelection("/a.flac")
        #expect(store.selectedTransferPaths == ["/a.flac"])
        await store.scan(songs: library, scope: .library)
        #expect(store.selectedTransferPaths.isEmpty)
    }
}

@MainActor
struct MTPStoreTransferTests {
    private let library = [MTPLibrarySong(id: "a", path: "/a.flac", title: nil, artist: nil, album: nil)]

    private func scanned(_ songs: [MTPTransferSong], backend: StubMTPBackend = StubMTPBackend()) async -> (MTPStore, Toasts, StubMTPBackend) {
        backend.untransferredResults = [.success(MTPUntransferredResult(songs: songs, deviceFiles: []))]
        let (store, toasts) = makeStore(backend)
        await store.scan(songs: library, scope: .library)
        return (store, toasts, backend)
    }

    @Test func transferAllSendsEverySongToItsAlbumFolder() async {
        let (store, toasts, backend) = await scanned([song("/1.flac", artist: "P", album: "Q"), song("/2.flac", artist: "R", album: "S")])
        backend.uploadResult = .success(MTPUploadResult(successCount: 2, errorCount: 0))
        await store.transfer(.all)
        #expect(backend.uploaded == [MTPTransferItem(source: "/1.flac", destination: "/Music/P/Q/"),
                                     MTPTransferItem(source: "/2.flac", destination: "/Music/R/S/")])
        #expect(backend.calls.contains("upload 65537 2"))
        #expect(toasts.messages == ["2曲の転送を開始します...", "2曲の転送が完了しました。"])
        #expect(toasts.durations == [nil, 4])
        #expect(store.activity == nil)
    }

    @Test func afterATransferTheListsAreScannedAgain() async {
        let backend = StubMTPBackend()
        backend.untransferredResults = [
            .success(MTPUntransferredResult(songs: [song("/1.flac")], deviceFiles: [])),
            .success(MTPUntransferredResult(songs: [], deviceFiles: [MTPDeviceFile(name: "1.flac", normalizedName: "1.flac", size: 1, path: "/Music/1.flac")]))
        ]
        let (store, toasts) = makeStore(backend)
        await store.scan(songs: library, scope: .library)
        backend.uploadResult = .success(MTPUploadResult(successCount: 1, errorCount: 0))
        await store.transfer(.all)
        #expect(store.untransferred.isEmpty)
        #expect(store.deviceFiles.count == 1)
        #expect(backend.calls.filter { $0.hasPrefix("untransferred") }.count == 2)
        #expect(toasts.messages.last == "1曲の転送が完了しました。")
    }

    @Test func transferSelectedSendsOnlyTheChosenSongs() async {
        let (store, _, backend) = await scanned([song("/1.flac"), song("/2.flac"), song("/3.flac")])
        backend.uploadResult = .success(MTPUploadResult(successCount: 2, errorCount: 0))
        store.toggleTransferSelection("/3.flac")
        store.toggleTransferSelection("/1.flac")
        await store.transfer(.selected)
        #expect(backend.uploaded.map(\.source) == ["/1.flac", "/3.flac"])
    }

    @Test func transferSelectedWithNothingSelectedAsksForASelection() async {
        let (store, toasts, backend) = await scanned([song("/1.flac")])
        await store.transfer(.selected)
        #expect(toasts.messages == ["転送する曲を選択してください。"])
        #expect(!backend.calls.contains { $0.hasPrefix("upload") })
    }

    @Test func transferWithNoSongsSaysThereIsNothingToSend() async {
        let (store, toasts, backend) = await scanned([])
        await store.transfer(.all)
        #expect(toasts.messages == ["転送する曲がありません。"])
        #expect(!backend.calls.contains { $0.hasPrefix("upload") })
    }

    @Test func transferWithoutStorageInfoSaysSo() async {
        let (store, toasts, _) = await scanned([song("/1.flac")])
        store.handle(connected: MTPConnection(name: "W", storages: []))
        await store.transfer(.all)
        #expect(toasts.messages == ["デバイスのストレージ情報が見つかりません。"])
    }

    @Test func someFailuresAreReportedWithBothCounts() async {
        let (store, toasts, backend) = await scanned([song("/1.flac"), song("/2.flac")])
        backend.uploadResult = .success(MTPUploadResult(successCount: 1, errorCount: 1))
        await store.transfer(.all)
        #expect(toasts.messages.last == "転送完了: 1曲成功, 1曲失敗")
    }

    @Test func aFailureReasonFromGoIsShown() async {
        let (store, toasts, backend) = await scanned([song("/1.flac"), song("/2.flac")])
        backend.uploadResult = .success(MTPUploadResult(successCount: 1, errorCount: 1, errors: ["2.flac: no space left on device"]))
        await store.transfer(.all)
        #expect(toasts.messages.last == "転送完了: 1曲成功, 1曲失敗（2.flac: no space left on device）")
        #expect(toasts.durations.last == 6)
    }

    /// The device fixture has 100 bytes free: a batch whose real files are bigger than that
    /// must not start (it would fill the device partway and fail the rest one by one).
    @Test func aBatchLargerThanTheFreeSpaceNeverStarts() async throws {
        let dir = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: dir) }
        let big = dir.appendingPathComponent("big.flac")
        try Data(count: 200).write(to: big)
        let (store, toasts, backend) = await scanned([song(big.path)])
        await store.transfer(.all)
        #expect(!backend.calls.contains { $0.hasPrefix("upload") })
        #expect(toasts.messages == ["デバイスの空き容量が不足しています（必要 200 Bytes / 空き 100 Bytes）"])
        #expect(store.activity == nil)
    }

    @Test func aThrownErrorIsReported() async {
        let (store, toasts, backend) = await scanned([song("/1.flac")])
        backend.uploadResult = .failure(StubError(message: "device gone"))
        await store.transfer(.all)
        #expect(toasts.messages.last == "転送中にエラーが発生しました: device gone")
        #expect(store.activity == nil)
    }

    @Test func progressEventsMoveTheBarWhileTheCallRuns() async {
        let (store, _, backend) = await scanned([song("/1.flac"), song("/2.flac")])
        backend.uploadResult = .success(MTPUploadResult(successCount: 2, errorCount: 0))
        var seen: [Double?] = []
        var busy = false
        var labels: [String] = []
        backend.onUpload = {
            busy = store.isBusy
            store.handle(preprocess: MTPPreprocessEvent(direction: .upload, count: 2))
            store.handle(progress: MTPProgressEvent(direction: .upload, progress: MTPTransferProgress(name: "1.flac", fullPath: "/1.flac", bytesTransferred: 50, totalBytes: 100)))
            seen.append(store.activity?.fraction)
            labels.append(store.activity?.label ?? "")
            store.handle(progress: MTPProgressEvent(direction: .upload, progress: MTPTransferProgress(name: "1.flac", fullPath: "/1.flac", bytesTransferred: 100, totalBytes: 100)))
            seen.append(store.activity?.fraction)
            // A download event cannot move an upload's bar.
            store.handle(progress: MTPProgressEvent(direction: .download, progress: MTPTransferProgress(name: "z", fullPath: "/z", bytesTransferred: 1, totalBytes: 1)))
            seen.append(store.activity?.fraction)
        }
        await store.transfer(.all)
        #expect(busy)
        #expect(seen == [0.25, 0.5, 0.5])
        #expect(labels == ["転送中 (1/2): 1.flac"])
    }

    @Test func progressOutsideATransferIsIgnored() {
        let (store, _) = makeStore(StubMTPBackend())
        store.handle(progress: MTPProgressEvent(direction: .upload, progress: MTPTransferProgress(name: "a", fullPath: "/a", bytesTransferred: 1, totalBytes: 2)))
        #expect(store.activity == nil)
    }

    @Test func storageUsageIsReadAgainAfterATransfer() async {
        let (store, _, backend) = await scanned([song("/1.flac")])
        backend.uploadResult = .success(MTPUploadResult(successCount: 1, errorCount: 0))
        backend.connectionResult = .success(MTPConnection(name: "NW-A306", storages: [MTPStorage(id: 65537, free: 10, total: 400, description: "")]))
        await store.transfer(.all)
        #expect(store.connection?.primaryStorage?.free == 10)
    }

    /// N-09: an upload that finishes or fails after disconnect/reconnect must not show a late toast.
    @Test func uploadFinishingAfterDisconnectDoesNotShowLateToasts() async {
        for failure in [false, true] {
            let (store, toasts, backend) = await scanned([song("/1.flac")])
            if failure {
                backend.uploadResult = .failure(StubError(message: "late failure"))
            } else {
                backend.uploadResult = .success(MTPUploadResult(successCount: 1, errorCount: 0))
            }
            backend.onUpload = {
                _ = store.handleDisconnected()
                store.handle(connected: device)
            }
            await store.transfer(.all)
            #expect(toasts.messages == ["1曲の転送を開始します..."])
        }
    }
}

@MainActor
struct MTPStoreDirectTransferTests {
    private func songs(_ literal: String) throws -> [Song] { try JSONDecoder().decode([Song].self, from: Data(literal.utf8)) }

    @Test func onlyTheUntransferredSongsAreSent() async throws {
        let backend = StubMTPBackend()
        backend.untransferredResults = [.success(MTPUntransferredResult(songs: [song("/b.flac")], deviceFiles: []))]
        backend.uploadResult = .success(MTPUploadResult(successCount: 1, errorCount: 0))
        let (store, toasts) = makeStore(backend)
        let picked = try songs(#"[{"id":"a","path":"/a.flac","artist":"X","album":"Y"},{"id":"b","path":"/b.flac","artist":"X","album":"Y"}]"#)
        await store.transferDirectly(songs: picked)
        #expect(backend.untransferredInputs.map { $0.map(\.path) } == [["/a.flac", "/b.flac"]])
        #expect(backend.uploaded == [MTPTransferItem(source: "/b.flac", destination: "/Music/X/Y/")])
        #expect(toasts.messages == ["未転送の曲を確認中...", "1曲の転送を開始します...", "1曲の転送が完了しました。"])
        #expect(store.activity == nil)
    }

    @Test func everythingAlreadyOnTheDeviceSendsNothing() async throws {
        let backend = StubMTPBackend()
        backend.untransferredResults = [.success(MTPUntransferredResult(songs: [], deviceFiles: []))]
        let (store, toasts) = makeStore(backend)
        await store.transferDirectly(songs: try songs(#"[{"id":"a","path":"/a.flac"}]"#))
        #expect(!backend.calls.contains { $0.hasPrefix("upload") })
        #expect(toasts.messages == ["未転送の曲を確認中...", "選択した曲はすべて転送済みです。"])
    }

    @Test func remoteSongsCannotBeSent() async throws {
        let backend = StubMTPBackend()
        let (store, toasts) = makeStore(backend)
        await store.transferDirectly(songs: try songs(#"[{"id":"r","syncAvailability":"remote","title":"R"}]"#))
        #expect(toasts.messages == ["転送できる曲がありません。"])
        #expect(backend.calls.isEmpty)
    }

    @Test func aFailedUntransferredScanIsReported() async throws {
        let backend = StubMTPBackend()
        backend.untransferredResults = [.failure(StubError(message: "unplugged"))]
        let (store, toasts) = makeStore(backend)
        await store.transferDirectly(songs: try songs(#"[{"id":"a","path":"/a.flac"}]"#))
        #expect(toasts.messages == ["未転送の曲を確認中...", "未転送曲の確認に失敗しました: unplugged"])
        #expect(store.activity == nil)
        #expect(!backend.calls.contains { $0.hasPrefix("upload") })
    }

    @Test func aSecondDirectTransferWhileOneRunsIsExplainedNotDropped() async throws {
        let backend = StubMTPBackend()
        backend.untransferredResults = [.success(MTPUntransferredResult(songs: [song("/a.flac")], deviceFiles: []))]
        backend.uploadResult = .success(MTPUploadResult(successCount: 1, errorCount: 0))
        let (store, toasts) = makeStore(backend)
        let picked = try songs(#"[{"id":"a","path":"/a.flac"}]"#)
        // The second click lands while the first one's scan is still running.
        backend.duringUntransferred = { await store.transferDirectly(songs: picked) }
        await store.transferDirectly(songs: picked)
        #expect(toasts.messages.contains("別の転送または処理が進行中です。"))
        #expect(backend.calls.filter { $0.hasPrefix("upload") }.count == 1)
        #expect(store.activity == nil)
    }

    @Test func withoutADeviceNothingHappens() async throws {
        let backend = StubMTPBackend()
        let (store, toasts) = makeStore(backend, connected: false)
        await store.transferDirectly(songs: try songs(#"[{"id":"a","path":"/a.flac"}]"#))
        #expect(toasts.messages == ["デバイスのストレージ情報が見つかりません。"])
        #expect(backend.calls.isEmpty)
    }
}

@MainActor
struct MTPStoreBrowserTests {
    private func rootBackend() -> StubMTPBackend {
        let backend = StubMTPBackend()
        backend.walkResults["/"] = .success([file("b.txt"), file("Music", folder: true), file("DCIM", folder: true)])
        backend.walkResults["/Music"] = .success([file("a.flac", in: "/Music"), file("Artist", folder: true, in: "/Music")])
        return backend
    }

    @Test func openingStartsAtTheRootWithFoldersFirst() async {
        let backend = rootBackend()
        let (store, _) = makeStore(backend)
        await store.openBrowser()
        #expect(backend.calls.contains("walk 65537 /"))
        #expect(store.browserPath == "/")
        #expect(store.browserEntries.map(\.name) == ["DCIM", "Music", "b.txt"])
        #expect(store.browserPhase == .loaded)
        #expect(!store.canGoBack)
    }

    @Test func openingWithoutStorageInfoSaysSo() async {
        let (store, toasts) = makeStore(StubMTPBackend(), connected: false)
        await store.openBrowser()
        #expect(toasts.messages == ["ストレージ情報がありません"])
    }

    @Test func enteringAFolderAddsHistoryAndBackReturns() async throws {
        let (store, _) = makeStore(rootBackend())
        await store.openBrowser()
        let music = try #require(store.browserEntries.first { $0.name == "Music" })
        await store.activate(music)
        #expect(store.browserPath == "/Music")
        #expect(store.canGoBack)
        #expect(store.crumbs.map(\.title) == ["NW-A306", "Music"])
        await store.goBack()
        #expect(store.browserPath == "/")
        #expect(store.canGoForward)
        await store.goForward()
        #expect(store.browserPath == "/Music")
    }

    @Test func activatingAFileDoesNothing() async throws {
        let backend = rootBackend()
        let (store, _) = makeStore(backend)
        await store.openBrowser()
        let before = backend.calls.count
        await store.activate(try #require(store.browserEntries.first { $0.name == "b.txt" }))
        #expect(backend.calls.count == before)
    }

    @Test func aFailedFolderKeepsTheOldPathAndShowsTheError() async {
        let backend = rootBackend()
        backend.walkResults["/Music"] = .failure(StubError(message: "not a folder"))
        let (store, _) = makeStore(backend)
        await store.openBrowser()
        await store.browse(to: "/Music")
        #expect(store.browserPhase == .failed("not a folder"))
        #expect(store.browserPath == "/")
        #expect(!store.canGoBack)
    }

    @Test func refreshReadsTheSameFolderAgain() async {
        let backend = rootBackend()
        let (store, _) = makeStore(backend)
        await store.openBrowser()
        await store.refresh()
        #expect(backend.calls.filter { $0 == "walk 65537 /" }.count == 2)
        #expect(!store.canGoBack)
    }

    @Test func clicksSelectLikeTheWebBrowser() async {
        let (store, _) = makeStore(rootBackend())
        await store.openBrowser()
        let paths = store.browserEntries.map(\.path) // /DCIM /Music /b.txt
        store.click(store.browserEntries[0], kind: .replace)
        store.click(store.browserEntries[2], kind: .toggle)
        #expect(store.browserSelection.paths == [paths[0], paths[2]])
        store.click(store.browserEntries[1], kind: .replace)
        #expect(store.browserSelection.paths == [paths[1]])
        store.click(store.browserEntries[2], kind: .range)
        #expect(store.browserSelection.paths == [paths[1], paths[2]])
        store.clearSelection()
        #expect(store.browserSelection.isEmpty)
    }

    @Test func theMenuActsOnTheSelectionWhenTheRowIsInItAndOnTheRowOtherwise() async {
        let (store, _) = makeStore(rootBackend())
        await store.openBrowser()
        store.click(store.browserEntries[0], kind: .replace)
        store.click(store.browserEntries[1], kind: .toggle)
        #expect(store.targets(for: store.browserEntries[1]) == ["/DCIM", "/Music"])
        #expect(store.targets(for: store.browserEntries[2]) == ["/b.txt"])
    }

    @Test func movingToAnotherFolderClearsTheSelection() async {
        let (store, _) = makeStore(rootBackend())
        await store.openBrowser()
        store.click(store.browserEntries[0], kind: .replace)
        await store.browse(to: "/Music")
        #expect(store.browserSelection.isEmpty)
    }

    @Test func deletingCallsGoThenReadsTheFolderAgain() async {
        let backend = rootBackend()
        let (store, toasts) = makeStore(backend)
        await store.openBrowser()
        await store.delete(paths: ["/b.txt", "/DCIM"])
        #expect(backend.calls.contains("delete 65537 /b.txt,/DCIM"))
        #expect(toasts.messages == ["2件を削除中...", "2件を削除しました"])
        #expect(backend.calls.filter { $0 == "walk 65537 /" }.count == 2)
    }

    @Test func aFailedDeleteIsReportedAndStillRefreshes() async {
        let backend = rootBackend()
        backend.deleteError = StubError(message: "read only")
        let (store, toasts) = makeStore(backend)
        await store.openBrowser()
        await store.delete(paths: ["/b.txt"])
        #expect(toasts.messages.last == "削除エラー: read only")
        #expect(backend.calls.filter { $0 == "walk 65537 /" }.count == 2)
    }

    @Test func downloadingFilesKnowsTheTotal() async {
        let backend = rootBackend()
        let (store, toasts) = makeStore(backend)
        await store.openBrowser()
        var total: Int?
        var tracked = false
        backend.onDownload = { tracked = store.activity != nil; total = store.activity?.knownTotal }
        await store.download(paths: ["/b.txt"], to: "/Users/me/Music")
        #expect(backend.calls.contains("download 65537 /b.txt -> /Users/me/Music"))
        #expect(tracked)
        #expect(total == 1)
        #expect(toasts.messages == ["1件のダウンロードを開始します...", "1件のダウンロードが完了しました"])
        #expect(store.activity == nil)
    }

    @Test func downloadingAFolderHasNoKnownTotal() async {
        let backend = rootBackend()
        let (store, _) = makeStore(backend)
        await store.openBrowser()
        var total: Int?
        var tracked = false
        backend.onDownload = { tracked = store.activity != nil; total = store.activity?.knownTotal }
        await store.download(paths: ["/Music", "/b.txt"], to: "/tmp")
        #expect(tracked)
        #expect(total == nil)
    }

    @Test func aFailedDownloadIsReported() async {
        let backend = rootBackend()
        backend.downloadError = StubError(message: "disk full")
        let (store, toasts) = makeStore(backend)
        await store.openBrowser()
        await store.download(paths: ["/b.txt"], to: "/tmp")
        #expect(toasts.messages.last == "ダウンロードエラー: disk full")
        #expect(store.activity == nil)
    }

    /// N-09: a download or delete that finishes/fails after disconnect must not show a late toast.
    @Test func downloadAndDeleteAfterDisconnectDoNotShowLateToasts() async {
        let downloadBackend = rootBackend()
        let (downloadStore, downloadToasts) = makeStore(downloadBackend)
        await downloadStore.openBrowser()
        downloadBackend.onDownload = { _ = downloadStore.handleDisconnected() }
        await downloadStore.download(paths: ["/b.txt"], to: "/tmp")
        #expect(downloadToasts.messages == ["1件のダウンロードを開始します..."])

        let deleteBackend = rootBackend()
        deleteBackend.deleteError = StubError(message: "late error")
        let (deleteStore, deleteToasts) = makeStore(deleteBackend)
        await deleteStore.openBrowser()
        deleteBackend.onDelete = { _ = deleteStore.handleDisconnected() }
        await deleteStore.delete(paths: ["/b.txt"])
        #expect(deleteToasts.messages == ["1件を削除中..."])
    }
}

@MainActor
struct MTPStoreEjectTests {
    @Test func ejectingAsksGoAndClosesThePopup() async {
        let backend = StubMTPBackend()
        let (store, toasts) = makeStore(backend)
        store.isPopupOpen = true
        await store.eject()
        #expect(backend.calls == ["eject"])
        #expect(!store.isPopupOpen)
        #expect(toasts.messages == ["デバイスを取り外しました。"])
    }

    @Test func goRefusingIsReported() async {
        let backend = StubMTPBackend()
        backend.ejectError = StubError(message: "transfer in progress")
        let (store, toasts) = makeStore(backend)
        await store.eject()
        #expect(toasts.messages == ["デバイスを取り外せませんでした: transfer in progress"])
    }

    @Test func ejectingDuringATransferIsRefusedBeforeAskingGo() async {
        let backend = StubMTPBackend()
        backend.untransferredResults = [.success(MTPUntransferredResult(songs: [song("/1.flac")], deviceFiles: []))]
        backend.uploadResult = .success(MTPUploadResult(successCount: 1, errorCount: 0))
        let (store, toasts) = makeStore(backend)
        await store.scan(songs: [], scope: .library)
        backend.onUpload = { await store.eject() }
        await store.transfer(.all)
        #expect(!backend.calls.contains("eject"))
        #expect(toasts.messages.contains("転送中は取り外せません。"))
    }

    /// F111: a scan in flight blocks an eject just as a transfer does.
    @Test func ejectingDuringAScanIsRefusedBeforeAskingGo() async {
        let backend = StubMTPBackend()
        backend.untransferredResults = [.success(MTPUntransferredResult(songs: [song("/1.flac")], deviceFiles: []))]
        let (store, toasts) = makeStore(backend)
        backend.duringUntransferred = { await store.eject() }
        await store.scan(songs: [], scope: .library)
        #expect(!backend.calls.contains("eject"))
        #expect(toasts.messages.contains("転送中は取り外せません。"))
        #expect(store.isConnected)
    }

    /// F111: a successful eject forgets the device at once; it does not wait for a disconnect event
    /// that may never come (the device stays physically attached).
    @Test func ejectingForgetsTheDeviceState() async {
        let backend = StubMTPBackend()
        backend.untransferredResults = [.success(MTPUntransferredResult(songs: [song("/a.flac")], deviceFiles: []))]
        let (store, _) = makeStore(backend)
        await store.scan(songs: [MTPLibrarySong(id: "a", path: "/a.flac", title: nil, artist: nil, album: nil)], scope: .library)
        #expect(!store.untransferred.isEmpty)
        await store.eject()
        #expect(!store.isConnected)
        #expect(store.untransferred.isEmpty)
        #expect(store.scanPhase == .idle)
    }

    /// N-09: while `eject()` is in flight, `isBusy` must be true and concurrent scans or ejects must be refused.
    @Test func ejectingMarksStoreAsBusyAndBlocksConcurrentOperations() async {
        let backend = StubMTPBackend()
        let (store, toasts) = makeStore(backend)
        var busyDuringEject = false
        backend.onEject = {
            busyDuringEject = store.isBusy
            await store.scan(songs: [], scope: .library)
            await store.eject()
        }
        await store.eject()
        #expect(busyDuringEject)
        #expect(!store.isBusy)
        #expect(backend.calls == ["eject"])
        #expect(toasts.messages.contains("転送中は取り外せません。"))
        #expect(toasts.messages.contains("デバイスを取り外しました。"))
    }
}

@MainActor
struct DeviceRouteTests {
    @Test func deviceViewsHaveNoSidebarSection() {
        #expect(Route.mtpTransfer.sidebarSection == nil)
        #expect(Route.mtpBrowser.sidebarSection == nil)
        #expect(Route.mtpTransfer.isDeviceView)
        #expect(!Route.section(.songs).isDeviceView)
    }

    @Test func closingReturnsToThePageTheUserCameFrom() {
        let model = AppModel()
        model.select(.albums)
        model.open(.mtpTransfer)
        #expect(model.baseSection == .albums)
        model.open(.mtpBrowser)
        #expect(model.baseSection == .albums)
        model.closeDeviceViews()
        #expect(model.route == .section(.albums))
        #expect(!model.canGoBack)
    }

    @Test func closingFromADetailPageKeepsTheDetailPage() {
        let model = AppModel()
        model.select(.albums)
        model.open(.album(key: "k"))
        model.open(.mtpTransfer)
        model.closeDeviceViews()
        #expect(model.route == .album(key: "k"))
    }

    @Test func aDisconnectWhileAViewIsOpenClosesItWithAToast() {
        let model = AppModel()
        model.mtp.handle(connected: device)
        model.select(.songs)
        model.open(.mtpBrowser)
        let handled = model.handleMTP(CoreEvent(name: "mtp-device-disconnected", data: Data("null".utf8)))
        #expect(handled)
        #expect(model.route == .section(.songs))
        #expect(model.toasts.current?.message == "MTPデバイスが切断されました。")
        #expect(!model.mtp.isConnected)
    }

    @Test func aDisconnectElsewhereShowsNoToast() {
        let model = AppModel()
        model.mtp.handle(connected: device)
        model.select(.songs)
        #expect(model.handleMTP(CoreEvent(name: "mtp-device-disconnected", data: Data("null".utf8))))
        #expect(model.toasts.current == nil)
    }

    @Test func connectingMakesTheDeviceAvailable() {
        let model = AppModel()
        let data = Data(#"{"device":{"name":"Walkman"},"storages":[{"id":1,"free":1,"total":2,"description":""}]}"#.utf8)
        #expect(model.handleMTP(CoreEvent(name: "mtp-device-connected", data: data)))
        #expect(model.mtp.deviceName == "Walkman")
        #expect(!model.handleMTP(CoreEvent(name: "queue-state-changed", data: data)))
    }
}
