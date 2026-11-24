import Foundation
import Observation
import OpenAPIRuntime
import UXMAPIClient
import UXMAPITypes

/// What the 音量をノーマライズ page asks Go for. `ContractNormalizeBackend` is the app's; tests stand in for it.
/// Go decides every gain, clip and output path; the page only sends the request and shows the items it gets back.
@MainActor
protocol NormalizeBackend {
    func ffmpegAvailable() async throws -> Bool
    func chooseFiles() async throws -> [NormalizeGrant]
    func chooseFolders() async throws -> [NormalizeGrant]
    func chooseOutputFolder() async throws -> NormalizeGrant?
    func grantDroppedFiles(paths: [String]) async throws -> [NormalizeGrant]
    func startPreview(_ request: NormalizeRequest) async throws -> String
    func startApply(_ request: NormalizeRequest) async throws -> String
    /// Waits until the job ends. `onItemChange` runs for each change of an item of the job; a cancelled caller throws.
    func watchJob(_ id: String, onItemChange: @escaping @MainActor () -> Void) async throws -> NormalizeJobEnd
    func items(job id: String) async throws -> [NormalizeItem]
    func cancelJob(_ id: String) async throws
}

/// The contract calls behind the page, over the in-process transport.
struct ContractNormalizeBackend: NormalizeBackend {
    private static let audioExtensions = ["mp3", "flac", "wav", "m4a", "ogg"]
    private static let terminalStatuses: Set<String> = ["succeeded", "partiallySucceeded", "failed", "cancelled", "interrupted"]

    private let client: Client
    private let transport: ContractTransport

    init(transport: ContractTransport) {
        self.transport = transport
        client = ContractClient.make(transport: transport)
    }

    func ffmpegAvailable() async throws -> Bool {
        try await call {
            try await client.getDependencies(.init()).ok.body.json.result.dependencies.contains { $0.name == "ffmpeg" && $0.available }
        }
    }

    func chooseFiles() async throws -> [NormalizeGrant] {
        try await select(kind: .files, purpose: ._import, filters: Self.audioExtensions)
    }

    func chooseFolders() async throws -> [NormalizeGrant] {
        try await select(kind: .folder, purpose: ._import, filters: nil)
    }

    func chooseOutputFolder() async throws -> NormalizeGrant? {
        try await select(kind: .folder, purpose: .export, filters: nil).first
    }

    private func select(kind: Components.Schemas.FileSelectionRequest.kindPayload,
                        purpose: Components.Schemas.FileSelectionRequest.purposePayload,
                        filters: [String]?) async throws -> [NormalizeGrant] {
        try await call {
            let request = Components.Schemas.FileSelectionRequest(kind: kind, purpose: purpose, filters: filters, timeoutMilliseconds: nil)
            let selection = try await client.selectLocalFiles(.init(body: .json(request))).ok.body.json.result
            return selection.grants.map(Self.grant)
        }
    }

    func grantDroppedFiles(paths: [String]) async throws -> [NormalizeGrant] {
        try await call {
            let body = Components.Schemas.DroppedFiles(paths: paths)
            let selection = try await client.grantDroppedFiles(.init(body: .json(body))).ok.body.json.result
            return selection.grants.map(Self.grant)
        }
    }

    func startPreview(_ request: NormalizeRequest) async throws -> String {
        try await call { try await client.previewNormalisation(.init(body: .json(Self.body(for: request)))).accepted.body.json.result.jobId }
    }

    func startApply(_ request: NormalizeRequest) async throws -> String {
        try await call { try await client.normaliseAudio(.init(body: .json(Self.body(for: request)))).accepted.body.json.result.jobId }
    }

