import Foundation
import Observation

/// What Go does for 音量をノーマライズ. The app uses `CoreNormalizeBackend`; tests stand in for it.
@MainActor
protocol NormalizeBackend {
    func ffmpegStatus() async throws -> NormalizeFFmpegStatus
    func selectFiles() async throws -> [String]
    func selectFolder() async throws -> [String]
    func selectOutputFolder() async throws -> String?
    func libraryPaths() async throws -> [String]
    func storedLoudness() async throws -> NormalizeStoredLoudness
    func loudnessValue(path: String) async throws -> Double?
    func start(kind: NormalizeJobKind, files: [NormalizeJobFile], options: NormalizeStartOptions) async throws
    func cancel() async throws
}

struct CoreNormalizeBackend: NormalizeBackend {
    private let client = CoreClient()

    func ffmpegStatus() async throws -> NormalizeFFmpegStatus {
        guard let status = NormalizeFFmpegStatus.parse(try await client.normalizeGetFFmpegStatus()) else {
            throw CoreError(code: "malformed", message: "ffmpeg の状態を読み取れませんでした")
        }
        return status
    }
    func selectFiles() async throws -> [String] { try await client.selectFilesForNormalize() }
    func selectFolder() async throws -> [String] { try await client.selectFolderForNormalize() }
    func selectOutputFolder() async throws -> String? { try await client.selectNormalizeOutputFolder() }
    func libraryPaths() async throws -> [String] { NormalizeLibraryPaths.paths(from: try await client.getLibraryForNormalize()) }
    func storedLoudness() async throws -> NormalizeStoredLoudness { .parse(try await client.getAllLoudnessData()) }
    func loudnessValue(path: String) async throws -> Double? { try await client.getLoudnessValue(path: path) }
    func start(kind: NormalizeJobKind, files: [NormalizeJobFile], options: NormalizeStartOptions) async throws {
        try await client.normalizeStartJob(kind: kind, files: files, options: options)
    }
    func cancel() async throws { try await client.normalizeCancelJob() }
}

enum NormalizeFFmpegState: Equatable, Sendable {
    case checking
    case available
    case missing
    /// The check itself failed (an older core without the call): jobs are allowed and report their own errors.
    case unknown
}

/// The state of the 音量をノーマライズ page: the list, the settings, the running job. Go does the work
/// (`NormalizeBackend`); this sequences the calls and merges Go's per-file events into the rows.
@MainActor
@Observable
final class NormalizeStore {
    private(set) var list = NormalizeRowList()
    private(set) var target = NormalizeGain.defaultTarget
    var mode = NormalizeOutputMode.overwrite
    /// 元ファイルのバックアップを作成する (.bak); only used with 上書き.
    var backup = true
    private(set) var outputPath: String?
    private(set) var ffmpeg = NormalizeFFmpegState.checking
    private(set) var progress: NormalizeProgress?
    private(set) var isCancelling = false
    private(set) var job: NormalizeJobKind?

    @ObservationIgnored var notify: (@MainActor (String, TimeInterval?) -> Void)?
    @ObservationIgnored private let backend: NormalizeBackend
    /// What the running apply job was asked to do, for merging its results.
    @ObservationIgnored private var jobMode = NormalizeOutputMode.overwrite
    @ObservationIgnored private var jobGains: [String: Double] = [:]
    @ObservationIgnored private var jobSucceeded = 0
    @ObservationIgnored private var jobFailed = 0

    init(backend: NormalizeBackend = CoreNormalizeBackend()) { self.backend = backend }

    var isRunning: Bool { job != nil }
    private var isUsable: Bool { ffmpeg != .missing && !isRunning }
    var canAnalyse: Bool { isUsable && !list.analyseCandidates.isEmpty }
    var canReanalyse: Bool { isUsable && !list.reanalyseCandidates.isEmpty }
    var canApply: Bool {
        isUsable && !list.applyCandidates.isEmpty && (mode == .overwrite || !(outputPath ?? "").isEmpty)
    }

    private func say(_ message: String, _ duration: TimeInterval? = 4) { notify?(message, duration) }

    // MARK: - ffmpeg

    func refreshFFmpeg() async {
        do {
            ffmpeg = try await backend.ffmpegStatus().available ? .available : .missing
        } catch {
            ffmpeg = .unknown
            say("\(NormalizeWording.ffmpegUnknown) (\(error.localizedDescription))")
        }
    }

    // MARK: - The list

    func addFiles() async { await adding { try await backend.selectFiles() } }
    func addFolder() async { await adding { try await backend.selectFolder() } }
    func addLibrary() async { await adding { try await backend.libraryPaths() } }

    /// Dropped items: files as they are, folders walked for audio files.
    func add(urls: [URL]) async {
        let paths = NormalizeFileFilter.collect(from: urls)
        if paths.isEmpty { say(NormalizeWording.nothingToAdd, 3); return }
        await merge(paths)
    }

