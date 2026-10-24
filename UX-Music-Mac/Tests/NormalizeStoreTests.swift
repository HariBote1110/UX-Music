import Foundation
import Testing
@testable import UX_Music

@MainActor
private final class FakeNormalizeBackend: NormalizeBackend {
    var ffmpeg: Result<NormalizeFFmpegStatus, Error> = .success(NormalizeFFmpegStatus(available: true, path: "/opt/homebrew/bin/ffmpeg"))
    var chosenFiles: [String] = []
    var chosenFolder: [String] = []
    var outputFolder: String?
    var library: [String] = []
    var stored = NormalizeStoredLoudness.empty
    var loudness: [String: Double] = [:]
    var startError: Error?
    private(set) var started: [(kind: NormalizeJobKind, files: [NormalizeJobFile], options: NormalizeStartOptions)] = []
    private(set) var cancelCount = 0

    func ffmpegStatus() async throws -> NormalizeFFmpegStatus { try ffmpeg.get() }
    func selectFiles() async throws -> [String] { chosenFiles }
    func selectFolder() async throws -> [String] { chosenFolder }
    func selectOutputFolder() async throws -> String? { outputFolder }
    func libraryPaths() async throws -> [String] { library }
    func storedLoudness() async throws -> NormalizeStoredLoudness { stored }
    func loudnessValue(path: String) async throws -> Double? { loudness[path] }
    func start(kind: NormalizeJobKind, files: [NormalizeJobFile], options: NormalizeStartOptions) async throws {
        if let startError { throw startError }
        started.append((kind, files, options))
    }
    func cancel() async throws { cancelCount += 1 }
}

private struct Boom: LocalizedError { var errorDescription: String? { "boom" } }

@MainActor
private func makeStore(_ backend: FakeNormalizeBackend = FakeNormalizeBackend()) -> (NormalizeStore, FakeNormalizeBackend, Box) {
    let store = NormalizeStore(backend: backend)
    let box = Box()
    store.notify = { message, _ in box.messages.append(message) }
    return (store, backend, box)
}

@MainActor private final class Box { var messages: [String] = [] }

private func result(_ kind: NormalizeWorkerResult.Kind, id: String, path: String, success: Bool = true,
                    loudness: Double? = nil, truePeak: Double? = nil, error: String? = nil) -> NormalizeWorkerResult {
    NormalizeWorkerResult(kind: kind, id: id, path: path,
                          outcome: NormalizeOutcome(success: success, loudness: loudness, truePeak: truePeak, outputPath: nil, error: error))
}

@MainActor
struct NormalizeStoreTests {
    @Test func loadingTheLibraryShowsStoredValuesAsAnalysed() async throws {
        let (store, backend, _) = makeStore()
        backend.library = ["/m/a.flac", "/m/b.flac"]
        backend.stored = .parse(.object(["/m/a.flac": .object(["loudness": .number(-20), "truePeak": .number(-3)])]))
        await store.addLibrary()
        #expect(store.list.rows.count == 2)
        #expect(store.list.rows[0].status == .analysed && store.list.rows[0].loudness == -20)
        #expect(store.list.rows[1].status == .pending)
    }

    @Test func cancellingTheFileDialogAddsNothingAndSaysNothing() async {
        let (store, _, box) = makeStore()
        await store.addFiles()
        await store.addFolder()
        #expect(store.list.rows.isEmpty)
        #expect(box.messages.isEmpty)
    }

    @Test func chosenFilesAreAddedWithStoredValues() async {
        let (store, backend, _) = makeStore()
        backend.chosenFiles = ["/m/x.mp3"]
        backend.stored = .parse(.object(["/m/x.mp3": .number(-15)]))
        await store.addFiles()
        #expect(store.list.rows.first?.loudness == -15)
    }

    @Test func droppedFilesAndFoldersAreExpandedAndFiltered() async throws {
        let (store, _, _) = makeStore()
        let root = FileManager.default.temporaryDirectory.appendingPathComponent("norm-drop-\(UUID().uuidString)")
        defer { try? FileManager.default.removeItem(at: root) }
        try FileManager.default.createDirectory(at: root.appendingPathComponent("d"), withIntermediateDirectories: true)
        FileManager.default.createFile(atPath: root.appendingPathComponent("d/a.flac").path, contents: Data())
        FileManager.default.createFile(atPath: root.appendingPathComponent("d/readme.txt").path, contents: Data())
        await store.add(urls: [root.appendingPathComponent("d")])
        #expect(store.list.rows.map(\.name) == ["a.flac"])
    }

    @Test func droppingNothingSupportedTellsTheUser() async {
        let (store, _, box) = makeStore()
        await store.add(urls: [URL(fileURLWithPath: "/nonexistent/readme.txt")])
        #expect(store.list.rows.isEmpty)
        #expect(box.messages == [NormalizeWording.nothingToAdd])
    }