    func watchJob(_ id: String, onItemChange: @escaping @MainActor () -> Void) async throws -> NormalizeJobEnd {
        while true {
            // Subscribe before reading the job: a job that ends in between is seen by the read, not missed.
            let subscription = try await transport.subscribe(topics: ["jobs"])
            let job = try await call { try await client.getJob(.init(path: .init(id: id))).ok.body.json.result }
            if Self.terminalStatuses.contains(job.status.rawValue) { return NormalizeJobEnd(status: job.status.rawValue) }
            for await frame in subscription.frames {
                guard case .data(let data) = frame, let event = NormalizeJobEvent.parse(data) else { continue }
                switch event {
                case .itemChanged(let jobID) where jobID == id:
                    onItemChange()
                case .completed(let jobID, let status) where jobID == id:
                    return NormalizeJobEnd(status: status)
                default:
                    break
                }
            }
            // Go closed the subscription (overflow or a scope change): read the job again and listen once more.
            try Task.checkCancellation()
            try await Task.sleep(for: .seconds(1))
        }
    }

    func items(job id: String) async throws -> [NormalizeItem] {
        try await call {
            var items: [NormalizeItem] = []
            var cursor: String?
            repeat {
                let page = try await client.listJobItems(.init(path: .init(id: id), query: .init(cursor: cursor, limit: 200))).ok.body.json.result
                items += page.items.compactMap(Self.item)
                cursor = page.nextCursor
            } while cursor != nil
            return items
        }
    }

    func cancelJob(_ id: String) async throws {
        try await call {
            // `cancelJob` takes the revision the job has now, so read it first.
            let job = try await client.getJob(.init(path: .init(id: id))).ok.body.json.result
            _ = try await client.cancelJob(.init(path: .init(id: id), body: .json(Components.Schemas.JobCancel(expectedRevision: job.revision)))).ok
        }
    }

    // MARK: Mapping

    /// The body of `previewNormalisation` and `normaliseAudio`: the same value for both. Empty lists are left out, and
    /// 別のフォルダ names its output grant; the page never passes a profile (each file keeps its format).
    nonisolated static func body(for request: NormalizeRequest) -> Components.Schemas.NormalisationCreate {
        let separate = request.mode == .folder
        return Components.Schemas.NormalisationCreate(
            trackIds: request.trackIDs.isEmpty ? nil : request.trackIDs,
            grantIds: request.grantIDs.isEmpty ? nil : request.grantIDs,
            preventClipping: request.preventClipping,
            targetMetric: .integratedLufs,
            targetValue: request.targetLUFS,
            explicitGainDb: nil,
            backup: !separate && request.backup,
            outputMode: separate ? .separate : .overwrite,
            outputGrantId: separate ? request.outputGrantID : nil,
            preserveRelativeHierarchy: true,
            profile: nil)
    }

    private static func grant(_ value: Components.Schemas.FileGrant) -> NormalizeGrant {
        NormalizeGrant(id: value.grantId, name: value.displayName, isFolder: value.kind == .directory)
    }

    private static func item(_ value: Components.Schemas.JobItem) -> NormalizeItem? {
        let status: NormalizeItem.Status
        switch value.status {
        case .succeeded: status = .succeeded
        case .failed: status = .failed
        case .skipped: status = .skipped
        }
        let error = value.error?.message
        switch value.result {
        case .normalisationPreviewItemResult(let preview)?:
            guard let source = preview.trackId ?? preview.grantId else { return nil }
            return NormalizeItem(sourceID: source, sourcePath: preview.sourcePath, outputPath: preview.outputPath,
                                 measuredValue: preview.measuredValue, appliedGainDb: preview.appliedGainDb,
                                 clips: preview.clips, reencodesLossy: preview.reencodesLossy, status: status, error: error)
        case .normalisationItemResult(let applied)?:
            guard let source = applied.trackId ?? applied.grantId else { return nil }
            return NormalizeItem(sourceID: source, sourcePath: applied.sourcePath, outputPath: applied.outputPath,
                                 appliedGainDb: applied.gainDb, status: status, error: error)
        default:
            return nil
        }
    }

    /// Unwraps the generated client's `ClientError` so callers see `ContractError` / `ContractFailure`.
    private func call<Value>(_ work: () async throws -> Value) async throws -> Value {
        do {
            return try await work()
        } catch {
            if let failure = ContractError.failure(in: error) { throw ContractError.failure(failure) }
            if ContractError.isCancellation(error) { throw CancellationError() }
            if let client = error as? ClientError { throw client.underlyingError }
            throw error
        }
    }
}

enum NormalizeFFmpegState: Equatable, Sendable {
    case checking
    case available
    case missing
    /// The check itself failed: jobs are still offered, and report their own errors.
    case unknown
}

