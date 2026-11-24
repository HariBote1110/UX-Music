import Foundation
import Testing
@testable import UX_Music

/// Stands in for the contract. Preview items come from `previewItems` (so a target change can give other values);
/// apply items are fixed. With `holdJobs` a job runs until `cancelJob` (or the caller's task is cancelled).
@MainActor
private final class FakeNormalizeBackend: NormalizeBackend {
    var ffmpeg = true
    var files: [NormalizeGrant] = []
    var folders: [NormalizeGrant] = []
    var outputFolder: NormalizeGrant?
    var dropGrants: [NormalizeGrant] = []
    var previewItems: (NormalizeRequest) -> [NormalizeItem] = { _ in [] }
    var applyItems: [NormalizeItem] = []
    var holdJobs = false
    /// When set, `watchJob` throws it (the transport dying while a job runs).
    var watchError: Error?
    private(set) var dropped: [[String]] = []
    private(set) var previews: [NormalizeRequest] = []
    private(set) var applies: [NormalizeRequest] = []
    private(set) var cancelled: [String] = []
    private var requests: [String: NormalizeRequest] = [:]
    private var counter = 0

    func ffmpegAvailable() async throws -> Bool { ffmpeg }
    func chooseFiles() async throws -> [NormalizeGrant] { files }
    func chooseFolders() async throws -> [NormalizeGrant] { folders }
    func chooseOutputFolder() async throws -> NormalizeGrant? { outputFolder }
    func grantDroppedFiles(paths: [String]) async throws -> [NormalizeGrant] {
        dropped.append(paths)
        return dropGrants
    }
    func startPreview(_ request: NormalizeRequest) async throws -> String {
        previews.append(request)
        return register(request, prefix: "preview")
    }
    func startApply(_ request: NormalizeRequest) async throws -> String {
        applies.append(request)
        return register(request, prefix: "apply")
    }
    private func register(_ request: NormalizeRequest, prefix: String) -> String {
        counter += 1
        let id = "\(prefix)-\(counter)"
        requests[id] = request
        return id
    }
    func watchJob(_ id: String, onItemChange: @escaping @MainActor () -> Void) async throws -> NormalizeJobEnd {
        if let watchError { throw watchError }
        while holdJobs, !cancelled.contains(id) { try await Task.sleep(for: .milliseconds(2)) }
        return NormalizeJobEnd(status: cancelled.contains(id) ? "cancelled" : "succeeded")
    }
    func items(job id: String) async throws -> [NormalizeItem] {
        guard let request = requests[id] else { return [] }
        return id.hasPrefix("preview") ? previewItems(request) : applyItems
    }
    func cancelJob(_ id: String) async throws { cancelled.append(id) }
}

@MainActor
private final class Messages { var texts: [String] = [] }

@MainActor
private func makeStore(_ backend: FakeNormalizeBackend = FakeNormalizeBackend()) -> (NormalizeStore, FakeNormalizeBackend, Messages) {
    let store = NormalizeStore(backend: backend, previewDelay: .zero)
    let messages = Messages()
    store.notify = { text, _ in messages.texts.append(text) }
    return (store, backend, messages)
}

@MainActor
private func waitUntil(_ condition: () -> Bool) async {
    for _ in 0..<500 where !condition() { try? await Task.sleep(for: .milliseconds(2)) }
}

private func file(_ id: String) -> NormalizeGrant { NormalizeGrant(id: id, name: "\(id).flac", isFolder: false) }

private func preview(_ sourceID: String, _ path: String, measured: Double = -23, gain: Double = 5,
                     clips: Bool = false, lossy: Bool = false) -> NormalizeItem {
    NormalizeItem(sourceID: sourceID, sourcePath: path, outputPath: path, measuredValue: measured, appliedGainDb: gain,
                  clips: clips, reencodesLossy: lossy)
}