    @Test func analysingSendsTheSelectedPendingRowsAndTracksProgress() async {
        let (store, backend, _) = makeStore()
        backend.chosenFiles = ["/m/a.flac", "/m/b.flac", "/m/c.flac"]
        await store.addFiles()
        store.setSelected(store.list.rows[2].id, false)
        await store.analyse()
        #expect(backend.started.count == 1)
        #expect(backend.started[0].kind == .analyse)
        #expect(backend.started[0].files.map(\.path) == ["/m/a.flac", "/m/b.flac"])
        #expect(store.list.rows[0].busy == .analysing && store.list.rows[2].busy == nil)
        #expect(store.progress?.label == "解析中 (0 / 2)")
        #expect(store.isRunning)

        await store.handle(result: result(.analysis, id: store.list.rows[0].id, path: "/m/a.flac", loudness: -21, truePeak: -2))
        #expect(store.progress?.label == "解析中 (1 / 2)")
        #expect(store.list.rows[0].status == .analysed && store.list.rows[0].busy == nil)
        await store.handle(result: result(.analysis, id: store.list.rows[1].id, path: "/m/b.flac", success: false, error: "ffmpeg failed"))
        #expect(store.progress?.label == "解析中 (2 / 2)") // stays until the job-finished event
        #expect(store.list.rows[1].message == "ffmpeg failed")

        store.handle(finished: NormalizeJobFinished(jobType: "analyze", scheduled: 2, cancelled: false, rejected: false, error: nil))
        #expect(store.progress == nil && !store.isRunning)
    }

    @Test func missingFFmpegBlocksEverything() async {
        let (store, backend, box) = makeStore()
        backend.ffmpeg = .success(NormalizeFFmpegStatus(available: false, path: ""))
        backend.chosenFiles = ["/m/a.flac"]
        await store.refreshFFmpeg()
        await store.addFiles()
        #expect(store.ffmpeg == .missing)
        #expect(!store.canAnalyse)
        await store.analyse()
        #expect(backend.started.isEmpty)
        #expect(box.messages.last == NormalizeWording.ffmpegMissing)
    }

    @Test func aFailedFFmpegCheckDoesNotBlockAndSaysSo() async {
        let (store, backend, box) = makeStore()
        backend.ffmpeg = .failure(Boom())
        backend.chosenFiles = ["/m/a.flac"]
        await store.refreshFFmpeg()
        await store.addFiles()
        #expect(store.ffmpeg == .unknown)
        #expect(store.canAnalyse)
        #expect(box.messages.count == 1)
    }

    @Test func aFailureToStartClearsTheBusyRowsAndTellsTheUser() async {
        let (store, backend, box) = makeStore()
        backend.chosenFiles = ["/m/a.flac"]
        backend.startError = Boom()
        await store.addFiles()
        await store.analyse()
        #expect(store.list.rows[0].busy == nil && store.progress == nil && !store.isRunning)
        #expect(box.messages.last?.contains("boom") == true)
    }

    @Test func aRejectedStartClearsTheBusyRowsAndShowsGosReason() async {
        let (store, backend, box) = makeStore()
        backend.chosenFiles = ["/m/a.flac"]
        await store.addFiles()
        await store.analyse()
        store.handle(finished: NormalizeJobFinished(jobType: "analyze", scheduled: 0, cancelled: false, rejected: true, error: "別の処理が実行中です"))
        #expect(store.list.rows[0].busy == nil && !store.isRunning)
        #expect(box.messages.last?.contains("別の処理が実行中です") == true)
    }

    @Test func aSecondStartIsRefusedWhileRunning() async {
        let (store, backend, _) = makeStore()
        backend.chosenFiles = ["/m/a.flac", "/m/b.flac"]
        await store.addFiles()
        store.setSelected(store.list.rows[1].id, false)
        await store.analyse()
        store.setSelected(store.list.rows[1].id, true)
        await store.analyse()
        #expect(backend.started.count == 1)
    }

    @Test func cancellingAsksGoAndTheFinishRestoresTheRows() async {
        let (store, backend, box) = makeStore()
        backend.chosenFiles = ["/m/a.flac", "/m/b.flac"]
        await store.addFiles()
        await store.analyse()
        await store.cancel()
        #expect(backend.cancelCount == 1)
        #expect(store.isCancelling)
        let cancelled = NormalizeWording.cancelledError
        await store.handle(result: result(.analysis, id: store.list.rows[0].id, path: "/m/a.flac", success: false, error: cancelled))
        store.handle(finished: NormalizeJobFinished(jobType: "analyze", scheduled: 2, cancelled: true, rejected: false, error: nil))
        #expect(store.list.rows.allSatisfy { $0.status == .pending && $0.busy == nil && $0.message == nil })
        #expect(!store.isCancelling && !store.isRunning)
        #expect(box.messages.last == NormalizeWording.cancelledNotice)
    }