/// The state of the 音量をノーマライズ page: the sources, the list built from the latest preview, the settings and the
/// running apply job. Every number in the list comes from Go's preview; the page never computes a gain or a clip.
@MainActor
@Observable
final class NormalizeStore {
    private(set) var sources: [NormalizeSource] = []
    /// The list, from the latest preview.
    private(set) var entries: [NormalizeEntry] = []
    private(set) var target = NormalizeGain.defaultTarget
    private(set) var mode = NormalizeOutputMode.overwrite
    /// 元ファイルのバックアップを作成する (.bak); only used with 上書き.
    private(set) var backup = true
    private(set) var outputFolderName: String?
    /// Set by the clipping confirmation for the next apply; the list is measured again with it.
    private(set) var preventClipping = false
    private(set) var ffmpeg = NormalizeFFmpegState.checking
    private(set) var progress: NormalizeProgress?
    private(set) var isCancelling = false
    private(set) var isPreviewing = false
    /// The request behind `entries`. 適用 sends exactly this body.
    private(set) var lastPreview: NormalizeRequest?

    @ObservationIgnored var notify: (@MainActor (String, TimeInterval?) -> Void)?
    @ObservationIgnored private let backend: NormalizeBackend
    @ObservationIgnored private let previewDelay: Duration
    @ObservationIgnored private var outputGrantID: String?
    @ObservationIgnored private var previewTask: Task<Void, Never>?
    @ObservationIgnored private var previewJobID: String?
    @ObservationIgnored private var previewGeneration = 0
    @ObservationIgnored private var applyJobID: String?
    @ObservationIgnored private var applyMode = NormalizeOutputMode.overwrite
    @ObservationIgnored private var applyCounts = (succeeded: 0, failed: 0)
    @ObservationIgnored private var itemRefresh: Task<Void, Never>?

    /// `previewDelay` lets a burst of changes (dragging the target slider) start one preview.
    init(backend: NormalizeBackend = ContractNormalizeBackend(transport: UXCore.shared.transport),
         previewDelay: Duration = .milliseconds(150)) {
        self.backend = backend
        self.previewDelay = previewDelay
    }

    var isRunning: Bool { progress != nil }
    var clippingCount: Int { entries.filter(\.clips).count }
    /// Lossy output (MP3, AAC) is re-encoded; with 上書き that cannot be undone except through the backup.
    var needsLossyWarning: Bool { mode == .overwrite && entries.contains { $0.reencodesLossy } }
    var canApply: Bool {
        ffmpeg != .missing && !isRunning && !isPreviewing && lastPreview != nil && entries.contains { $0.state == .measured }
    }

    private func say(_ message: String, _ duration: TimeInterval? = 4) { notify?(message, duration) }

    /// The text of the row's removal action: a folder grant's rows go together.
    func removalTitle(for entry: NormalizeEntry) -> String {
        let isFolder = sources.first { $0.id == entry.sourceID }?.kind == .folder
        return NormalizeWording.removeTitle(isFolder: isFolder, count: entries.filter { $0.sourceID == entry.sourceID }.count)
    }

    // MARK: - ffmpeg

    func refreshFFmpeg() async {
        do {
            ffmpeg = try await backend.ffmpegAvailable() ? .available : .missing
        } catch {
            ffmpeg = .unknown
            say("\(NormalizeWording.ffmpegUnknown) (\(error.localizedDescription))")
        }
    }

    // MARK: - Sources

    func addFiles() async { await adding { try await backend.chooseFiles() } }
    func addFolder() async { await adding { try await backend.chooseFolders() } }

    /// Dropped paths are granted by Go; folders are expanded there.
    func addDropped(urls: [URL]) async {
        guard !urls.isEmpty else { return }
        await adding { try await backend.grantDroppedFiles(paths: urls.map(\.path)) }
    }

    /// The library's tracks, by id; Go reads each file from its track.
    func addLibrary(trackIDs: [String]) {
        var added = false
        for id in trackIDs where !sources.contains(where: { $0.id == id }) {
            sources.append(NormalizeSource(id: id, kind: .track))
            added = true
        }
        if added { schedulePreview() }
    }