@MainActor
struct NormalizeStoreTests {
    @Test func addingSourcesRunsAPreviewAndBuildsEntriesFromItsItems() async throws {
        let (store, backend, _) = makeStore()
        backend.files = [file("g-a")]
        backend.previewItems = { _ in [preview("g-a", "/m/a.flac", measured: -21, gain: 3)] }
        await store.addFiles()
        await store.waitForPreview()
        #expect(backend.previews.count == 1)
        #expect(backend.previews[0].grantIDs == ["g-a"])
        #expect(store.entries.count == 1)
        #expect(store.entries[0].name == "a.flac")
        #expect(store.entries[0].loudness == -21)
        #expect(store.entries[0].gainDb == 3)
        #expect(store.lastPreview == backend.previews[0])
    }

    @Test func changingTheTargetReRunsThePreviewAndDropsTheStaleOne() async throws {
        let (store, backend, _) = makeStore()
        backend.files = [file("g-a")]
        backend.holdJobs = true
        backend.previewItems = { request in [preview("g-a", "/m/a.flac", gain: request.targetLUFS == -14 ? 9 : 5)] }
        await store.addFiles()
        await waitUntil { backend.previews.count == 1 }
        backend.holdJobs = false
        store.setTarget(-14)
        await store.waitForPreview()
        #expect(backend.cancelled == ["preview-1"])
        #expect(backend.previews.count == 2)
        #expect(backend.previews[1].targetLUFS == -14)
        #expect(store.entries.count == 1)
        #expect(store.entries[0].gainDb == 9)
        #expect(store.lastPreview == backend.previews[1])
    }

    @Test func confirmationsComeFromTheClipsAndReencodesLossyOfTheLatestPreview() async throws {
        let (store, backend, _) = makeStore()
        backend.files = [file("g-a"), file("g-b")]
        backend.previewItems = { _ in [preview("g-a", "/m/a.wav", clips: true), preview("g-b", "/m/b.mp3", lossy: true)] }
        await store.addFiles()
        await store.waitForPreview()
        #expect(store.clippingCount == 1)
        #expect(store.needsLossyWarning)

        backend.outputFolder = NormalizeGrant(id: "out", name: "Out", isFolder: true)
        await store.chooseOutputFolder()
        store.setMode(.folder)
        await store.waitForPreview()
        #expect(store.clippingCount == 1)
        #expect(!store.needsLossyWarning)
    }

    @Test func aSeparateFolderPreviewWaitsForAnOutputFolder() async throws {
        let (store, backend, _) = makeStore()
        backend.files = [file("g-a")]
        await store.addFiles()
        store.setMode(.folder)
        await store.waitForPreview()
        #expect(backend.previews.allSatisfy { $0.mode == .overwrite })
        #expect(store.entries.isEmpty)
        #expect(!store.canApply)
    }

    @Test func applySendsTheSameBodyAsTheLatestPreview() async throws {
        let (store, backend, _) = makeStore()
        backend.files = [file("g-a")]
        backend.previewItems = { _ in [preview("g-a", "/m/a.flac")] }
        backend.applyItems = [NormalizeItem(sourceID: "g-a", sourcePath: "/m/a.flac", outputPath: "/m/a.flac", appliedGainDb: 5)]
        await store.addFiles()
        await store.waitForPreview()
        await store.apply()
        #expect(backend.applies.count == 1)
        #expect(backend.applies[0] == backend.previews[0])
    }

    @Test func tracksAndGrantsGoInOneRequest() async throws {
        let (store, backend, _) = makeStore()
        backend.files = [file("g-a")]
        store.addLibrary(trackIDs: ["t-1", "t-2"])
        await store.addFiles()
        await store.waitForPreview()
        #expect(backend.previews.last?.trackIDs == ["t-1", "t-2"])
        #expect(backend.previews.last?.grantIDs == ["g-a"])
        #expect(store.sources.count == 3)
    }