    @Test func reanalysingTakesTheRowsThatAlreadyHaveAValue() async {
        let (store, backend, _) = makeStore()
        backend.chosenFiles = ["/m/a.flac", "/m/b.flac"]
        backend.stored = .parse(.object(["/m/a.flac": .number(-20)]))
        await store.addFiles()
        #expect(store.canReanalyse)
        await store.reanalyse()
        #expect(backend.started[0].files.map(\.path) == ["/m/a.flac"])
    }

    @Test func applyingSendsGainsAndOptionsWithTheCommonBase() async {
        let (store, backend, _) = makeStore()
        backend.chosenFiles = ["/m/A/x/1.flac", "/m/B/2.flac"]
        backend.stored = .parse(.object(["/m/A/x/1.flac": .number(-23), "/m/B/2.flac": .number(-12)]))
        await store.addFiles()
        store.setTarget(-18)
        store.backup = true
        let assessment = store.assessment()
        await store.apply(assessment, preventClipping: false)
        let call = backend.started[0]
        #expect(call.kind == .apply)
        #expect(call.files.map(\.gain) == [5, -6])
        #expect(call.options == NormalizeStartOptions(backup: true, mode: .overwrite, outputPath: "", basePath: "/m"))
        #expect(store.list.rows.allSatisfy { $0.busy == .applying })
        #expect(store.progress?.label == "適用中 (0 / 2)")
    }

    @Test func folderModeNeedsAnOutputFolderBeforeApplying() async {
        let (store, backend, _) = makeStore()
        backend.chosenFiles = ["/m/a.flac"]
        backend.stored = .parse(.object(["/m/a.flac": .number(-23)]))
        await store.addFiles()
        store.mode = .folder
        #expect(!store.canApply)
        backend.outputFolder = "/out"
        await store.chooseOutputFolder()
        #expect(store.outputPath == "/out")
        #expect(store.canApply)
        await store.chooseOutputFolder() // cancelled in the panel: keeps the old choice
        backend.outputFolder = nil
        await store.chooseOutputFolder()
        #expect(store.outputPath == "/out")
    }

    @Test func anInPlaceApplyReadsTheStoredValueBack() async {
        let (store, backend, _) = makeStore()
        backend.chosenFiles = ["/m/a.flac"]
        backend.stored = .parse(.object(["/m/a.flac": .number(-23)]))
        await store.addFiles()
        await store.apply(store.assessment(), preventClipping: false)
        backend.loudness["/m/a.flac"] = -18.1
        await store.handle(result: result(.normalisation, id: store.list.rows[0].id, path: "/m/a.flac"))
        #expect(store.list.rows[0].loudness == -18.1)
        #expect(store.list.rows[0].status == .analysed)
        #expect(store.list.rows[0].message == NormalizeWording.appliedNote(gain: 5))
    }

    @Test func aResultForAnUnknownFileIsIgnored() async {
        let (store, _, _) = makeStore()
        await store.handle(result: result(.analysis, id: "zzz", path: "/nope", loudness: -20, truePeak: -1))
        #expect(store.list.rows.isEmpty && store.progress == nil)
    }

    @Test func theFinishSummarisesSuccessesAndFailures() async {
        let (store, backend, box) = makeStore()
        backend.chosenFiles = ["/m/a.flac", "/m/b.flac"]
        await store.addFiles()
        await store.analyse()
        await store.handle(result: result(.analysis, id: store.list.rows[0].id, path: "/m/a.flac", loudness: -21, truePeak: -2))
        await store.handle(result: result(.analysis, id: store.list.rows[1].id, path: "/m/b.flac", success: false, error: "x"))
        store.handle(finished: NormalizeJobFinished(jobType: "analyze", scheduled: 2, cancelled: false, rejected: false, error: nil))
        #expect(box.messages.last == NormalizeWording.finishedNotice(kind: .analyse, succeeded: 1, failed: 1))
    }

    @Test func clearingTheListIsRefusedWhileRunning() async {
        let (store, backend, _) = makeStore()
        backend.chosenFiles = ["/m/a.flac"]
        await store.addFiles()
        await store.analyse()
        store.clearList()
        #expect(store.list.rows.count == 1)
        store.handle(finished: NormalizeJobFinished(jobType: "analyze", scheduled: 1, cancelled: false, rejected: false, error: nil))
        store.clearList()
        #expect(store.list.rows.isEmpty)
    }

    @Test func theTargetIsClampedToTheSlidersRange() {
        let (store, _, _) = makeStore()
        #expect(store.target == -18)
        store.setTarget(-3)
        #expect(store.target == -6)
    }
}

struct NormalizeNoticeWordingTests {
    @Test func finishNotices() {
        #expect(NormalizeWording.finishedNotice(kind: .analyse, succeeded: 3, failed: 0) == "解析が完了しました（3件）")
        #expect(NormalizeWording.finishedNotice(kind: .apply, succeeded: 2, failed: 1) == "適用が完了しました（成功 2件、失敗 1件）")
    }
}