    private func adding(_ source: () async throws -> [String]) async {
        do {
            let paths = try await source()
            if !paths.isEmpty { await merge(paths) }
        } catch {
            say("ファイルを読み込めませんでした: \(error.localizedDescription)")
        }
    }

    private func merge(_ paths: [String]) async {
        let stored = (try? await backend.storedLoudness()) ?? .empty
        list.add(paths: paths, stored: stored)
    }

    func clearList() {
        guard !isRunning else { return }
        list.removeAll()
    }

    func setSelected(_ id: String, _ value: Bool) { list.setSelected(id, value) }
    func setAllSelected(_ value: Bool) { list.setAllSelected(value) }
    func setTarget(_ value: Double) { target = NormalizeGain.clamped(value) }

    func chooseOutputFolder() async {
        do {
            if let path = try await backend.selectOutputFolder(), !path.isEmpty { outputPath = path }
        } catch {
            say("出力先を選べませんでした: \(error.localizedDescription)")
        }
    }

    // MARK: - Jobs

    func analyse() async { await runAnalysis(list.analyseCandidates) }
    func reanalyse() async { await runAnalysis(list.reanalyseCandidates) }

    func assessment() -> NormalizeApplyAssessment {
        NormalizeApplyAssessment(rows: list.applyCandidates, target: target, mode: mode)
    }

    func apply(_ assessment: NormalizeApplyAssessment, preventClipping: Bool) async {
        let files = assessment.jobFiles(preventClipping: preventClipping)
        let options = NormalizeStartOptions(backup: backup, mode: assessment.mode, outputPath: outputPath ?? "",
                                            basePath: NormalizeBasePath.common(of: files.map(\.path)))
        jobMode = assessment.mode
        jobGains = Dictionary(files.map { ($0.id, $0.gain) }, uniquingKeysWith: { _, last in last })
        await begin(.apply, files: files, options: options)
    }

    private func runAnalysis(_ rows: [NormalizeRow]) async {
        let files = rows.map { NormalizeJobFile(id: $0.id, path: $0.path, gain: 0) }
        await begin(.analyse, files: files, options: .analysis)
    }

    private func begin(_ kind: NormalizeJobKind, files: [NormalizeJobFile], options: NormalizeStartOptions) async {
        guard !isRunning, !files.isEmpty else { return }
        guard ffmpeg != .missing else { say(NormalizeWording.ffmpegMissing); return }
        job = kind
        isCancelling = false
        jobSucceeded = 0
        jobFailed = 0
        list.markBusy(ids: files.map(\.id), kind == .analyse ? .analysing : .applying)
        progress = NormalizeProgress(kind: kind, total: files.count)
        do {
            try await backend.start(kind: kind, files: files, options: options)
        } catch {
            endJob()
            say(NormalizeWording.startFailed(error.localizedDescription))
        }
    }

    func cancel() async {
        guard isRunning, !isCancelling else { return }
        isCancelling = true
        do { try await backend.cancel() } catch {
            isCancelling = false
            say("中止できませんでした: \(error.localizedDescription)")
        }
    }

    private func endJob() {
        list.clearBusy()
        job = nil
        progress = nil
        isCancelling = false
    }

    // MARK: - Go's events

    func handle(result: NormalizeWorkerResult) async {
        guard let index = list.index(id: result.id, path: result.path) else { return }
        let rowID = list.rows[index].id
        switch result.kind {
        case .analysis:
            list.record(analysis: result.outcome, at: index)
        case .normalisation:
            // After an in-place apply Go has moved the stored value; read it back rather than trusting our own arithmetic.
            var refreshed: Double?
            if result.outcome.success, jobMode == .overwrite { refreshed = try? await backend.loudnessValue(path: list.rows[index].path) }
            guard let current = list.rows.firstIndex(where: { $0.id == rowID }) else { return }
            list.record(normalisation: result.outcome, at: current, mode: jobMode, gain: jobGains[rowID], refreshedLoudness: refreshed)
        }
        if result.outcome.success { jobSucceeded += 1 } else if result.outcome.error != NormalizeWording.cancelledError { jobFailed += 1 }
        progress?.record()
    }

    func handle(finished: NormalizeJobFinished) {
        let kind = job
        let succeeded = jobSucceeded, failed = jobFailed
        endJob()
        if finished.rejected || (finished.error?.isEmpty == false && !finished.cancelled) {
            say(NormalizeWording.startFailed(finished.error ?? NormalizeWording.unknownError))
        } else if finished.cancelled {
            say(NormalizeWording.cancelledNotice, 3)
        } else if let kind, succeeded + failed > 0 {
            say(NormalizeWording.finishedNotice(kind: kind, succeeded: succeeded, failed: failed), 4)
        }
    }
}