    @Test func removingAFolderGrantEntryRemovesTheWholeGrant() async throws {
        let (store, backend, _) = makeStore()
        backend.folders = [NormalizeGrant(id: "g-dir", name: "Album", isFolder: true)]
        backend.previewItems = { request in
            request.trackIDs.map { preview($0, "/lib/\($0).flac") }
                + request.grantIDs.flatMap { id in
                    id == "g-dir" ? [preview(id, "/m/Album/1.flac"), preview(id, "/m/Album/2.flac")] : [preview(id, "/m/single.flac")]
                }
        }
        store.addLibrary(trackIDs: ["t-1"])
        await store.addFolder()
        await store.waitForPreview()
        #expect(store.entries.count == 3)

        let folderEntry = try #require(store.entries.first { $0.sourcePath == "/m/Album/1.flac" })
        store.removeEntry(id: folderEntry.id)
        await store.waitForPreview()
        #expect(store.entries.map(\.sourceID) == ["t-1"])
        #expect(store.sources.map(\.id) == ["t-1"])
        #expect(backend.previews.last?.grantIDs == [])
    }

    @Test func droppedFilesAreGrantedThroughGrantDroppedFiles() async throws {
        let (store, backend, _) = makeStore()
        backend.dropGrants = [file("g-drop")]
        backend.previewItems = { _ in [preview("g-drop", "/m/drop.flac")] }
        await store.addDropped(urls: [URL(fileURLWithPath: "/m/drop.flac")])
        await store.waitForPreview()
        #expect(backend.dropped == [["/m/drop.flac"]])
        #expect(backend.previews.last?.grantIDs == ["g-drop"])
        #expect(store.entries.map(\.name) == ["drop.flac"])
    }

    @Test func preventingClippingReRunsThePreviewWithThatFlag() async throws {
        let (store, backend, _) = makeStore()
        backend.files = [file("g-a")]
        backend.previewItems = { request in
            [preview("g-a", "/m/a.flac", gain: request.preventClipping ? 1 : 5, clips: !request.preventClipping)]
        }
        await store.addFiles()
        await store.waitForPreview()
        #expect(store.clippingCount == 1)
        await store.setPreventClipping(true)
        #expect(store.clippingCount == 0)
        #expect(backend.previews.last?.preventClipping == true)
        #expect(store.entries[0].gainDb == 1)
    }

    @Test func cancellingTheApplyCallsCancelJob() async throws {
        let (store, backend, messages) = makeStore()
        backend.files = [file("g-a")]
        backend.previewItems = { _ in [preview("g-a", "/m/a.flac")] }
        await store.addFiles()
        await store.waitForPreview()
        backend.holdJobs = true
        let applying = Task { await store.apply() }
        await waitUntil { store.isRunning }
        await store.cancel()
        await applying.value
        // The list is measured again after the apply; let that preview run free.
        backend.holdJobs = false
        await store.waitForPreview()
        #expect(backend.cancelled == ["apply-2"])
        #expect(!store.isRunning)
        #expect(!store.isCancelling)
        #expect(messages.texts.contains(NormalizeWording.cancelledNotice))
    }

    @Test func aMissingFFmpegBlocksApply() async throws {
        let (store, backend, _) = makeStore()
        backend.ffmpeg = false
        backend.files = [file("g-a")]
        backend.previewItems = { _ in [preview("g-a", "/m/a.flac")] }
        await store.refreshFFmpeg()
        await store.addFiles()
        await store.waitForPreview()
        #expect(store.ffmpeg == .missing)
        #expect(!store.canApply)
    }

    /// F116: when watching the apply job fails after Go accepted it, the job is cancelled before the
    /// store lets go of it; otherwise it would keep overwriting files untracked.
    @Test func aWatchFailureCancelsTheAcceptedApplyJob() async throws {
        let (store, backend, _) = makeStore()
        backend.files = [file("g-a")]
        backend.previewItems = { _ in [preview("g-a", "/m/a.flac")] }
        await store.addFiles()
        await store.waitForPreview()
        #expect(store.canApply)
        backend.watchError = ContractError.malformed("watch failed")
        await store.apply()
        #expect(backend.cancelled == ["apply-2"])
        #expect(!store.isRunning)
    }
}