    private func adding(_ choose: () async throws -> [NormalizeGrant]) async {
        do {
            var added = false
            for grant in try await choose() where !sources.contains(where: { $0.id == grant.id }) {
                sources.append(NormalizeSource(id: grant.id, kind: grant.isFolder ? .folder : .file))
                added = true
            }
            if added { schedulePreview() }
        } catch {
            say("ファイルを読み込めませんでした: \(error.localizedDescription)")
        }
    }

    /// Removes the source of the row: a file or a track is one row, a folder grant takes all its rows with it.
    func removeEntry(id: String) {
        guard !isRunning, let entry = entries.first(where: { $0.id == id }) else { return }
        sources.removeAll { $0.id == entry.sourceID }
        schedulePreview()
    }

    func clearList() {
        guard !isRunning else { return }
        sources = []
        entries = []
        schedulePreview()
    }

    // MARK: - Settings (each change measures the list again)

    func setTarget(_ value: Double) {
        let clamped = NormalizeGain.clamped(value)
        guard clamped != target else { return }
        target = clamped
        schedulePreview()
    }

    func setMode(_ value: NormalizeOutputMode) {
        guard value != mode else { return }
        mode = value
        schedulePreview()
    }

    func setBackup(_ value: Bool) {
        guard value != backup else { return }
        backup = value
        schedulePreview()
    }

    func chooseOutputFolder() async {
        do {
            if let grant = try await backend.chooseOutputFolder() {
                outputGrantID = grant.id
                outputFolderName = grant.name
                schedulePreview()
            }
        } catch {
            say("出力先を選べませんでした: \(error.localizedDescription)")
        }
    }

    /// Turns the clipping prevention on (or off) and waits for the list measured with it.
    func setPreventClipping(_ value: Bool) async {
        if value != preventClipping {
            preventClipping = value
            schedulePreview()
        }
        await waitForPreview()
    }

    // MARK: - Preview

    /// Waits for the preview in progress; the page never needs it, the confirmations do.
    func waitForPreview() async { await previewTask?.value }

    /// Any change cancels the preview in progress (its job too) and starts a new one after `previewDelay`. Only the
    /// latest preview's items reach `entries`.
    private func schedulePreview() {
        previewTask?.cancel()
        if let previous = previewJobID {
            previewJobID = nil
            Task { try? await self.backend.cancelJob(previous) }
        }
        previewGeneration += 1
        let generation = previewGeneration
        isPreviewing = true
        let delay = previewDelay
        previewTask = Task { [weak self] in
            try? await Task.sleep(for: delay)
            guard !Task.isCancelled, let self else { return }
            await self.runPreview(generation: generation)
        }
    }

    private func runPreview(generation: Int) async {
        guard let request = currentRequest() else {
            guard generation == previewGeneration else { return }
            entries = []
            lastPreview = nil
            isPreviewing = false
            return
        }
        do {
            let jobID = try await backend.startPreview(request)
            guard generation == previewGeneration else {
                try? await backend.cancelJob(jobID)
                return
            }
            previewJobID = jobID
            let end = try await backend.watchJob(jobID) {}
            guard generation == previewGeneration else { return }
            previewJobID = nil
            guard end.succeeded else {
                entries = []
                lastPreview = nil
                isPreviewing = false
                say(NormalizeWording.previewFailed(end.status))
                return
            }
            let items = try await backend.items(job: jobID)
            guard generation == previewGeneration else { return }
            entries = items.map(NormalizeEntry.init(item:))
            lastPreview = request
            isPreviewing = false
        } catch {
            guard generation == previewGeneration else { return }
            previewJobID = nil
            entries = []
            lastPreview = nil
            isPreviewing = false
            if !(error is CancellationError) { say(NormalizeWording.previewFailed(error.localizedDescription)) }
        }
    }

    /// The request for the current inputs; nil while there is nothing to measure or a separate output has no folder yet.
    private func currentRequest() -> NormalizeRequest? {
        let trackIDs = sources.filter { $0.kind == .track }.map(\.id)
        let grantIDs = sources.filter { $0.kind != .track }.map(\.id)
        guard !trackIDs.isEmpty || !grantIDs.isEmpty else { return nil }
        if mode == .folder && outputGrantID == nil { return nil }
        return NormalizeRequest(trackIDs: trackIDs, grantIDs: grantIDs, preventClipping: preventClipping, targetLUFS: target,
                                mode: mode, backup: backup, outputGrantID: mode == .folder ? outputGrantID : nil)
    }

    // MARK: - Apply

    /// 適用: `normaliseAudio` with the body of the latest preview. Progress is Go's item events; each row takes its item's result.
    func apply() async {
        guard canApply, let request = lastPreview, !isRunning else { return }
        applyMode = request.mode
        applyCounts = (0, 0)
        isCancelling = false
        progress = NormalizeProgress(total: entries.count)
        setBusy(true)
        do {
            let jobID = try await backend.startApply(request)
            applyJobID = jobID
            // A cancel that came before the job had an id is sent now, once.
            if isCancelling { try? await backend.cancelJob(jobID) }
            let end = try await backend.watchJob(jobID) { [weak self] in self?.scheduleItemRefresh(jobID) }
            itemRefresh?.cancel()
            await refreshItems(jobID: jobID)
            finishApply(end)
        } catch {
            itemRefresh?.cancel()
            // Go accepted the job before the watch failed: left alone it would keep overwriting files
            // untracked, and a new preview or apply could run against it. Cancel it before ending locally.
            if let jobID = applyJobID { try? await backend.cancelJob(jobID) }
            finishApply(failure: error)
        }
    }

    /// 中止: `cancelJob` for the running apply job. Go reports each item it did not reach, which keeps its previous state.
    func cancel() async {
        guard isRunning, !isCancelling else { return }
        isCancelling = true
        guard let jobID = applyJobID else { return }
        do {
            try await backend.cancelJob(jobID)
        } catch {
            isCancelling = false
            say("中止できませんでした: \(error.localizedDescription)")
        }
    }

    private func scheduleItemRefresh(_ jobID: String) {
        itemRefresh?.cancel()
        itemRefresh = Task { [weak self] in
            try? await Task.sleep(for: .milliseconds(120))
            guard !Task.isCancelled, let self else { return }
            await self.refreshItems(jobID: jobID)
        }
    }

    /// Reads the finished items of the apply job and gives each row its result. A cancelled item (no result) keeps its row.
    private func refreshItems(jobID: String) async {
        guard let items = try? await backend.items(job: jobID) else { return }
        progress?.set(completed: items.count)
        let rows = Dictionary(entries.enumerated().map { ($0.element.id, $0.offset) }, uniquingKeysWith: { first, _ in first })
        var counts = (succeeded: 0, failed: 0)
        for item in items where item.error != NormalizeWording.cancelledError {
            if item.status == .succeeded { counts.succeeded += 1 } else { counts.failed += 1 }
            if let index = rows[NormalizeEntry.key(sourceID: item.sourceID, sourcePath: item.sourcePath)] {
                entries[index].applied(item, mode: applyMode)
            }
        }
        applyCounts = counts
    }

    private func finishApply(_ end: NormalizeJobEnd) {
        itemRefresh?.cancel()
        itemRefresh = nil
        endJob()
        if end.cancelled {
            say(NormalizeWording.cancelledNotice, 3)
        } else if end.succeeded {
            say(NormalizeWording.finishedNotice(succeeded: applyCounts.succeeded, failed: applyCounts.failed), 4)
        } else {
            say(NormalizeWording.jobFailed(end.status))
        }
        afterApply()
    }

    private func finishApply(failure error: Error) {
        endJob()
        say(NormalizeWording.jobFailed(error.localizedDescription))
        afterApply()
    }

    private func endJob() {
        for index in entries.indices { entries[index].busy = false }
        progress = nil
        isCancelling = false
        applyJobID = nil
    }

    /// The files changed (上書き) or the list is stale: measure again, and drop the one-off clipping prevention.
    private func afterApply() {
        if preventClipping { preventClipping = false }
        schedulePreview()
    }

    private func setBusy(_ busy: Bool) {
        for index in entries.indices where entries[index].state == .measured { entries[index].busy = busy }
    }
}
